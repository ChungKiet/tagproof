package api

import (
	"strings"
	"testing"

	"tagproof/server/internal/diff"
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
