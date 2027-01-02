package api

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/diff"
	"tagproof/server/internal/reconreport"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// The demo at /demo shows the three parts of TagProof on a sample shop, to anyone and without an account.
// It reads only the files built into the server (made by scripts/demo-data.mjs), never the database.

//go:embed web/demo web/example-audit.json
var demoFS embed.FS

type demoScan struct {
	Summary    report.Summary `json:"summary"`
	DurationMs int64          `json:"durationMs"`
	Issues     []report.Issue `json:"issues"`
}

func (d demoScan) findings() []diff.Finding {
	out := make([]diff.Finding, 0, len(d.Issues))
	for _, i := range d.Issues {
		out = append(out, diff.Finding{Fingerprint: i.Key(), Rule: i.Rule, Severity: i.Severity, Message: i.Message, Journey: i.Journey, Device: i.Device, Where: i.Where})
	}
	return out
}

type demoData struct {
	audit               scanner.AuditReport
	good, bad           demoScan
	orders              int
	recon               store.ReconSummary
	incidents, findings []reconIssueRow
}

var loadDemo = sync.OnceValues(func() (*demoData, error) {
	var d demoData
	var scans struct{ Good, Bad demoScan }
	var rep reconreport.Report
	for name, into := range map[string]any{"web/example-audit.json": &d.audit, "web/demo/scans.json": &scans, "web/demo/orders.json": &rep} {
		b, err := demoFS.ReadFile(name)
		if err == nil {
			err = json.Unmarshal(b, into)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	d.good, d.bad = scans.Good, scans.Bad
	if rep.Recon == nil {
		return nil, fmt.Errorf("web/demo/orders.json has no orders")
	}
	d.orders = rep.Recon.Orders
	var issues []store.ReconIssue
	d.recon, issues = reconsvc.Digest(rep)
	for _, i := range issues {
		if i.Kind == "incident" {
			d.incidents = append(d.incidents, reconIssueRow{ReconIssue: i})
		} else {
			d.findings = append(d.findings, reconIssueRow{ReconIssue: i})
		}
	}
	return &d, nil
})

const (
	demoShop    = "demo-shop.example"
	demoBreaks  = "GTM-DEMO123 version 42 (was 41)"
	demoRepairs = "GTM-DEMO123 version 43 (was 42)"
)

// demoHistory is a made-up calendar, ending this morning, around the two real scans. Newest first.
func demoHistory(d *demoData, now time.Time) []store.Scan {
	now = now.Local()
	morning := time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, now.Location())
	if now.Before(morning.Add(5 * time.Minute)) {
		morning = morning.AddDate(0, 0, -1)
	}
	var out []store.Scan
	add := func(at time.Time, trigger, ref string, of demoScan) {
		end := at.Add(time.Duration(of.DurationMs) * time.Millisecond)
		st := store.StatusPassed
		if !of.Summary.Passed {
			st = store.StatusFailed
		}
		out = append(out, store.Scan{ID: int64(len(out) + 1), Status: st, Trigger: trigger, TriggerRef: ref, QueuedAt: at, StartedAt: &at, FinishedAt: &end,
			Runs: of.Summary.Runs, Hits: of.Summary.Hits, Errors: of.Summary.Errors, Warnings: of.Summary.Warnings})
	}
	for ago := 11; ago >= 0; ago-- {
		day := morning.AddDate(0, 0, -ago)
		if ago == 3 {
			add(day, "schedule", "", d.bad)
			add(day.Add(4*time.Hour+35*time.Minute), "deploy", demoRepairs, d.good)
			continue
		}
		add(day, "schedule", "", d.good)
		if ago == 4 {
			add(day.Add(8*time.Hour+20*time.Minute), "deploy", demoBreaks, d.bad)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// demoAlert is the message TagProof really sends for such a scan, one entry per line.
type demoAlert struct {
	Scan  store.Scan
	Lines []string
}

func newDemoAlert(sc store.Scan, before, now []diff.Finding) demoAlert {
	cmp := diff.Compare(before, now, "")
	ev := alert.Decide(alert.Outcome{Project: demoShop, ScanID: sc.ID, Status: sc.Status, Errors: sc.Errors, Warnings: sc.Warnings,
		Opened: cmp.New, Fixed: cmp.Resolved, Open: sc.Errors, After: sc.TriggerRef})
	a := demoAlert{Scan: sc}
	if ev != nil {
		a.Lines = strings.Split(strings.ReplaceAll(ev.Text, "*", ""), "\n") // *bold* in Slack
	}
	return a
}

func (s *Server) demoPage(w http.ResponseWriter, r *http.Request, step int, title string, fill func(d *demoData, page map[string]any)) {
	d, err := loadDemo()
	if err != nil {
		s.Log.Error("demo", "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	p := s.page(r, title, "")
	p["FromStart"] = r.URL.Query().Get("from") == "start"
	p["Step"], p["PublicAudit"], p["Shop"] = step, s.PublicAudit, demoShop
	p["Audit"], p["Orders"], p["Recon"], p["Sheet"] = &d.audit, d.orders, d.recon, auditSheet(&d.audit)
	if fill != nil {
		fill(d, p)
	}
	s.render(w, [...]string{"demo", "demo-report", "demo-monitoring", "demo-orders"}[step], p)
}

func (s *Server) demoStart(w http.ResponseWriter, r *http.Request) {
	s.demoPage(w, r, 0, "Demo", nil)
}

func (s *Server) demoReport(w http.ResponseWriter, r *http.Request) {
	s.demoPage(w, r, 1, "Demo: the report", func(d *demoData, p map[string]any) {
		sum := d.audit.Summary
		p["Gate"] = gateOfAudit(store.Audit{Status: store.AuditDone, Errors: sum.Errors, Warnings: sum.Warnings})
		areas := make([]store.AuditArea, 0, len(d.audit.Areas))
		for _, a := range d.audit.Areas {
			areas = append(areas, store.AuditArea(a))
		}
		m := auditSheet(&d.audit)
		m.Linked = true
		p["Sheet"] = m
		p["Health"] = trackingHealth(areas)
		p["Sample"], p["Issues"] = true, issueGroups(d.audit.Findings, m, clues(investigate(&d.audit)), nil)
		p["Report"], p["Areas"], p["Improve"] = &d.audit, leadTo(auditAreaRows(areas), d.audit.Findings), sum.Warnings-sum.Checks
	})
}

func (s *Server) demoMonitoring(w http.ResponseWriter, r *http.Request) {
	s.demoPage(w, r, 2, "Demo: every day", func(d *demoData, p map[string]any) {
		scans := demoHistory(d, time.Now())
		db := buildDeadband(scans, 30, 960)
		db.Link = false
		for i, sc := range scans {
			switch sc.TriggerRef {
			case demoBreaks:
				p["Broke"], p["Quiet"] = newDemoAlert(sc, d.good.findings(), d.bad.findings()), scans[i-1]
			case demoRepairs:
				p["Fixed"] = newDemoAlert(sc, d.bad.findings(), d.good.findings())
			}
		}
		p["Scans"], p["Deadband"], p["Gate"], p["Groups"] = scans, db, gateOf(scans[0].Status), groupFindings(d.bad.findings())
	})
}

func (s *Server) demoOrders(w http.ResponseWriter, r *http.Request) {
	s.demoPage(w, r, 3, "Demo: real orders", func(d *demoData, p map[string]any) {
		p["Dests"], p["Findings"], p["Incidents"] = reconDestRows(d.recon.Destinations), d.findings, d.incidents
	})
}

// demoFile serves one of the two full reports behind the demo.
func (s *Server) demoFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		http.ServeFileFS(w, r, demoFS, "web/demo/"+name)
	}
}
