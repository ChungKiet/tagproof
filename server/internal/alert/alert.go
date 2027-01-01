// Package alert sends scan outcomes by email or to a webhook (Slack incoming webhooks, Discord /slack
// endpoints, Microsoft Teams workflows or any HTTP endpoint).
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
)

// Event is the structured payload. `text` makes it readable in Slack-compatible chats as is.
type Event struct {
	Text    string `json:"text"`
	Kind    string `json:"kind"` // new_errors | recovered | incomplete | scan_error | recon_new | recon_error | test | request
	Project string `json:"project"`
	ScanID  int64  `json:"scan_id,omitempty"`
	// ReconRunID is set on reconciliation alerts.
	ReconRunID int64          `json:"recon_run_id,omitempty"`
	Status     string         `json:"status"`
	Errors     int            `json:"errors"`
	Warnings   int            `json:"warnings"`
	ReportURL  string         `json:"report_url,omitempty"`
	New        []diff.Finding `json:"new,omitempty"`
	Resolved   []diff.Finding `json:"resolved,omitempty"`
	Message    string         `json:"message,omitempty"`
	// After names the change this scan was started for ("GTM-ABC version 42"): the first suspect, not a proof.
	After string `json:"after,omitempty"`
	// DeliveryID is the same each time one message is tried: a receiver that keeps it can leave out a repeated one.
	DeliveryID string `json:"delivery_id,omitempty"`
	// StopURL is where the reader of an email ends these messages. It is a secret of that one address.
	StopURL string `json:"-"`
	// Foot ends an email that is no alert, such as an invitation: why the reader gets it.
	Foot string `json:"-"`
	// Letter is set for such an email; Text says the same.
	Letter *Letter `json:"-"`
}

// Outcome is what the worker knows after a scan.
type Outcome struct {
	Project   string
	ScanID    int64
	Status    string // passed | failed | incomplete | error
	Errors    int
	Warnings  int
	Message   string
	ReportURL string
	// Opened and Fixed are the problems this scan saw for the first time and the ones it proved repaired. Closed ones are
	// gone too, but the settings changed, so nothing proves a repair. Why says more about a problem.
	Opened, Fixed, Closed []diff.Finding
	// Open is how many errors are open now, the new ones included.
	Open int
	// Back says that the scan before this one gave no result, and this one did.
	Back  bool
	After string // the release or change that started this scan
}

// Decide returns the alert to send, or nil when nothing worth a notification happened. A problem is told when it opens
// and when it is repaired, once each, so an hourly schedule does not spam the channel.
func Decide(o Outcome) *Event {
	ev := &Event{Project: o.Project, ScanID: o.ScanID, Status: o.Status, Errors: o.Errors, Warnings: o.Warnings, ReportURL: o.ReportURL, After: o.After}
	link := ""
	if o.ReportURL != "" {
		link = " · " + o.ReportURL
	}
	after := ""
	if o.After != "" {
		after = "\nFirst scan after: " + o.After
	}
	o.Opened, o.Fixed, o.Closed = once(o.Opened), once(o.Fixed), once(o.Closed)
	fresh := errorsOnly(o.Opened)
	tracking := slices.ContainsFunc(fresh, func(f diff.Finding) bool { return f.Rule != diff.StepFailed })
	ev.Resolved = errorsOnly(o.Fixed)
	switch {
	case o.Status == "error":
		if len(o.Opened) == 0 {
			return nil // known already
		}
		ev.Kind, ev.Message = "scan_error", o.Message
		ev.Text = fmt.Sprintf("⚠️ TagProof could not scan *%s* (scan #%d): %s", o.Project, o.ScanID, firstLine(o.Message))
		if why := o.Opened[0].Why; why != "" {
			ev.Text += "\nThis " + why + "."
		}
		return ev
	case tracking:
		ev.Kind, ev.New = "new_errors", fresh
		ev.Text = fmt.Sprintf("❌ *%s*: %s in scan #%d (%d open in total)%s%s%s", o.Project, count(len(fresh), "new tracking error"), o.ScanID, o.Open, link, after, bullets(fresh))
	case len(o.Opened) > 0:
		// Apart from tracking errors: the shop may have changed, or it kept the scan out.
		ev.Kind, ev.New = "incomplete", o.Opened
		none := " No tracking error in the part that ran."
		if o.Open > len(fresh) {
			none = ""
		}
		ev.Text = fmt.Sprintf("⚠️ *%s* could not be checked to the end in scan #%d.%s%s%s%s", o.Project, o.ScanID, none, link, after, bullets(o.Opened))
	case len(o.Fixed)+len(o.Closed) > 0 || o.Back:
		ev.Kind = "recovered"
		what := count(len(ev.Resolved), "error") + " fixed"
		if gone := errorsOnly(o.Closed); len(gone) > 0 { // passing something else is not a repair
			what += fmt.Sprintf(", %d %s", len(gone), gone[0].Why)
		}
		switch {
		case o.Status == "passed" && o.Open == 0:
			if len(ev.Resolved)+len(o.Closed) == 0 {
				what = "it could not be scanned before"
			}
			ev.Text = fmt.Sprintf("✅ *%s*: tracking checks pass again in scan #%d (%s)%s", o.Project, o.ScanID, what, link)
		case len(ev.Resolved) > 0:
			ev.Text = fmt.Sprintf("✅ *%s*: %s in scan #%d, %d still open%s%s", o.Project, what, o.ScanID, o.Open, link, bullets(ev.Resolved))
		case o.Back:
			ev.Text = fmt.Sprintf("✅ *%s* can be scanned again since scan #%d. %s still open.%s", o.Project, o.ScanID, count(o.Open, "known error"), link)
		default:
			return nil // no longer checked, while others are open: nothing to do about it
		}
		return ev
	default:
		return nil
	}
	if len(ev.Resolved) > 0 {
		ev.Text += fmt.Sprintf("\n✅ %s fixed:%s", count(len(ev.Resolved), "earlier error"), bullets(ev.Resolved))
	}
	return ev
}

