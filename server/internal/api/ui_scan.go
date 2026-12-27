package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
)

// ---------- findings grouped by rule ----------

type findingGroup struct {
	Rule, Label, Severity string
	Vendors, Hint         string
	Journeys, Devices     int
	Findings              []diff.Finding
	Ticket                string // text to hand over; empty without a report
}

func groupFindings(fs []diff.Finding) []findingGroup {
	by := map[string]*findingGroup{}
	vendors, journeys, devices := map[string][]string{}, map[string]map[string]bool{}, map[string]map[string]bool{}
	var order []string
	for _, f := range fs {
		g := by[f.Rule]
		if g == nil {
			g = &findingGroup{Rule: f.Rule, Label: ruleLabel(f.Rule), Hint: ruleHint(f.Rule), Severity: "warning"}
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
		g.Vendors, g.Journeys, g.Devices = strings.Join(labels, " · "), len(journeys[k]), len(devices[k])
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
	Sq               []string // mxSlots squares: e, w, then n (rest of a problem cell) or g (clean)
}

const mxSlots = 24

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
	Unit                      int // findings per square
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
	// Every cell is a block of squares; the busiest cell fills its block.
	busiest := 1
	for _, row := range m.Rows {
		for _, c := range row.Cells {
			busiest = max(busiest, c.Errors+c.Warnings)
		}
	}
	m.Unit = ceilDiv(busiest, mxSlots)
	for ri := range m.Rows {
		for ci := range m.Rows[ri].Cells {
			c := &m.Rows[ri].Cells[ci]
			e, w := ceilDiv(c.Errors, m.Unit), ceilDiv(c.Warnings, m.Unit)
			rest := "g"
			if e+w > 0 {
				rest = "n"
			}
			c.Sq = make([]string, mxSlots)
			for k := range c.Sq {
				switch {
				case k < e:
					c.Sq[k] = "e"
				case k < e+w:
					c.Sq[k] = "w"
				default:
					c.Sq[k] = rest
				}
			}
		}
	}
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
	{"Expected events sent", []string{"missing_event", "step_failed", "never_observed", "requirement_not_checked", "gtm_tag_not_sent"}},
	{"Consent respected", []string{"consent_violation", "consent_not_updated", "server_consent_violation"}},
	{"Parameters match the plan", []string{"missing_param", "wrong_type", "invalid_value", "missing_items", "item_field", "item_missing_field", "value_mismatch"}},
	{"Tools agree with each other", []string{"cross_tool_mismatch", "inconsistent"}},
	{"No duplicate conversions", []string{"duplicate_event", "duplicate_transaction", "missing_event_id"}},
	{"No personal data sent", []string{"pii_leak", "server_unhashed_pii"}},
	{"Server events deduplicate", []string{"server_event_missing", "server_dedup_missing_id", "server_dedup_id_mismatch",
		"server_event_name_mismatch", "server_double_count", "server_identity_mismatch", "server_value_mismatch",
		"server_bad_timestamp", "server_missing_required", "server_match_keys"}},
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

// gateScore is the ring on top of the gate: how many checks pass.
type gateScore struct {
	Pass, Total int
	Dash        string // stroke-dasharray for the ring
	Class       string
}

const ringC = 2 * 3.14159265 * 30 // circumference of the r=30 ring

func scoreOf(cs []gateCheck) gateScore {
	g := gateScore{Total: len(cs)}
	bad := false
	for _, c := range cs {
		switch c.Class {
		case "ok":
			g.Pass++
		case "bad":
			bad = true
		}
	}
	if g.Total > 0 {
		g.Dash = fmt.Sprintf("%.1f %.1f", ringC*float64(g.Pass)/float64(g.Total), ringC)
	}
	g.Class = "ok"
	if bad {
		g.Class = "bad"
	} else if g.Pass < g.Total {
		g.Class = "warn"
	}
	return g
}

// ---------- register: each rule, baseline count against this scan ----------

type regRow struct {
	Rule, Label, Severity string
	Base, Cur             int
	Unsure                int // of Base: gone, but this scan did not look at the same thing
	Evidence, Class       string
	order                 int
}

func buildRegister(r *diff.Result) []regRow {
	by := map[string]*regRow{}
	get := func(f diff.Finding) *regRow {
		x := by[f.Rule]
		if x == nil {
			x = &regRow{Rule: f.Rule, Label: ruleLabel(f.Rule), Severity: "warning"}
			by[f.Rule] = x
		}
		if f.Severity == "error" {
			x.Severity = "error"
		}
		return x
	}
	for _, f := range r.New {
		get(f).Cur++
	}
	for _, f := range r.Persisting {
		x := get(f)
		x.Cur++
		x.Base++
	}
	for _, f := range r.Resolved {
		get(f).Base++
	}
	for _, f := range r.Unverified {
		x := get(f)
		x.Base++
		x.Unsure++
	}
	out := make([]regRow, 0, len(by))
	for _, x := range by {
		switch {
		case x.Base == 0:
			x.Evidence, x.Class, x.order = "new", "bad", 0
		case x.Unsure > 0 && x.Cur <= x.Base:
			x.Evidence, x.Class, x.order = fmt.Sprintf("%d cannot be compared", x.Unsure), "", 2
		case x.Cur == 0:
			x.Evidence, x.Class, x.order = "fixed", "ok", 4
		case x.Cur > x.Base:
			x.Evidence, x.Class, x.order = fmt.Sprintf("worse · +%d", x.Cur-x.Base), "bad", 1
		case x.Cur < x.Base:
			x.Evidence, x.Class, x.order = fmt.Sprintf("better · −%d", x.Base-x.Cur), "ok", 3
		default:
			x.Evidence, x.Class, x.order = "unchanged", "", 2
		}
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b regRow) int {
		return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(sevRank(a.Severity), sevRank(b.Severity)),
			cmp.Compare(b.Cur+b.Base, a.Cur+a.Base), cmp.Compare(a.Rule, b.Rule))
	})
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
	d["Running"], d["Waits"] = sc.Status == store.StatusQueued || sc.Status == store.StatusRunning, waits(sc)
	if waits(sc) {
		d["Refresh"] = 30
	} else if d["Running"].(bool) {
		d["Refresh"] = 3
	}
	if sc.Status == store.StatusQueued && !waits(sc) {
		n, each, err := s.Store.ScansAhead(ctx, sc)
		if err != nil {
			s.Log.Warn("waiting time", "err", err)
		} else if workers := max(s.Limits.Workers, 1); n >= workers { // otherwise it begins within seconds
			d["Ahead"], d["WaitMinutes"] = n, int((time.Duration((n+workers-1)/workers)*each+time.Minute-1)/time.Minute)
		}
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
	if sc.PlanVersion == p.Version {
		d["VersionURL"], d["VersionApproved"] = fmt.Sprintf("/projects/%d/baseline", p.ID), p.ApprovedAt != nil
	} else if v, err := s.Store.VersionNumber(ctx, p.ID, sc.PlanVersion); err == nil {
		d["VersionURL"], d["VersionApproved"] = fmt.Sprintf("/projects/%d/versions/%d", p.ID, v.ID), v.ApprovedAt != nil
	}
	d["Runs"], d["Log"] = runs, changeLog(scans, p.Name, p.ID, 6)
	if can(ctx, analyst) {
		d["DeployURL"] = s.PublicURL + "/hooks/deploy/" + p.DeployToken
	}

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

	var rep *report.Report
	if sc.ReportDir != "" {
		if rep, err = report.Load(filepath.Join(sc.ReportDir, "report.json")); err == nil {
			if rep.Server != nil {
				d["ServerEvents"] = serverPanel(rep)
			}
			d["Required"] = requiredRows(rep)
			if !boughtIn(rep) {
				d["NotChecked"] = "Purchases: this scan recorded none."
			}
		}
	}

	d["Undone"] = undone(det.Findings)
	journeys := journeyNames(p.Journeys)
	d["Matrix"] = buildMatrix(journeys, planVendors(p.Plan), det.Findings)
	checks := buildGate(det.Findings)
	d["GateChecks"], d["Score"] = checks, scoreOf(checks)

	tabKey := r.URL.Query().Get("tab")
	var shown []diff.Finding
	if det.Diff != nil {
		d["Diff"], d["ComparedTo"] = det.Diff, *det.ComparedTo
		d["Register"] = buildRegister(det.Diff)
		tabs := []tab{{"new", "New", len(det.Diff.New)}, {"open", "Still open", len(det.Diff.Persisting)}, {"fixed", "Fixed", len(det.Diff.Resolved)}}
		if n := len(det.Diff.Unverified); n > 0 {
			tabs = append(tabs, tab{"unsure", "Cannot be compared", n})
		}
		d["Tabs"] = append(tabs, tab{"all", "All", len(det.Findings)})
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
		case "unsure":
			shown = det.Diff.Unverified
		default:
			tabKey, shown = "all", det.Findings
		}
	} else {
		tabKey, shown = "all", det.Findings
		d["Tabs"] = []tab{{"all", "All", len(det.Findings)}}
	}
	groups := groupFindings(shown)
	if rep != nil && tabKey != "fixed" && tabKey != "unsure" {
		for i := range groups {
			groups[i].Ticket = scanTicket(groups[i], p, sc, rep)
		}
	}
	d["Tab"], d["Groups"] = tabKey, groups
	all := groupFindings(det.Findings)
	var first []findingGroup
	for _, g := range all {
		if g.Severity == "error" && len(first) < 3 {
			first = append(first, g)
		}
	}
	d["FixFirst"], d["Kinds"] = first, len(all)
	d["Next"] = scanNext(sc, first, det.Findings)
	d["JourneyErrors"] = journeyErrors(journeys, det.Findings)
	empty := map[string][2]string{
		"new":    {"Nothing new", "No problem appeared since the previous scan."},
		"open":   {"Nothing carried over", "No problem from the previous scan is still open."},
		"fixed":  {"Nothing fixed", "No problem from the previous scan disappeared."},
		"unsure": {"Nothing left open", "Everything from the previous scan was looked at again."},
		"all":    {"Clean scan", "Every journey sent what the tracking plan expects."},
	}[tabKey]
	d["EmptyTitle"], d["EmptyText"] = empty[0], empty[1]
	s.render(w, "scan", d)
}

