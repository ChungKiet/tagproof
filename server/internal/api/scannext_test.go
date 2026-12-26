package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
)

func TestScanNext(t *testing.T) {
	step := []diff.Finding{{Rule: diff.StepFailed, Severity: "error"}}
	for _, c := range []struct {
		sc    store.Scan
		first []findingGroup
		fs    []diff.Finding
		want  string
	}{
		{store.Scan{Status: store.StatusFailed}, []findingGroup{{Rule: "missing_event", Label: "Event missing"}}, step, `Repair "Event missing" first`},
		{store.Scan{Status: store.StatusIncomplete}, []findingGroup{{Rule: diff.StepFailed}}, step, "which step could not run"},
		{store.Scan{Status: store.StatusIncomplete}, nil, nil, "Do not take this scan for a pass"},
		{store.Scan{Status: store.StatusPassed, Warnings: 2}, nil, nil, "Nothing blocks the release"},
		{store.Scan{Status: store.StatusPassed}, nil, nil, "Nothing to repair."},
	} {
		if got := scanNext(&c.sc, c.first, c.fs); !strings.Contains(got, c.want) {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestExampleSaysWhere(t *testing.T) {
	d, err := loadDemo()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range d.audit.Findings {
		if len(f.Seen) == 0 {
			t.Errorf("%s does not say where", f.ID)
		}
	}
	if clockUTC("") != "" || pagePath("https://a.example") != "/" {
		t.Error("empty values")
	}
}

func TestTicketForEveryRule(t *testing.T) {
	for rule := range ruleLabels {
		if ruleExpected[rule] == "" {
			t.Errorf("no expected result for %s", rule)
		}
	}
}

func TestScanTicket(t *testing.T) {
	at := time.Date(2026, 12, 26, 10, 11, 0, 0, time.UTC)
	f := diff.Finding{Rule: "missing_event", Severity: "error", Message: `GA4 "purchase" was not sent after "Pay".`, Journey: "Buy", Device: "iphone",
		Where: &diff.Where{Step: "Pay", N: 2, Of: 3, Consent: "Accepted", URL: "https://a.example/thanks?email=***", At: "2026-12-26T10:11:12.000Z"}}
	fs := []diff.Finding{f}
	for range 9 {
		fs = append(fs, f)
	}
	rep := &report.Report{BaseURL: "https://a.example", Runs: []report.Run{{Journey: "Buy", Device: "iphone"}}}
	if err := json.Unmarshal([]byte(`[{"label":"Open the cart","ok":true},{"label":"Pay","ok":true},{"label":"Reload","ok":true}]`), &rep.Runs[0].Steps); err != nil {
		t.Fatal(err)
	}
	got := scanTicket(groupFindings(fs)[0], &store.Project{}, &store.Scan{ID: 7, StartedAt: &at}, rep)
	for _, want := range []string{
		"[Fix] Event not sent (10)", "Site: https://a.example", "Seen: scan #7, 2026-12-26 10:11:00 UTC", "Expected:\nThe event named below", "Actual:\n- GA4 \"purchase\"",
		"step 2 of 3, cookies: accepted, 10:11:12 UTC", "- and 2 more in scan #7", "2. Open the cart\n3. Pay (/thanks?email=***)", "How to fix:", "Close when:\nA new scan", "on iphone", "this stays open",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "Reload") {
		t.Error("steps after the finding are listed")
	}
}
