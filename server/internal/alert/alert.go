// Package alert posts scan outcomes to a webhook (Slack incoming webhooks, Discord /slack endpoints,
// Microsoft Teams workflows or any HTTP endpoint).
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tagproof/server/internal/diff"
)

// Event is the structured payload. `text` makes it readable in Slack-compatible chats as is.
type Event struct {
	Text    string `json:"text"`
	Kind    string `json:"kind"` // new_errors | recovered | scan_error | recon_new | recon_error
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
	Status      string // passed | failed | error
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
	case o.Diff.NewErrors() > 0:
		ev.Kind = "new_errors"
		ev.New = errorsOnly(o.Diff.New)
		var b strings.Builder
		fmt.Fprintf(&b, "❌ *%s*: %d new tracking error(s) in scan #%d (%d open in total)%s", o.Project, len(ev.New), o.ScanID, o.Errors, link)
		if o.After != "" {
			fmt.Fprintf(&b, "\nFirst scan after: %s", o.After)
		}
		for i, f := range ev.New {
			if i == 5 {
				fmt.Fprintf(&b, "\n• …and %d more", len(ev.New)-5)
				break
			}
			fmt.Fprintf(&b, "\n• %s", f.Message)
		}
		ev.Text = b.String()
	case o.Status == "passed" && o.HadPrevious && o.PrevStatus != "passed":
		ev.Kind = "recovered"
		ev.Resolved = errorsOnly(o.Diff.Resolved)
		ev.Text = fmt.Sprintf("✅ *%s*: tracking checks pass again in scan #%d (%d error(s) fixed)%s", o.Project, o.ScanID, len(ev.Resolved), link)
	default:
		return nil
	}
	return ev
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

// Sender posts events. The zero value uses a client with a 10 s timeout.
type Sender struct{ Client *http.Client }

func (s Sender) Send(ctx context.Context, url string, ev *Event) error {
	body, _ := json.Marshal(ev)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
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
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}
