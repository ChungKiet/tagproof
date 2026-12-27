// Package testutil has fakes shared by the server tests.
package testutil

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"log/slog"
	"tagproof/server/internal/alert"
	"tagproof/server/internal/deliver"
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
	Hold        bool
	Upgrades    []scanner.UpgradeJob
	Drafts      []scanner.PlanChoices
	Nothing     bool // the new audit has no check the plan lacks
}

func (s *Scanner) Validate(ctx context.Context, journeys, plan string) error { return s.ValidateErr }

// Describe names one requirement for each line of the plan that has an id, and what the project says itself.
func (s *Scanner) Describe(ctx context.Context, job scanner.DescribeJob) (*scanner.Baseline, error) {
	if strings.Contains(job.Plan, "undescribable") {
		return nil, &scanner.ConfigError{Msg: "tracking-plan.yaml: the test says no"}
	}
	b := &scanner.Baseline{Site: job.BaseURL, Devices: job.Devices, Cookies: []string{"Consent is not checked."}, Visits: []scanner.BaselineVisit{{Name: "Customer", Devices: job.Devices}}}
	for _, m := range regexp.MustCompile(`(?m)id: *([\w.]+)`).FindAllStringSubmatch(job.Plan, -1) {
		tool, event, _ := strings.Cut(m[1], ".")
		r := scanner.Requirement{ID: m[1], Tool: strings.ToUpper(tool), Event: event, On: job.Devices, Must: []string{"sent once, not twice"}}
		r.Label = r.Name()
		b.Requirements = append(b.Requirements, r)
	}
	if job.ServerEvents {
		b.Other = append(b.Other, "Server events are checked.")
	}
	return b, nil
}

// UpgradePlan adds one line to each file, once, like a new check.
func (s *Scanner) UpgradePlan(ctx context.Context, job scanner.UpgradeJob) (*scanner.PlanUpgrade, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Upgrades = append(s.Upgrades, job)
	up := &scanner.PlanUpgrade{Journeys: job.Journeys, Plan: job.Plan, Added: []string{}, Notes: []string{"GA4 purchase: still checked"}}
	if s.Nothing || strings.Contains(job.Journeys, "# new check") {
		return up, nil
	}
	up.Added, up.Journeys, up.Plan = []string{"GA4 page_view: checked at 3 more steps"}, job.Journeys+"# new check\n", job.Plan+"# new event\n"
	return up, nil
}

// Preset copies the files as they are and says so: what the CLI leaves out is tested there.
func (s *Scanner) Preset(ctx context.Context, journeys, plan, site string) (*scanner.Preset, error) {
	return &scanner.Preset{Journeys: strings.ReplaceAll(journeys, "http://x", site), Plan: plan, LeftOut: []string{"The address x."}, LookAt: []string{"The pages."},
		Choices: scanner.PlanChoices{Actions: []string{"view_item"}, Devices: []string{"phone"}, Value: true, Currency: "EUR", Items: true, Consent: "strict"}}, nil
}

// DraftPlan accepts any choice with an action or an allowed purchase, and a consent rule.
func (s *Scanner) DraftPlan(ctx context.Context, auditFile string, c scanner.PlanChoices) (*scanner.PlanDraft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Drafts = append(s.Drafts, c)
	d := &scanner.PlanDraft{GA4IDs: []string{"G-TEST1"}, Actions: []scanner.DraftAction{{Event: "view_item", Label: "Looks at a product", Reached: true, Seen: "Sent on the computer."}, {Event: "begin_checkout", Label: "Starts the checkout", Seen: "The audit did not get this far."}}}
	if len(c.Actions) == 0 && !c.Purchase.Test {
		d.Errors = append(d.Errors, scanner.DraftError{Field: "actions", Message: "Choose at least one action."})
	}
	if c.Consent == "" {
		d.Errors = append(d.Errors, scanner.DraftError{Field: "consent", Message: "Choose the consent rule."})
	}
	if len(d.Errors) > 0 {
		return d, nil
	}
	r := &scanner.DraftResult{Journeys: "base_url: https://mine.example\njourneys:\n  - name: Customer\n", Plan: "name: requirements\n", Consent: []string{"Rule: " + c.Consent}, Untested: []string{"Whether GA4 counted it."}}
	if slices.Contains(c.Actions, "begin_checkout") {
		r.Unreachable = 1
	}
	for _, a := range c.Actions {
		r.Requirements = append(r.Requirements, scanner.DraftRequirement{Label: "Action", Event: a, On: []string{"computer"}})
	}
	if c.Purchase.Test {
		r.OrdersPerRun = 1
		r.Journeys += "  - name: Test order\n    places_order: true\n"
	}
	d.Result = r
	return d, nil
}