// once keeps one entry for a problem that was seen in several steps.
func once(fs []diff.Finding) (out []diff.Finding) {
	for _, f := range fs {
		if !slices.ContainsFunc(out, func(x diff.Finding) bool { return x.Fingerprint == f.Fingerprint }) {
			out = append(out, f)
		}
	}
	return out
}

// bullets lists up to five problems, one per line.
func bullets(fs []diff.Finding) string {
	var b strings.Builder
	lines := messages(fs)
	for i, l := range lines {
		if i == 5 {
			fmt.Fprintf(&b, "\n• …and %d more", len(lines)-5)
			break
		}
		b.WriteString("\n• " + l)
	}
	return b.String()
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// messages writes each problem once and names the devices it was seen on.
func messages(fs []diff.Finding) []string {
	devices, why := map[string][]string{}, map[string]string{}
	var order []string
	for _, f := range fs {
		if f.Why != "" {
			why[f.Message] = f.Why
		}
		if _, ok := devices[f.Message]; !ok {
			order = append(order, f.Message)
			devices[f.Message] = nil
		}
		if f.Device != "" && f.Device != "(all)" && !slices.Contains(devices[f.Message], f.Device) {
			devices[f.Message] = append(devices[f.Message], f.Device)
		}
	}
	for i, m := range order {
		if d := devices[m]; len(d) > 0 {
			order[i] = m + " (" + strings.Join(d, ", ") + ")"
		}
		if why[m] != "" {
			order[i] += " [" + why[m] + "]"
		}
	}
	return order
}

func errorsOnly(fs []diff.Finding) []diff.Finding {
	var out []diff.Finding
	for _, f := range fs {
		if f.Severity == "error" {
			out = append(out, f)
		}
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// Sender posts events. The zero value uses a client with a 10 s timeout and cannot send email.
type Sender struct {
	Client *http.Client
	Mail   *Mailer
}

// Send delivers an event to a webhook URL or to a MailTarget.
func (s Sender) Send(ctx context.Context, target string, ev *Event) error {
	if to, ok := strings.CutPrefix(target, mailScheme); ok {
		if s.Mail == nil {
			return ErrNoMail
		}
		return s.Mail.Send(ctx, to, ev)
	}
	body, _ := json.Marshal(ev)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "tagproof-server")
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address: a webhook URL is a secret
		}
		return fmt.Errorf("webhook not reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}
