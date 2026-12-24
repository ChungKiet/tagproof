package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

// ---------- findings grouped by rule ----------

type findingGroup struct {
	Rule, Label, Severity string
	Vendors               string
	Journeys, Devices     int
	Findings              []diff.Finding
}

func groupFindings(fs []diff.Finding) []findingGroup {
	by := map[string]*findingGroup{}
	vendors, journeys, devices := map[string][]string{}, map[string]map[string]bool{}, map[string]map[string]bool{}
	var order []string
	for _, f := range fs {
		g := by[f.Rule]
		if g == nil {
			g = &findingGroup{Rule: f.Rule, Label: ruleLabel(f.Rule), Severity: "warning"}
			by[f.Rule] = g
			order = append(order, f.Rule)
			journeys[f.Rule], devices[f.Rule] = map[string]bool{}, map[string]bool{}
		}
		if f.Severity == "error" {
			g.Severity = "error"
		}
		for _, v := range vendorsOf(f) {
			if !slices.Contains(vendors[f.Rule], v) {
				vendors[f.Rule] = append(vendors[f.Rule], v)
			}
		}
		journeys[f.Rule][f.Journey], devices[f.Rule][f.Device] = true, true
		g.Findings = append(g.Findings, f)
	}
	out := make([]findingGroup, 0, len(order))
	for _, k := range order {
		g := by[k]
		vs := vendors[k]
		slices.SortFunc(vs, func(a, b string) int { return cmp.Compare(vendorRank(a), vendorRank(b)) })
		labels := make([]string, len(vs))
		for i, v := range vs {
			labels[i] = vendorLabel(v)
		}
		g.Vendors, g.Journeys, g.Devices = strings.Join(labels, " + "), len(journeys[k]), len(devices[k])
		slices.SortStableFunc(g.Findings, func(a, b diff.Finding) int {
			return cmp.Or(cmp.Compare(sevRank(a.Severity), sevRank(b.Severity)), cmp.Compare(a.Journey, b.Journey), cmp.Compare(a.Device, b.Device))
		})
		out = append(out, *g)
	}
	slices.SortStableFunc(out, func(a, b findingGroup) int {
		return cmp.Or(cmp.Compare(sevRank(a.Severity), sevRank(b.Severity)), cmp.Compare(len(b.Findings), len(a.Findings)))
	})
	return out
}

func sevRank(s string) int {
	if s == "error" {
		return 0
	}
	return 1
}

// ---------- problem matrix: journeys × tools ----------

type mxCell struct {
	Errors, Warnings int
	Hot              bool
	Edges            string
}

type mxRow struct {
	Journey string
	Note    string
	Cells   []mxCell
}

type problemMatrix struct {
	Cols                      []string
	Rows                      []mxRow
	Journeys, Vendors, Errors int
	Warnings                  int
}

