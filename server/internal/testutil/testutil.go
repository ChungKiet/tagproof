// Package testutil has fakes shared by the server tests.
package testutil

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

func OpenStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func Issue(fp, rule, sev string) report.Issue {
	return report.Issue{Fingerprint: fp, Rule: rule, Severity: sev, Message: rule + " on " + fp, Journey: "Checkout", Device: "desktop-chrome"}
}

// Report builds a report with the given issues and a few hits.
func Report(issues ...report.Issue) *report.Report {
	r := &report.Report{Plan: "demo", Issues: issues}
	r.Runs = []report.Run{{Journey: "Checkout", Device: "desktop-chrome", Hits: []report.Hit{
		{Destination: "ga4", Event: "page_view"}, {Destination: "ga4", Event: "page_view"}, {Destination: "meta", Event: "Purchase"},
	}}}
	for _, i := range issues {
		if i.Severity == "error" {
			r.Summary.Errors++
		} else {
			r.Summary.Warnings++
		}
	}
	r.Summary.Runs, r.Summary.Hits, r.Summary.Passed = 1, 3, r.Summary.Errors == 0
	return r
}

// Scanner returns queued results in order and writes report.json like the real CLI.
type Scanner struct {
	mu          sync.Mutex
	Results     []*report.Report
	Errs        []error
	ValidateErr error
	Jobs        []scanner.Job
	OnRun       func(serverRelay string) // called during Run, like the CLI working
}

func (s *Scanner) Validate(ctx context.Context, journeys, plan string) error { return s.ValidateErr }

func (s *Scanner) Run(ctx context.Context, job scanner.Job) (*report.Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Jobs = append(s.Jobs, job)
	if s.OnRun != nil {
		s.OnRun(job.ServerRelay)
	}
	if len(s.Errs) > 0 {
		err := s.Errs[0]
		s.Errs = s.Errs[1:]
		if err != nil {
			return nil, err
		}
	}
	r := s.Results[0]
	if len(s.Results) > 1 {
		s.Results = s.Results[1:]
	}
	b, _ := json.Marshal(r)
	_ = os.WriteFile(filepath.Join(job.OutDir, "report.json"), b, 0o644)
	_ = os.WriteFile(filepath.Join(job.OutDir, "report.html"), []byte("<html>report</html>"), 0o644)
	return r, nil
}

// Notifier records alerts.
type Notifier struct {
	mu     sync.Mutex
	Events []*alert.Event
}

func (n *Notifier) Send(ctx context.Context, url string, ev *alert.Event) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Events = append(n.Events, ev)
	return nil
}

func (n *Notifier) Kinds() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, e := range n.Events {
		out = append(out, e.Kind)
	}
	return out
}
