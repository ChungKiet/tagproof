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
		g.Vendors, g.Journeys, g.Devices = strings.Join(labels, ", "), len(journeys[k]), len(devices[k])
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

type mxCell struct{ Errors, Warnings int }

// Says is the cell in words.
func (c mxCell) Says() string {
	var out []string
	if c.Errors > 0 {
		out = append(out, fmt.Sprintf("%d %s", c.Errors, plural(c.Errors, "error", "errors")))
	}
	if c.Warnings > 0 {
		out = append(out, fmt.Sprintf("%d %s", c.Warnings, plural(c.Warnings, "warning", "warnings")))
	}
	return cmp.Or(strings.Join(out, ", "), "clean")
}

type mxRow struct {
	Journey string
	Cells   []mxCell
}

type problemMatrix struct {
	Cols []string
	Rows []mxRow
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
	for _, f := range fs {
		if f.Journey == "(all)" {
			continue
		}
		ri := addRow(f.Journey)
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
	}
	return m
}

// ---------- the tracking gate: findings rolled up into release checks ----------

type gateCheck struct {
	Label            string
	Errors, Warnings int
	Class, Find      string // Find: the rule of its first problem
}

const serverCheck = "Server events deduplicate"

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
	{serverCheck, []string{"server_event_missing", "server_dedup_missing_id", "server_dedup_id_mismatch",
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
	left := map[*gateCheck]bool{}
	for _, f := range fs {
		gc := &other
		for i, c := range gateChecks {
			if slices.Contains(c.Rules, f.Rule) {
				gc = &out[i]
				break
			}
		}
		switch {
		case notLooked(f.Rule):
			left[gc] = true
		case f.Severity == "error":
			gc.Errors++
		default:
			gc.Warnings++
		}
		if gc.Find == "" || f.Severity == "error" && !notLooked(f.Rule) {
			gc.Find = f.Rule
		}
	}
	for i := range out {
		c := &out[i]
		switch {
		case c.Errors > 0:
			c.Class = "bad"
		case left[c]:
			c.Class = "none"
		case c.Warnings > 0:
			c.Class = "warn"
		default:
			c.Class = "ok"
		}
	}
	if other.Errors+other.Warnings > 0 {
		other.Class = map[bool]string{true: "bad", false: "warn"}[other.Errors > 0]
		out = append(out, other)
	}
	return out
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
			x.Evidence, x.Class, x.order = fmt.Sprintf("worse, +%d", x.Cur-x.Base), "bad", 1
		case x.Cur < x.Base:
			x.Evidence, x.Class, x.order = fmt.Sprintf("better, −%d", x.Base-x.Cur), "ok", 3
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

	scans, _ := s.Store.ListScans(ctx, p.ID, 12)
	d["Others"] = otherScans(scans, id)
	if sc.PlanVersion == p.Version {
		d["VersionURL"], d["VersionApproved"] = fmt.Sprintf("/projects/%d/baseline", p.ID), p.ApprovedAt != nil
	} else if v, err := s.Store.VersionNumber(ctx, p.ID, sc.PlanVersion); err == nil {
		d["VersionURL"], d["VersionApproved"] = fmt.Sprintf("/projects/%d/versions/%d", p.ID, v.ID), v.ApprovedAt != nil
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
		d["HitsByVendor"] = strings.Join(parts, ", ")
	}

	var devices []string
	for _, x := range p.Devices {
		devices = append(devices, deviceRow(x))
	}
	d["Devices"] = listOf(devices)
	client := !can(ctx, analyst)
	journeys := journeyNames(p.Journeys)
	if !sc.Done() {
		d["Say"] = sayOfScan(sc, p, 0, nil, nil)
		if client {
			d["Say"] = clientSayOfScan(sc, p, nil, nil, nil, 0, nil)
		}
		if waits(sc) {
			d["Minutes"], d["PerMinute"] = minutes(p, sc), perMinute(p)
		}
		s.render(w, "scan", d)
		return
	}

	var rep *report.Report
	var m *sheet
	if sc.ReportDir != "" {
		if rep, err = report.Load(filepath.Join(sc.ReportDir, "report.json")); err != nil {
			rep = nil
		}
	}
	if rep != nil {
		if rep.Server != nil {
			d["ServerEvents"] = serverPanel(rep)
		}
		if m = scanSheet(rep); m != nil {
			m.Fresh = fresh(sc.FinishedAt)
			m.link(det.Findings)
		}
		if !boughtIn(rep) {
			d["NotChecked"] = "Purchases: this scan recorded none."
		}
	}
	wrong := slices.DeleteFunc(slices.Clone(det.Findings), func(f diff.Finding) bool { return notLooked(f.Rule) })
	d["LeftOut"], d["Cases"] = leftOuts(rep, det.Findings), len(wrong)
	d["Matrix"] = buildMatrix(journeys, planVendors(p.Plan), wrong)
	d["Marks"] = releaseMarks(det.Findings, sc.Hits, rep != nil && rep.Server != nil)

	recent := map[string]bool{}
	var mended []mendedRow
	if det.Diff != nil {
		d["Diff"], d["ComparedTo"] = det.Diff, *det.ComparedTo
		d["Register"] = buildRegister(det.Diff)
		for _, f := range det.Diff.New {
			recent[f.Fingerprint] = true
		}
		if old, err := s.Store.GetScan(ctx, *det.ComparedTo); err == nil {
			m.mendScan(sheetOfScan(old), det.Diff)
		}
		mended = mendedRows(det.Diff, m)
		d["Mended"], d["Unsure"] = mended, groupFindings(det.Diff.Unverified)
	}
	d["Sheet"] = m
	if len(devices) == 0 && m != nil {
		for _, r := range m.Rows {
			devices = append(devices, r.Name)
		}
		d["Devices"] = listOf(devices)
	}
	groups := groupFindings(wrong)
	var first []findingGroup
	for i := range groups {
		if rep != nil {
			groups[i].Ticket = scanTicket(groups[i], p, sc, rep)
		}
		if groups[i].Severity == "error" {
			first = append(first, groups[i])
		}
	}
	kinds := scanKinds(groups, m, max(len(journeys), 1), recent)
	d["Kinds"], d["Next"] = kinds, scanNext(sc, first, det.Findings)
	d["Say"] = sayOfScan(sc, p, len(first), m, det.Findings)
	if client {
		d["Say"] = clientSayOfScan(sc, p, kinds, det.Diff, mended, len(journeys), m)
	}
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
		return fmt.Sprintf("Repair “%s” first, then run the scan again. What is repaired is listed here as fixed.", first[0].Label)
	case steps:
		return "See below which step could not run. Repair the visit in the project settings, or the page, then run the scan again."
	case sc.Status == store.StatusIncomplete:
		return "Read below what was left out and why. Do not take this scan for a pass."
	case sc.Warnings > 0:
		return "Nothing blocks the release. Read the warnings when you have time."
	}
	return "Nothing to repair."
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
	v.PerAPI = strings.Join(parts, ", ")
	for _, u := range rep.Server.UnknownRequests {
		v.Unknown = append(v.Unknown, u.Method+" "+u.URL)
	}
	return v
}