func buildMatrix(journeys, planDest []string, fs []diff.Finding) *problemMatrix {
	var cols []string
	add := func(k string) {
		if k != "datalayer" && !slices.Contains(cols, k) {
			cols = append(cols, k)
		}
	}
	for _, k := range planDest {
		if _, ok := vendorLabels[k]; ok {
			add(k)
		}
	}
	for _, f := range fs {
		for _, k := range vendorsOf(f) {
			add(k)
		}
	}
	slices.SortFunc(cols, func(a, b string) int { return cmp.Compare(vendorRank(a), vendorRank(b)) })
	if len(cols) == 0 {
		return nil
	}
	rowIdx := map[string]int{}
	m := &problemMatrix{Cols: cols}
	addRow := func(j string) int {
		if i, ok := rowIdx[j]; ok {
			return i
		}
		rowIdx[j] = len(m.Rows)
		m.Rows = append(m.Rows, mxRow{Journey: j, Cells: make([]mxCell, len(cols))})
		return rowIdx[j]
	}
	for _, j := range journeys {
		addRow(j)
	}
	devs := map[string]map[string]bool{}
	for _, f := range fs {
		ri := addRow(f.Journey)
		if devs[f.Journey] == nil {
			devs[f.Journey] = map[string]bool{}
		}
		devs[f.Journey][f.Device] = true
		for _, k := range vendorsOf(f) {
			ci := slices.Index(cols, k)
			if ci < 0 {
				continue
			}
			if f.Severity == "error" {
				m.Rows[ri].Cells[ci].Errors++
			} else {
				m.Rows[ri].Cells[ci].Warnings++
			}
		}
		if f.Severity == "error" {
			m.Errors++
		} else {
			m.Warnings++
		}
	}
	hotCols := map[int]bool{}
	for ri := range m.Rows {
		row := &m.Rows[ri]
		if len(devs[row.Journey]) > 0 {
			ds := make([]string, 0, len(devs[row.Journey]))
			for d := range devs[row.Journey] {
				ds = append(ds, d)
			}
			slices.Sort(ds)
			row.Note = strings.Join(ds, ", ")
		}
		hot := false
		for ci := range row.Cells {
			if row.Cells[ci].Errors > 0 {
				row.Cells[ci].Hot, hot, hotCols[ci] = true, true, true
			}
		}
		if hot {
			m.Journeys++
		}
	}
	m.Vendors = len(hotCols)
	isHot := func(ri, ci int) bool {
		return ri >= 0 && ri < len(m.Rows) && ci >= 0 && ci < len(cols) && m.Rows[ri].Cells[ci].Hot
	}
	for ri := range m.Rows {
		for ci := range m.Rows[ri].Cells {
			if !isHot(ri, ci) {
				continue
			}
			var e []string
			if !isHot(ri, ci-1) {
				e = append(e, "edge-l")
			}
			if !isHot(ri, ci+1) {
				e = append(e, "edge-r")
			}
			if !isHot(ri-1, ci) {
				e = append(e, "edge-t")
			}
			if !isHot(ri+1, ci) {
				e = append(e, "edge-b")
			}
			m.Rows[ri].Cells[ci].Edges = strings.Join(e, " ")
		}
	}
	return m
}

// ---------- the tracking gate: findings rolled up into release checks ----------

type gateCheck struct {
	Label            string
	Errors, Warnings int
	Class, Value     string
	Sq               squares
}

var gateChecks = []struct {
	Label string
	Rules []string
}{
	{"Expected events sent", []string{"missing_event", "step_failed", "never_observed", "gtm_tag_not_sent"}},
	{"Consent respected", []string{"consent_violation", "consent_not_updated"}},
	{"Parameters match the plan", []string{"missing_param", "wrong_type", "invalid_value", "missing_items", "item_field", "item_missing_field", "value_mismatch"}},
	{"Tools agree with each other", []string{"cross_tool_mismatch", "inconsistent"}},
	{"No duplicate conversions", []string{"duplicate_event", "duplicate_transaction", "missing_event_id"}},
	{"No personal data sent", []string{"pii_leak"}},
	{"Only planned events", []string{"unexpected_event", "unplanned_event", "hit_outside_gtm"}},
}

func buildGate(fs []diff.Finding) []gateCheck {
	out := make([]gateCheck, len(gateChecks))
	other := gateCheck{Label: "Other checks"}
	for i, c := range gateChecks {
		out[i].Label = c.Label
	}
	for _, f := range fs {
		gc := &other
		for i, c := range gateChecks {
			if slices.Contains(c.Rules, f.Rule) {
				gc = &out[i]
				break
			}
		}
		if f.Severity == "error" {
			gc.Errors++
		} else {
			gc.Warnings++
		}
	}
	if other.Errors+other.Warnings > 0 {
		out = append(out, other)
	}
	for i := range out {
		c := &out[i]
		c.Sq = squaresFor(c.Errors, c.Warnings, 30)
		switch {
		case c.Errors > 0:
			c.Class, c.Value = "bad", fmt.Sprintf("%d ✗", c.Errors)
		case c.Warnings > 0:
			c.Class, c.Value = "warn", fmt.Sprintf("%d ⚠", c.Warnings)
		default:
			c.Class, c.Value = "ok", "✓"
		}
	}
	return out
}

// ---------- page ----------

type tab struct {
	Key, Label string
	Count      int
}

type runItem struct {
	store.Scan
	Tag, TagClass string
	Current       bool
}

