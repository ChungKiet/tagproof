package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
)

// Where alerts go, and visitors who ask for daily checks of the site they audited.

const maxNote = 500

// Notifier is what the server uses to send a test alert and to tell the owner about a request.
type Notifier interface {
	Send(ctx context.Context, target string, ev *alert.Event) error
}

// ParseAlertTo reads the one field people fill in: an email address (or several) or a webhook URL.
func ParseAlertTo(raw string) (webhook, email string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", nil
	}
	if strings.Contains(raw, "://") {
		if checkHTTPURL("", raw) != nil {
			return "", "", errors.New("Type an email address, or a webhook link that starts with https://.")
		}
		return raw, "", nil
	}
	if email, err = alert.ParseEmails(raw); err != nil {
		return "", "", errors.New(upperFirst(err.Error()) + ".")
	}
	return "", email, nil
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

var errNoMail = errors.New("Email is not set up on this server. Use a webhook link (Slack, Teams), or set TAGPROOF_SMTP_HOST and restart.")

// alertTo is ParseAlertTo for this server: email needs an outgoing mail server.
func (s *Server) alertTo(raw string) (webhook, email string, err error) {
	webhook, email, err = ParseAlertTo(raw)
	if err == nil && email != "" && !s.MailReady {
		err = errNoMail
	}
	return webhook, email, err
}

// uiSetAlerts saves the destination asked for on the project page and sends a test there.
func (s *Server) uiSetAlerts(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	raw := r.PostFormValue("alert_to")
	webhook, email, err := s.alertTo(raw)
	if err == nil && webhook == "" && email == "" {
		err = errors.New("Type an email address or a webhook link.")
	}
	if err != nil {
		s.projectPage(w, r, 400, p, raw, err)
		return
	}
	if err := s.Store.SetAlerts(r.Context(), p.ID, webhook, email); err != nil {
		s.Log.Error("alerts", "project", p.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	p.WebhookURL, p.AlertEmail = webhook, email
	s.testAlert(w, r, p)
}

func (s *Server) uiTestAlert(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if p := s.projectFor(w, r); p != nil {
		s.testAlert(w, r, p)
	}
}

func (s *Server) testAlert(w http.ResponseWriter, r *http.Request, p *store.Project) {
	targets := p.AlertTargets()
	if len(targets) == 0 || s.Notifier == nil {
		s.projectPage(w, r, 409, p, "", errors.New("Say first where alerts should go."))
		return
	}
	ev := &alert.Event{Kind: "test", Project: p.Name, Status: "test", ReportURL: fmt.Sprintf("%s/projects/%d", s.PublicURL, p.ID),
		Text: fmt.Sprintf("👋 *%s*: test message from TagProof\nA message like this one arrives when tracking breaks, and when it works again.", p.Name)}
	var bad []string
	for _, to := range targets {
		if err := s.Notifier.Send(r.Context(), to, ev); err != nil {
			s.Log.Warn("test alert", "project", p.ID, "err", err)
			bad = append(bad, targetName(to)+": "+err.Error())
		}
	}
	if len(bad) > 0 {
		s.projectPage(w, r, http.StatusBadGateway, p, "", errors.New("The test message was not delivered. "+strings.Join(bad, "; ")))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=alert-sent", p.ID), http.StatusSeeOther)
}

// ---------- a visitor asks for daily checks ----------

// followable finds the public audit behind a private link, when it can be repeated every day.
func (s *Server) followable(w http.ResponseWriter, r *http.Request) *store.Audit {
	a := s.sharedFor(w, r)
	if a == nil {
		return nil
	}
	if !s.canAsk(a) {
		http.NotFound(w, r)
		return nil
	}
	if !ownsAudit(r, a) { // somebody the link was passed on to
		d := s.page(r, "Daily checks for "+host(a.URL), "")
		d["Audit"], d["ViewOnly"] = a, true
		s.renderCode(w, http.StatusForbidden, "askdaily", d)
		return nil
	}
	return a
}

func (s *Server) canAsk(a *store.Audit) bool {
	return s.PublicAudit && a.Public && a.Done() && slices.Contains(s.auditView(a).Files, "journeys.yaml") && slices.Contains(s.auditView(a).Files, "tracking-plan.yaml")
}

func (s *Server) renderAsk(w http.ResponseWriter, r *http.Request, code int, a *store.Audit, email, note string, err error) {
	d := s.page(r, "Daily checks for "+host(a.URL), "")
	d["Audit"], d["Email"], d["Note"], d["Error"], d["Owner"] = a, email, note, err, s.brandName(r.Context())
	d["Edit"] = err != nil || r.URL.Query().Get("change") == "1"
	s.renderCode(w, code, "askdaily", d)
}

func (s *Server) askDaily(w http.ResponseWriter, r *http.Request) {
	if a := s.followable(w, r); a != nil {
		s.renderAsk(w, r, 200, a, a.RequestEmail, a.RequestNote, nil)
	}
}

func (s *Server) askDailyPost(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	a := s.followable(w, r)
	if a == nil {
		return
	}
	back := "/r/" + a.ShareToken + "/monitor"
	if a.ProjectID != 0 {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	email, note := strings.TrimSpace(r.PostFormValue("email")), strings.TrimSpace(strings.ToValidUTF8(r.PostFormValue("note"), ""))
	clean, err := alert.ParseEmails(email)
	switch {
	case err != nil || clean == "" || strings.Contains(clean, ","):
		err = errors.New("Type one email address, so that you can get an answer.")
	case utf8.RuneCountInString(note) > maxNote:
		err = fmt.Errorf("The message can have %d characters at most.", maxNote)
	case r.PostFormValue("mine") != "1":
		err = errors.New("Daily checks are only for sites you own or look after. Please tick the box.")
	}
	if err != nil {
		s.renderAsk(w, r, 400, a, clip(email, 254), clip(note, maxNote), err)
		return
	}
	if !s.askers.allow(s.visitor(r), time.Now(), publicPerHour) {
		s.renderAsk(w, r, 429, a, clean, note, errors.New("That were many requests in one hour. Please try again later."))
		return
	}
	if err := s.Store.RequestMonitoring(r.Context(), a.ID, clean, note); err != nil {
		s.Log.Error("request for daily checks", "audit", a.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	s.tellOwner(r.Context(), a, clean, note != "")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// tellOwner sends the news in the background: the visitor does not wait for a mail server.
// The note itself stays on the page, because it is text by a stranger.
func (s *Server) tellOwner(ctx context.Context, a *store.Audit, email string, note bool) {
	if s.NotifyTo == "" || s.Notifier == nil {
		return
	}
	page := fmt.Sprintf("%s/audits/%d", s.PublicURL, a.ID)
	text := fmt.Sprintf("📬 *%s*: a visitor asks for daily checks · %s\nAnswer to: %s", host(a.URL), page, email)
	if note {
		text += "\nThey left a message; it is on the page."
	}
	ev := &alert.Event{Kind: "request", Project: host(a.URL), Status: "request", ReportURL: page, Text: text}
	ctx = context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		if err := s.Notifier.Send(ctx, s.NotifyTo, ev); err != nil {
			s.Log.Warn("owner not told about a request", "audit", a.ID, "err", err)
		}
	}()
}

func (s *Server) uiDropRequest(w http.ResponseWriter, r *http.Request) {
	a := s.auditPost(w, r)
	if a == nil {
		return
	}
	if err := s.Store.DropRequest(r.Context(), a.ID); err != nil {
		s.Log.Error("drop request", "audit", a.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/audits/%d?done=request-dropped", a.ID), http.StatusSeeOther)
}
