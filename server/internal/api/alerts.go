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

// Notifier is what the server uses to tell the owner about a request.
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

// alertPost is the project a form about its recipients is for.
func (s *Server) alertPost(w http.ResponseWriter, r *http.Request) *store.Project {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	return s.projectFor(w, r)
}

// uiAddAlerts adds a recipient, or puts another webhook in the place of the one there is, and sends a test there.
func (s *Server) uiAddAlerts(w http.ResponseWriter, r *http.Request) {
	p := s.alertPost(w, r)
	if p == nil {
		return
	}
	raw := r.PostFormValue("alert_to")
	webhook, email, err := s.alertTo(raw)
	if err == nil && webhook == "" && email == "" {
		err = errors.New("Type an email address or a webhook link.")
	}
	added := []string{webhook}
	if err == nil && email != "" {
		added = nil
		all := strings.Split(p.AlertEmail, ", ")
		for a := range strings.SplitSeq(email, ", ") {
			if p.StoppedBy(a) {
				err = fmt.Errorf("The owner of %s stopped these messages. Only they can start them again, with the link in one of the emails.", a)
				break
			}
			added = append(added, alert.MailTarget(a))
			if !slices.ContainsFunc(all, func(b string) bool { return strings.EqualFold(a, b) }) {
				all = append(all, a)
			}
		}
		if err == nil {
			if email, err = alert.ParseEmails(strings.Join(all, ", ")); err != nil {
				err = errors.New(upperFirst(err.Error()) + ". Take one off first.")
			}
		}
	}
	if err != nil {
		s.messagesPage(w, r, 400, p, raw, err)
		return
	}
	if webhook == "" {
		webhook = p.WebhookURL
	} else {
		email = p.AlertEmail
	}
	if s.saveAlerts(w, r, p, webhook, email) {
		s.testAlert(w, r, p, added, "added")
	}
}

func (s *Server) saveAlerts(w http.ResponseWriter, r *http.Request, p *store.Project, webhook, email string) bool {
	if err := s.Store.SetAlerts(r.Context(), p.ID, webhook, email); err != nil {
		s.Log.Error("alerts", "project", p.ID, "err", err)
		http.Error(w, "internal error", 500)
		return false
	}
	p.WebhookURL, p.AlertEmail = webhook, email
	return true
}

// The webhook of a project has this name on the pages, because its address is a secret.
const webhookName = "webhook"

// uiDropAlerts takes one recipient off. What waits for them is not sent any more.
func (s *Server) uiDropAlerts(w http.ResponseWriter, r *http.Request) {
	p := s.alertPost(w, r)
	if p == nil {
		return
	}
	webhook, email, to := p.WebhookURL, p.AlertEmail, r.PostFormValue("to")
	if to == webhookName {
		webhook = ""
	} else {
		email = strings.Join(slices.DeleteFunc(strings.Split(email, ", "), func(a string) bool { return strings.EqualFold(a, to) }), ", ")
	}
	if s.saveAlerts(w, r, p, webhook, email) {
		http.Redirect(w, r, fmt.Sprintf("/projects/%d/messages?done=recipient-off", p.ID), http.StatusSeeOther)
	}
}

func (s *Server) uiTestAlert(w http.ResponseWriter, r *http.Request) {
	p := s.alertPost(w, r)
	if p == nil {
		return
	}
	targets := p.AlertTargets()
	if to := r.PostFormValue("to"); to != "" { // one of them
		targets = slices.DeleteFunc(targets, func(t string) bool { return recipientName(t) != to })
	}
	s.testAlert(w, r, p, targets, "test-queued")
}

// testAlert puts a test in the queue and shows what becomes of it. It says nothing about the outcome, which is not known.
func (s *Server) testAlert(w http.ResponseWriter, r *http.Request, p *store.Project, targets []string, done string) {
	if len(targets) == 0 {
		s.messagesPage(w, r, 409, p, "", errors.New("Say first where alerts should go."))
		return
	}
	if err := s.Store.Test(r.Context(), p.ID, s.testEvent(p), targets); err != nil {
		s.Log.Error("test alert", "project", p.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d/messages?done=%s", p.ID, done), http.StatusSeeOther)
}

func (s *Server) testEvent(p *store.Project) *alert.Event {
	return &alert.Event{Kind: store.FromTest, Project: p.Name, Status: "test", ReportURL: fmt.Sprintf("%s/projects/%d", s.PublicURL, p.ID),
		Text: fmt.Sprintf("👋 *%s*: test message from TagProof\nA message like this one arrives when tracking breaks, and when it works again.", p.Name)}
}

func (s *Server) apiTestAlert(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	if len(p.AlertTargets()) == 0 {
		writeErr(w, http.StatusConflict, "this project tells nobody: set webhook_url or alert_email first")
		return
	}
	if err := s.Store.Test(r.Context(), p.ID, s.testEvent(p), p.AlertTargets()); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"state": store.DeliveryQueued, "messages": fmt.Sprintf("/api/projects/%d/messages", p.ID)})
}

// ---------- the reader of an email ends the messages ----------

// stopPage only asks: mail programs open links by themselves.
func (s *Server) stopPage(w http.ResponseWriter, r *http.Request) {
	p, email, err := s.Store.StopLinkOf(r.Context(), r.PathValue("token"))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.Log.Error("stop link", "err", err)
		}
		http.NotFound(w, r)
		return
	}
	d := s.page(r, "Messages of "+p.Name, "")
	d["Name"], d["Email"], d["Stopped"] = p.Name, email, p.StoppedBy(email)
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, "stop", d)
}

// stopPost takes no notice of where the form is: mail programs post here for their readers, and who has the secret of
// the address has read its mail.
func (s *Server) stopPost(w http.ResponseWriter, r *http.Request) {
	p, email, err := s.Store.StopLinkOf(r.Context(), r.PathValue("token"))
	if err == nil {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		err = s.Store.StopAlerts(r.Context(), p.ID, email, r.PostFormValue("again") != "1")
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		s.Log.Error("stop messages", "err", err)
		http.Error(w, "internal error", 500)
	default:
		http.Redirect(w, r, "/stop/"+r.PathValue("token"), http.StatusSeeOther)
	}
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
	return s.PublicAudit && s.FreeAudit == nil && a.Public && a.Done() && slices.Contains(s.auditView(a).Files, "journeys.yaml") && slices.Contains(s.auditView(a).Files, "tracking-plan.yaml")
}

func (s *Server) renderAsk(w http.ResponseWriter, r *http.Request, code int, a *store.Audit, email, note string, err error) {
	d := s.page(r, "Daily checks for "+host(a.URL), "")
	d["Audit"], d["Email"], d["Note"], d["Error"], d["Owner"] = a, email, note, err, s.brandName(store.In(r.Context(), a.WorkspaceID))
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