func (s *Server) uiScan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	det, err := s.scanDetail(ctx, id, 0)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	p, err := s.Store.GetProject(ctx, det.Scan.ProjectID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sc := det.Scan
	d := s.page(r, fmt.Sprintf("Scan #%d · %s", id, p.Name), "projects")
	d["Scan"], d["Project"], d["Files"], d["Gate"] = sc, p, det.Files, gateOf(sc.Status)
	d["HasReport"] = slices.Contains(det.Files, "report.html")
	d["Running"] = sc.Status == store.StatusQueued || sc.Status == store.StatusRunning
	if d["Running"].(bool) {
		d["Refresh"] = 3
	}

	// Runs list and change log come from the project's history.
	scans, _ := s.Store.ListScans(ctx, p.ID, 12)
	var base int64
	if det.ComparedTo != nil {
		base = *det.ComparedTo
	}
	var runs []runItem
	seen := false
	for _, x := range scans[:min(len(scans), 7)] {
		runs = append(runs, runFor(x, id, base))
		seen = seen || x.ID == id
	}
	if !seen {
		runs = append(runs, runFor(*sc, id, base))
	}
	d["Runs"], d["Log"] = runs, changeLog(scans, p.Name, p.ID, 6)
	d["DeployURL"] = s.PublicURL + "/hooks/deploy/" + p.DeployToken

	// Hits per completed scan, and per tool for this one.
	var hits []int
	for i := len(scans) - 1; i >= 0; i-- {
		if scans[i].Done() {
			hits = append(hits, scans[i].Hits)
		}
	}
	if len(hits) > 1 {
		d["HitsSpark"] = sparkPoints(hits, 280, 44)
		d["HitsLast"] = lastPoint(hits, 280, 44)
	}
	if vols, err := s.Store.EventVolumes(ctx, p.ID, 30); err == nil {
		per := map[string]int{}
		for _, v := range vols {
			if v.ScanID == id {
				per[v.Destination] += v.Count
			}
		}
		var parts []string
		for _, k := range append(slices.Clone(vendorOrder), "other") {
			if n := per[k]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", vendorLabel(k), n))
			}
		}
		d["HitsByVendor"] = strings.Join(parts, " · ")
	}

	if !sc.Done() {
		s.render(w, "scan", d)
		return
	}

	journeys := journeyNames(p.Journeys)
	d["Matrix"] = buildMatrix(journeys, planVendors(p.Plan), det.Findings)
	d["GateChecks"] = buildGate(det.Findings)

	tabKey := r.URL.Query().Get("tab")
	var shown []diff.Finding
	if det.Diff != nil {
		d["Diff"], d["ComparedTo"] = det.Diff, *det.ComparedTo
		d["Tabs"] = []tab{{"new", "New", len(det.Diff.New)}, {"open", "Still open", len(det.Diff.Persisting)}, {"fixed", "Fixed", len(det.Diff.Resolved)}, {"all", "All", len(det.Findings)}}
		if tabKey == "" {
			tabKey = "all"
			if len(det.Diff.New) > 0 {
				tabKey = "new"
			}
		}
		switch tabKey {
		case "new":
			shown = det.Diff.New
		case "open":
			shown = det.Diff.Persisting
		case "fixed":
			shown = det.Diff.Resolved
		default:
			tabKey, shown = "all", det.Findings
		}
	} else {
		tabKey, shown = "all", det.Findings
		d["Tabs"] = []tab{{"all", "All", len(det.Findings)}}
	}
	d["Tab"], d["Groups"] = tabKey, groupFindings(shown)
	empty := map[string][2]string{
		"new":   {"Nothing new", "No problem appeared since the previous scan."},
		"open":  {"Nothing carried over", "No problem from the previous scan is still open."},
		"fixed": {"Nothing fixed", "No problem from the previous scan disappeared."},
		"all":   {"Clean scan", "Every journey sent what the tracking plan expects."},
	}[tabKey]
	d["EmptyTitle"], d["EmptyText"] = empty[0], empty[1]
	s.render(w, "scan", d)
}

func runFor(x store.Scan, current, base int64) runItem {
	it := runItem{Scan: x, Current: x.ID == current}
	switch {
	case x.ID == current:
		it.Tag, it.TagClass = "viewing", "tag-ink"
	case x.ID == base:
		it.Tag, it.TagClass = "baseline", ""
	case x.Status == store.StatusPassed:
		it.Tag, it.TagClass = "passed", "tag-green"
	case x.Status == store.StatusFailed:
		it.Tag, it.TagClass = "blocked", "tag-red"
	case x.Status == store.StatusError:
		it.Tag, it.TagClass = "error", "tag-amber"
	default:
		it.Tag = x.Status
	}
	return it
}

func lastPoint(vals []int, w, h int) [2]float64 {
	top := max(slices.Max(vals), 1)
	return [2]float64{float64(w), float64(h-2) - float64(vals[len(vals)-1])*float64(h-4)/float64(top)}
}