func (s *Scanner) Run(ctx context.Context, job scanner.Job) (*report.Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Jobs = append(s.Jobs, job)
	if job.Part != nil {
		job.Part(report.Part{ID: "0|desktop", Name: "Checkout · desktop", State: "running", Note: "Step 2 of 5: Pay"})
	}
	if s.OnRun != nil {
		s.OnRun(job.ServerRelay)
	}
	if s.Hold { // a scan that only ends when it is stopped
		_ = os.WriteFile(filepath.Join(job.OutDir, "scan.log"), []byte("half a scan"), 0o644)
		s.mu.Unlock()
		<-ctx.Done()
		s.mu.Lock()
		return nil, ctx.Err()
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
	To     []string
	Err    error
}

// Count and Last read what was sent while others may still send.
func (n *Notifier) Count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.Events)
}

func (n *Notifier) Last() (to, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.To[len(n.To)-1], n.Events[len(n.Events)-1].Text
}

func (n *Notifier) Send(ctx context.Context, target string, ev *alert.Event) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Events, n.To = append(n.Events, ev), append(n.To, target)
	return n.Err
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

// Deliver sends every message that is due.
func Deliver(t testing.TB, st *store.Store, n deliver.Notifier) {
	t.Helper()
	r := &deliver.Runner{Store: st, Notifier: n, Log: slog.New(slog.DiscardHandler)}
	for {
		worked, err := r.RunNext(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return
		}
	}
}

// Auditor writes the files of an audit like the real CLI.
type Auditor struct {
	Jobs   []scanner.AuditJob
	Err    error
	NoPlan bool // the site has no tracking: no monitoring files
	During func()
}

const auditJSON = `{"url":"https://mine.example/","title":"Mine","platform":"Shopify","isShop":true,"banner":{"found":true,"cmp":null},
"tools":[{"key":"ga4","name":"Google Analytics 4","ids":["G-TEST1"],"hits":3}],
"findings":[{"id":"consent-ga4","area":"consent","severity":"error","title":"Google Analytics runs before consent","what":"w","impact":"i","fix":"<b>fix</b>","evidence":["home page: page_view"]},
{"id":"q","area":"quality","severity":"warning","title":"Price sent as text","what":"w","impact":"i","fix":"f","evidence":[],"certainty":"check","verify":"Look in GA4 first"}],
"leads":[{"kind":"phone","name":"Phone number","result":"not_measured","note":"No tool was told"}],
"areas":[{"area":"consent","status":"fail","note":"1 tool ignores it"},{"area":"quality","status":"warning","note":"n"}],
"pages":{"visited":7},"limits":["Payment was not tested."],"summary":{"errors":1,"warnings":1,"checks":1,"passed":false}}`

func (a *Auditor) Audit(ctx context.Context, job scanner.AuditJob) (*scanner.AuditReport, error) {
	a.Jobs = append(a.Jobs, job)
	if err := os.MkdirAll(job.OutDir, 0o755); err != nil {
		return nil, err
	}
	job.Progress(50, "Checked 3 pages")
	if job.Part != nil {
		for _, p := range []report.Part{{ID: "home", Name: "Open the site", State: "done"}, {ID: "visit", Name: "Visit on a phone", State: "running", Note: "Add to cart"}, {ID: "report", Name: "Write the report", State: "waiting"}} {
			job.Part(p)
		}
	}
	if job.Seen != nil {
		job.Seen("Cookie banner: OneTrust")
	}
	if a.During != nil {
		a.During()
	}
	if a.Err != nil {
		return nil, a.Err
	}
	files := map[string]string{"audit.json": auditJSON, "audit.html": "<html>audit report<footer></footer></html>", "audit.pdf": "%PDF-1.4", "summary.pdf": "%PDF-1.4", "audit.log": "log"}
	if !a.NoPlan {
		files["journeys.yaml"], files["tracking-plan.yaml"] = "base_url: https://mine.example\njourneys:\n  - name: Shop\n", "name: mine.example\n"
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(job.OutDir, name), []byte(body), 0o644); err != nil {
			return nil, err
		}
	}
	return scanner.LoadAudit(filepath.Join(job.OutDir, "audit.json"))
}