// boughtIn says whether a tool was told of a purchase during the scan.
func boughtIn(rep *report.Report) bool {
	for _, run := range rep.Runs {
		for _, h := range run.Hits {
			if h.Destination != "datalayer" && slices.Contains([]string{"purchase", "Purchase", "CompletePayment", "PlaceAnOrder"}, h.Event) {
				return true
			}
		}
	}
	return false
}

// scanNext is the one thing to do after a scan.
func scanNext(sc *store.Scan, first []findingGroup, fs []diff.Finding) string {
	steps := slices.ContainsFunc(fs, func(f diff.Finding) bool { return f.Rule == diff.StepFailed })
	switch {
	case len(first) > 0 && first[0].Rule != diff.StepFailed:
		return fmt.Sprintf("Repair \"%s\" first, then run the scan again. What is repaired is listed under Fixed.", first[0].Label)
	case steps:
		return "See below which step could not run. Repair the visit in the project settings, or the page, then run the scan again."
	case sc.Status == store.StatusIncomplete:
		return "Read below what was left out and why. Do not take this scan for a pass."
	case sc.Warnings > 0:
		return "Nothing blocks the release. Read the warnings when you have time."
	}
	return "Nothing to repair."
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
	case x.Status == store.StatusIncomplete:
		it.Tag, it.TagClass = "incomplete", "tag-amber"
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

// requiredRow is one required event with its result on each device.
type requiredRow struct {
	Event   string
	Results []requiredResult
}
type requiredResult struct{ Device, Class, Text, Reason string }

func requiredRows(rep *report.Report) []requiredRow {
	var out []requiredRow
	for _, c := range rep.Coverage {
		row := requiredRow{Event: c.PlanEvent}
		for _, d := range c.Devices {
			r := requiredResult{Device: d.Device, Class: "tag-amber", Text: "not checked", Reason: d.Reason}
			switch d.Status {
			case "sent":
				r.Class, r.Text = "tag-green", "sent"
			case "missing":
				r.Class, r.Text = "tag-red", "not sent"
			}
			row.Results = append(row.Results, r)
		}
		if len(row.Results) > 0 {
			out = append(out, row)
		}
	}
	return out
}

// serverEventsView is the "Server-side events" panel of a scan.
type serverEventsView struct {
	Total   int
	PerAPI  string   // "Meta CAPI 4 · GA4 MP 2"
	Unknown []string // "POST /collect"
}

func serverPanel(rep *report.Report) serverEventsView {
	v := serverEventsView{Total: rep.Server.Events}
	per := map[string]int{}
	for _, r := range rep.Runs {
		for _, h := range r.ServerHits {
			per[h.Destination]++
		}
	}
	var parts []string
	for _, k := range []string{"meta", "ga4", "tiktok"} {
		if n := per[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", map[string]string{"meta": "Meta CAPI", "ga4": "GA4 MP", "tiktok": "TikTok Events API"}[k], n))
		}
	}
	v.PerAPI = strings.Join(parts, " · ")
	for _, u := range rep.Server.UnknownRequests {
		v.Unknown = append(v.Unknown, u.Method+" "+u.URL)
	}
	return v
}

// journeyCount is one row of the "Journeys" card: errors and warnings per journey.
type journeyCount struct {
	Name             string
	Errors, Warnings int
}

func journeyErrors(names []string, fs []diff.Finding) []journeyCount {
	idx := map[string]int{}
	var out []journeyCount
	at := func(n string) *journeyCount {
		i, ok := idx[n]
		if !ok {
			i = len(out)
			idx[n] = i
			out = append(out, journeyCount{Name: n})
		}
		return &out[i]
	}
	for _, n := range names {
		at(n)
	}
	for _, f := range fs {
		if f.Journey == "" {
			continue
		}
		if f.Severity == "error" {
			at(f.Journey).Errors++
		} else {
			at(f.Journey).Warnings++
		}
	}
	return out
}
