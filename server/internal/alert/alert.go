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
}

// Outcome is what the worker knows after a scan.
type Outcome struct {
	Project     string
	ScanID      int64
	Status      string // passed | failed | incomplete | error
	Errors      int
	Warnings    int
	Message     string
	ReportURL   string
	Diff        diff.Result
	HadPrevious bool
	PrevStatus  string
	After       string // the release or change that started this scan
}

// Decide returns the alert to send, or nil when nothing worth a notification happened.
// Alerts fire on change, not on every failing scan, so an hourly schedule does not spam the channel.
func Decide(o Outcome) *Event {
	ev := &Event{Project: o.Project, ScanID: o.ScanID, Status: o.Status, Errors: o.Errors, Warnings: o.Warnings, ReportURL: o.ReportURL, After: o.After}
	link := ""
	if o.ReportURL != "" {
		link = " · " + o.ReportURL
	}
	switch {
	case o.Status == "error":
		if o.HadPrevious && o.PrevStatus == "error" {
			return nil
		}
		ev.Kind, ev.Message = "scan_error", o.Message
		ev.Text = fmt.Sprintf("⚠️ TagProof could not scan *%s* (scan #%d): %s", o.Project, o.ScanID, firstLine(o.Message))
	case o.Status == "incomplete":
		// Reported once, and apart from tracking errors: the shop may have changed, or it kept the scan out.
		if o.HadPrevious && o.PrevStatus == "incomplete" {
			return nil
		}
		for _, f := range append(append([]diff.Finding{}, o.Diff.New...), o.Diff.Persisting...) {
			if f.Rule == diff.StepFailed || f.Rule == diff.NotChecked {
				ev.New = append(ev.New, f)
			}
		}
		ev.Kind = "incomplete"
		ev.Text = fmt.Sprintf("⚠️ *%s* could not be checked to the end in scan #%d. No tracking error in the part that ran.%s", o.Project, o.ScanID, link)
		if o.After != "" {
			ev.Text += "\nFirst scan after: " + o.After
		}
		for i, l := range messages(ev.New) {
			if i == 5 {
				break
			}
			ev.Text += "\n• " + l
		}
	case o.Diff.NewErrors() > 0:
		ev.Kind = "new_errors"
		ev.New = errorsOnly(o.Diff.New)
		var b strings.Builder
		fmt.Fprintf(&b, "❌ *%s*: %s in scan #%d (%d open in total)%s", o.Project, count(len(ev.New), "new tracking error"), o.ScanID, o.Errors, link)
		if o.After != "" {
			fmt.Fprintf(&b, "\nFirst scan after: %s", o.After)
		}
		lines := messages(ev.New)
		for i, l := range lines {
			if i == 5 {
				fmt.Fprintf(&b, "\n• …and %d more", len(lines)-5)
				break
			}
			b.WriteString("\n• " + l)
		}
		ev.Text = b.String()
	case o.Status == "passed" && o.HadPrevious && o.PrevStatus != "passed":
		ev.Kind = "recovered"
		ev.Resolved = errorsOnly(o.Diff.Resolved)
		what := count(len(ev.Resolved), "error") + " fixed"
		if open := errorsOnly(o.Diff.Unverified); len(open) > 0 { // passing something else is not a repair
			what += fmt.Sprintf(", %d cannot be compared: %s", len(open), open[0].Why)
		}
		ev.Text = fmt.Sprintf("✅ *%s*: tracking checks pass again in scan #%d (%s)%s", o.Project, o.ScanID, what, link)
	default:
		return nil
	}
	return ev
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// messages writes each problem once and names the devices it was seen on.
func messages(fs []diff.Finding) []string {
	devices := map[string][]string{}
	var order []string
	for _, f := range fs {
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
