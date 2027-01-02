package api

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// The sheet: one square for each step of a visit on each device, printed with one ink for each tool. When every tool was
// told once, the inks fall together and print black. It is drawn from a report and from nothing else, and a place where
// nobody looked is dashed: it never looks like a pass. src/sheet.ts draws the same for the reports that are files.

// inkMark is one tool in one square: State is empty when it was told, "miss" when it was not, "dbl" when twice.
type inkMark struct {
	Key, State string
	At         int // which lane is its own when the inks are taken apart
}

type patch struct {
	Class string // ok none some part early twice clear off na
	Inks  []inkMark
	Word  string // what the square says
	Bad   bool   // proven: it gets the red ring
	Find  string // the finding that proves it
	Fixed bool   // it was wrong in the audit before this one
}

// Plain says that the picture speaks for itself, so the word is only read out.
func (p patch) Plain() bool { return p.Class == "ok" || p.Class == "clear" && !p.Bad }

type sheetCol struct{ Name, Note, Class string } // Class: cut (the visit begins) or out (never reached)

type sheetRow struct {
	Name  string
	Cells []patch
}

type sheetTool struct{ Key, Name string }

type sheet struct {
	Cols   []sheetCol
	Rows   []sheetRow
	Tools  []sheetTool
	Down   bool // too many steps for one row: they stand below each other on every screen
	Fresh  bool // the result has just arrived, so it is printed once before the reader's eyes
	Linked bool // the findings are on the same page, and a square leads to its own
}

// maxAcross is how many steps fit beside each other on a computer.
const maxAcross = 8

// inkOf: the three tools of the audit have an ink of their own, all others share two greys.
func inkOf(vendor string, i int) string {
	if k := map[string]string{"ga4": "y", "meta": "c", "tiktok": "m"}[vendor]; k != "" {
		return k
	}
	return []string{"x", "z"}[i%2]
}

func inkName(vendor string) string {
	if n := map[string]string{"meta": "Meta", "": "The tool", "other": "others"}[vendor]; n != "" {
		return n
	}
	return vendorLabel(vendor)
}

func deviceRow(d string) string {
	if strings.HasPrefix(d, "iphone") {
		return "iPhone" + strings.ReplaceAll(strings.TrimPrefix(d, "iphone"), "-", " ")
	}
	switch d {
	case "computer", "phone", "tablet":
		return "On a " + d
	case "":
		return "One visit"
	}
	words := strings.Split(d, "-")
	for i, w := range words {
		if i == 0 || slices.Contains([]string{"chrome", "firefox", "safari", "edge"}, w) {
			words[i] = capital(w)
		}
	}
	return strings.Join(words, " ")
}

func listOf(names []string) string {
	switch n := len(names); {
	case n == 0:
		return ""
	case n == 1:
		return names[0]
	case n > 3:
		return strings.Join(names[:2], ", ") + " and " + strconv.Itoa(n-2) + " more"
	default:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
}

// told puts the tools of one step together. state: told, miss, dbl, none (nobody looked) or na (not asked for).
func told(vendors []string, state func(vendor string) string) patch {
	var p patch
	var miss, dbl, open []string
	got := 0
	for i, v := range vendors {
		ink := inkMark{Key: inkOf(v, i), At: i}
		switch state(v) {
		case "na":
			continue
		case "none":
			open = append(open, inkName(v))
			continue
		case "miss":
			ink.State, miss = "miss", append(miss, inkName(v))
		case "dbl":
			ink.State, dbl, got = "dbl", append(dbl, inkName(v)), got+1
		default:
			got++
		}
		p.Inks = append(p.Inks, ink)
	}
	switch {
	case got+len(miss)+len(open) == 0:
		p.Class, p.Word = "na", "not asked for"
	case got+len(miss) == 0:
		p.Class, p.Word = "off", "not checked"
	case len(miss) > 0:
		p.Class, p.Word = "some", listOf(miss)+" "+plural(len(miss), "was", "were")+" not told"
		if got == 0 {
			p.Class = "none"
			if len(miss) > 1 && len(open) == 0 {
				p.Word = "Nobody was told"
			}
		}
	case len(dbl) > 0:
		p.Class, p.Word = "twice", listOf(dbl)+" twice"
	case len(open) > 0:
		p.Class, p.Word = "part", listOf(open)+" not checked"
	default:
		p.Class, p.Word = "ok", "every tool was told"
		if got == 1 {
			p.Word = "the tool was told"
		}
	}
	return p
}

func fresh(at *time.Time) bool { return at != nil && time.Since(*at) < 90*time.Second }

// ---------- audits ----------

var auditStages = [][2]string{{"page", "Any page"}, {"product", "Product page"}, {"add_to_cart", "Add to cart"}, {"checkout", "Checkout"}}

type auditVisit struct {
	Device string `json:"device"`
	Steps  []struct {
		Role string `json:"role"`
		OK   bool   `json:"ok"`
	} `json:"steps"`
}

// step finds the first step of a kind that worked, or -1.
func (v auditVisit) step(role string) int {
	for i, s := range v.Steps {
		if s.Role == role && s.OK {
			return i
		}
	}
	return -1
}

func auditVisits(rep *scanner.AuditReport) []auditVisit {
	var out []auditVisit
	for _, raw := range rep.Visits {
		var v auditVisit
		if json.Unmarshal(raw, &v) == nil {
			out = append(out, v)
		}
	}
	return out
}

// seenOn says whether a finding was seen on a device. Older reports do not say where: then it counts for every device.
func seenOn(f scanner.AuditFinding, device string) bool {
	return len(f.Seen) == 0 || slices.ContainsFunc(f.Seen, func(s scanner.Sighting) bool { return s.Device == device })
}

func findingOf(rep *scanner.AuditReport, device string, ids ...string) *scanner.AuditFinding {
	for _, id := range ids {
		for i, f := range rep.Findings {
			if (f.ID == id || strings.HasSuffix(id, "*") && strings.HasPrefix(f.ID, strings.TrimSuffix(id, "*"))) && seenOn(f, device) {
				return &rep.Findings[i]
			}
		}
	}
	return nil
}

var evidenceTool = regexp.MustCompile(`^(.{2,40}?) (?:sent|received) .*?(?:\(([^()]*)\))?$`)

// trackedOn reads out of the evidence which tools received something on a device.
func trackedOn(f *scanner.AuditFinding, device string) (names []string) {
	for _, line := range f.Evidence {
		m := evidenceTool.FindStringSubmatch(line)
		if m == nil || m[2] != "" && !slices.Contains(strings.Split(m[2], ", "), device) {
			continue
		}
		n := strings.TrimSuffix(strings.TrimSuffix(m[1], " Pixel"), " pixel")
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}

// mustBeEmpty is the square of a moment at which nothing may be sent.
func mustBeEmpty(f *scanner.AuditFinding, checked bool, device, late string, vendors []string) patch {
	if f == nil {
		if checked {
			return patch{Class: "clear", Word: "nothing was sent, as it should be"}
		}
		return patch{Class: "off", Word: "not checked"}
	}
	names := trackedOn(f, device)
	p := patch{Class: "early", Word: listOf(names) + ", " + late, Bad: f.Severity == "error" && !f.NeedsLook(), Find: f.ID}
	if len(names) == 0 {
		p.Class, p.Word = "clear", "cookies stored, "+late
	}
	for i, v := range vendors {
		if slices.Contains(names, inkName(v)) {
			p.Inks = append(p.Inks, inkMark{Key: inkOf(v, i), At: i})
		}
	}
	return p
}

// auditSheet draws the visits of an audit. The steps of a shop are there only for shops, and the purchase is never reached.
func auditSheet(rep *scanner.AuditReport) *sheet {
	if rep == nil || !slices.ContainsFunc(rep.Matrix, func(c scanner.AuditCell) bool { return c.Count != nil }) {
		return nil
	}
	m := &sheet{}
	var vendors, devices []string
	counts := map[[3]string]*int{}
	for _, c := range rep.Matrix {
		if !slices.Contains(vendors, c.Vendor) {
			vendors = append(vendors, c.Vendor)
		}
		if !slices.Contains(devices, c.Device) {
			devices = append(devices, c.Device)
		}
		counts[[3]string{c.Vendor, c.Stage, c.Device}] = c.Count
	}
	slices.SortStableFunc(vendors, func(a, b string) int { return vendorRank(a) - vendorRank(b) })
	m.setTools(vendors)
	visits := auditVisits(rep)
	banner := rep.Banner.Found && slices.ContainsFunc(visits, func(v auditVisit) bool { return len(v.Steps) > 0 && v.Steps[0].Role != "" })
	if banner {
		m.Cols = append(m.Cols, sheetCol{"Before the cookie answer", "must stay empty", ""}, sheetCol{"After a refusal", "must stay empty", ""})
	}
	stages := auditStages
	if !rep.IsShop {
		stages = stages[:1]
	}
	for i, st := range stages {
		c := sheetCol{Name: st[1]}
		if banner && i == 0 {
			c.Class = "cut"
		}
		m.Cols = append(m.Cols, c)
	}
	if rep.IsShop {
		m.Cols = append(m.Cols, sheetCol{"Purchase", "", "out"})
	}
	for _, d := range devices {
		row := sheetRow{Name: deviceRow(d)}
		if banner {
			asked, refused := false, false
			for _, v := range visits {
				if v.Device != d {
					continue
				}
				asked = asked || v.step("home") >= 0 && (v.step("accept") >= 0 || v.step("reject") >= 0)
				if at := v.step("reject"); at >= 0 {
					refused = refused || slices.ContainsFunc(v.Steps[at+1:], func(s struct {
						Role string `json:"role"`
						OK   bool   `json:"ok"`
					}) bool {
						return s.OK
					})
				}
			}
			row.Cells = append(row.Cells, mustBeEmpty(findingOf(rep, d, "consent-before"), asked, d, "too early", vendors))
			row.Cells = append(row.Cells, mustBeEmpty(findingOf(rep, d, "consent-after-reject", "cookies-after-reject"), refused, d, "told anyway", vendors))
		}
		for _, st := range stages {
			row.Cells = append(row.Cells, auditPatch(rep, vendors, counts, st[0], d))
		}
		if rep.IsShop {
			row.Cells = append(row.Cells, patch{Class: "off", Word: "not checked"})
		}
		m.Rows = append(m.Rows, row)
	}
	return m
}

func auditPatch(rep *scanner.AuditReport, vendors []string, counts map[[3]string]*int, stage, device string) patch {
	doubled := func(v string) *scanner.AuditFinding {
		if f := findingOf(rep, device, "duplicate-"+v+"-"+stage, "duplicate-"+v+"-"+stage+"-*"); f != nil {
			return f
		}
		// The other pages are opened on a computer, and the finding names the tool in its first words.
		if f := findingOf(rep, device, "crawl-duplicate_page_view"); f != nil && stage == "page" && strings.HasPrefix(f.What, inkName(v)) {
			return f
		}
		return nil
	}
	p := told(vendors, func(v string) string {
		n := counts[[3]string{v, stage, device}]
		switch {
		case n == nil:
			return "none"
		case *n == 0:
			return "miss"
		case doubled(v) != nil:
			return "dbl"
		}
		return "told"
	})
	var proof *scanner.AuditFinding
	for _, v := range vendors {
		n := counts[[3]string{v, stage, device}]
		if n == nil || proof != nil {
			continue
		}
		if *n > 0 {
			proof = doubled(v)
		} else if proof = findingOf(rep, device, "shop-missing-"+v+"-"+stage); proof == nil {
			proof = findingOf(rep, device, "shop-none-"+v)
		}
	}
	if proof != nil {
		p.Find, p.Bad = proof.ID, proof.Severity == "error" && !proof.NeedsLook()
		if p.Class == "twice" && proof.ID == "crawl-duplicate_page_view" {
			p.Word += ", on other pages"
		}
	}
	return p
}

// setTools fixes the tools and with them their inks. Two others share a grey, so each keeps its place.
func (m *sheet) setTools(vendors []string) {
	for i, v := range vendors {
		m.Tools = append(m.Tools, sheetTool{inkOf(v, i), map[bool]string{true: "Required events", false: vendorLabel(v)}[v == ""]})
	}
}

// ---------- scans of a project ----------

// steps gives the names tools have for the same step of a visit one name, in the order of the visit.
var steps = []struct {
	Name   string
	Events []string
}{
	{"Any page", []string{"page_view", "PageView", "pageview", "Pageview"}},
	{"Product page", []string{"view_item", "ViewContent"}},
	{"Add to cart", []string{"add_to_cart", "AddToCart"}},
	{"Checkout", []string{"begin_checkout", "InitiateCheckout"}},
	{"Purchase", []string{"purchase", "Purchase", "CompletePayment"}},
}

// stepOf splits a required event into its tool, where the plan names one, and the step of the visit it belongs to.
func stepOf(id string) (vendor, step string, rank int) {
	event := id
	if v, e, ok := strings.Cut(id, "."); ok && vendorLabels[v] != "" {
		vendor, event = v, e
	}
	for i, st := range steps {
		if slices.Contains(st.Events, event) {
			return vendor, st.Name, i
		}
	}
	return vendor, strings.ReplaceAll(event, "_", " "), len(steps)
}

// scanSheet draws the required events of a scan.
func scanSheet(rep *report.Report) *sheet {
	if rep == nil {
		return nil
	}
	type key struct{ vendor, device, step string }
	cells := map[key]string{}
	ranks := map[string]int{}
	var vendors, devices, stops []string
	for _, c := range rep.Coverage {
		vendor, step, rank := stepOf(c.PlanEvent)
		for _, d := range c.Devices {
			// Two requirements of one tool for the same step keep their own names, so that neither hides the other.
			if _, taken := cells[key{vendor, d.Device, step}]; taken {
				step, rank = c.PlanEvent, len(steps)
			}
		}
		for _, d := range c.Devices {
			state := map[string]string{"sent": "told", "missing": "miss"}[d.Status]
			if state == "" {
				state = "none"
			}
			if state == "told" && slices.ContainsFunc(rep.Issues, func(i report.Issue) bool {
				return (i.Rule == "duplicate_event" || i.Rule == "duplicate_transaction") && i.Severity == "error" && i.PlanEvent == c.PlanEvent && i.Device == d.Device
			}) {
				state = "dbl"
			}
			cells[key{vendor, d.Device, step}] = state
			if _, ok := ranks[step]; !ok {
				ranks[step] = rank
				stops = append(stops, step)
			}
			if !slices.Contains(vendors, vendor) {
				vendors = append(vendors, vendor)
			}
			if !slices.Contains(devices, d.Device) {
				devices = append(devices, d.Device)
			}
		}
	}
	if len(stops) == 0 {
		return nil
	}
	slices.SortStableFunc(stops, func(a, b string) int { return ranks[a] - ranks[b] })
	slices.SortStableFunc(vendors, func(a, b string) int { return vendorRank(a) - vendorRank(b) })
	m := &sheet{Down: len(stops) > maxAcross}
	m.setTools(vendors)
	// What was sent without permission has its column only where a case was found: a scan does not list the visits in which
	// it looked and found none.
	var quiet []sheetCol
	early := func(state, device string) (names []string) {
		for _, i := range rep.Issues {
			if i.Rule == "consent_violation" && i.Severity == "error" && i.Where != nil && i.Where.Consent == state && (device == "" || i.Device == device) {
				for _, v := range vendorsOf(diff.Finding{Fingerprint: i.Fingerprint, Message: i.Message}) {
					n := inkName(v)
					if v == "other" && strings.Contains(i.Message, "cookies") {
						n = "cookies"
					}
					if !slices.Contains(names, n) {
						names = append(names, n)
					}
				}
			}
		}
		return names
	}
	states := map[string]string{"Before the cookie answer": "Not answered yet", "After a refusal": "Refused"}
	for _, n := range []string{"Before the cookie answer", "After a refusal"} {
		if len(early(states[n], "")) > 0 {
			quiet = append(quiet, sheetCol{n, "must stay empty", ""})
		}
	}
	m.Cols = append(m.Cols, quiet...)
	for i, st := range stops {
		c := sheetCol{Name: st}
		if i == 0 && len(quiet) > 0 {
			c.Class = "cut"
		}
		m.Cols = append(m.Cols, c)
	}
	for _, d := range devices {
		row := sheetRow{Name: deviceRow(d)}
		for _, q := range quiet {
			names := early(states[q.Name], d)
			if len(names) == 0 {
				row.Cells = append(row.Cells, patch{Class: "na", Word: "no case found"})
				continue
			}
			p := patch{Class: "early", Word: listOf(names) + map[bool]string{true: ", told anyway", false: ", too early"}[q.Name == "After a refusal"], Bad: true}
			for i, v := range vendors {
				if slices.Contains(names, inkName(v)) {
					p.Inks = append(p.Inks, inkMark{Key: inkOf(v, i), At: i})
				}
			}
			row.Cells = append(row.Cells, p)
		}
		for _, st := range stops {
			p := told(vendors, func(v string) string {
				if state, ok := cells[key{v, d, st}]; ok {
					return state
				}
				return "na"
			})
			p.Bad = p.Class == "none" || p.Class == "some" || p.Class == "twice" // a scan reports what it proved
			row.Cells = append(row.Cells, p)
		}
		m.Rows = append(m.Rows, row)
	}
	return m
}

// Reports of finished scans do not change, so their sheets are kept.
var sheetCache = struct {
	sync.Mutex
	m map[string]*sheet
}{m: map[string]*sheet{}}

// sheetOfScan is the sheet of a finished scan, or nil. The caller gets a copy it may mark.
func sheetOfScan(sc *store.Scan) *sheet {
	if sc == nil || !sc.Done() || sc.ReportDir == "" {
		return nil
	}
	c := &sheetCache
	c.Lock()
	m, ok := c.m[sc.ReportDir]
	c.Unlock()
	if !ok {
		rep, err := report.Load(filepath.Join(sc.ReportDir, "report.json"))
		if err != nil {
			return nil // it may only be missing for now
		}
		m = scanSheet(rep)
		c.Lock()
		if len(c.m) > 2000 {
			clear(c.m)
		}
		c.m[sc.ReportDir] = m
		c.Unlock()
	}
	if m == nil {
		return nil
	}
	copied := *m
	return &copied
}

// Worst is the square that stands for all: the first proven problem, else the first place nobody looked at.
func (m *sheet) Worst() patch {
	if m == nil {
		return patch{Class: "off", Word: "not checked"}
	}
	var open, good *patch
	for _, r := range m.Rows {
		for i := range r.Cells {
			switch p := &r.Cells[i]; {
			case p.Bad:
				return *p
			case open == nil && (p.Class == "off" || p.Class == "part"):
				open = p
			case good == nil && p.Class == "ok":
				good = p
			}
		}
	}
	if open != nil {
		return *open
	}
	if good != nil {
		return *good
	}
	return patch{Class: "off", Word: "not checked"}
}

// Bad says whether something on the sheet is proven wrong.
func (m *sheet) Bad() bool { return m != nil && m.Worst().Bad }

// cell finds a square by the name of its step.
func (m *sheet) cell(row int, step string) *patch {
	if m == nil || row >= len(m.Rows) {
		return nil
	}
	for i, c := range m.Cols {
		if c.Name == step {
			return &m.Rows[row].Cells[i]
		}
	}
	return nil
}

// fixPair shows a finding as the square it is now and the one it has to become.
type fixPair struct {
	Where     string
	Now, Then patch
}

// Pair finds the square a finding is about.
func (m *sheet) Pair(id string) *fixPair {
	if m == nil {
		return nil
	}
	for _, r := range m.Rows {
		for i, p := range r.Cells {
			if p.Find != id {
				continue
			}
			f := &fixPair{Where: strings.Replace(r.Name, "On a ", "on a ", 1) + ", " + strings.ToLower(m.Cols[i].Name), Now: p, Then: patch{Class: "ok", Word: "every tool was told"}}
			if m.Cols[i].Note != "" {
				f.Then = patch{Class: "clear", Word: "nothing sent"}
				return f
			}
			for _, k := range p.Inks {
				f.Then.Inks = append(f.Then.Inks, inkMark{Key: k.Key, At: k.At})
			}
			return f
		}
	}
	return nil
}

// ---------- for the templates ----------

type cellView struct {
	patch
	Linked bool
	I, J   int // its turn when the sheet is printed; its step, for the roller that passes over the steps
}

func cellOf(m *sheet, p patch, row, col int) cellView {
	return cellView{p, m.Linked && p.Find != "", row + col, col}
}

func partPatch(state string) patch {
	return examplePatch(map[string]string{"ok": "ok", "now": "now", "stop": "none"}[state])
}

// examplePatch is a square for a legend, a list or a message, which stands for no measurement.
func examplePatch(class string) patch {
	p := patch{Class: cmp.Or(class, "off")}
	switch class {
	case "ok", "early", "now":
		p.Inks = []inkMark{{Key: "y"}, {Key: "c", At: 1}, {Key: "m", At: 2}}
	case "want":
		p.Inks = []inkMark{{Key: "y"}}
	}
	return p
}

// waiting is the sheet before the first check: the moments that will be looked at, and nothing printed yet.
func waiting() (out []struct {
	Name  string
	Patch patch
}) {
	for _, x := range [][2]string{{"Cookie answer", "clear"}, {"Refusal", "clear"}, {"Any page", "off"}, {"Product page", "off"}, {"Add to cart", "off"}, {"Checkout", "off"}} {
		out = append(out, struct {
			Name  string
			Patch patch
		}{x[0], patch{Class: x[1]}})
	}
	return out
}

type issueView struct {
	scanner.AuditFinding
	Pair             *fixPair
	Open, New        bool
	Clue             string // where to look first
	Before, Leak, To string // an address with personal data in it, and which part that is
}

type issueGroup struct {
	Title string
	List  []issueView
}

type issueList struct {
	Groups []issueGroup
	Rows   int // of the list on the left, for the grid
}

// issueGroups puts the findings under what they ask for. The first one is open.
func issueGroups(fs []scanner.AuditFinding, m *sheet, clues map[string]string, fresh []scanner.ComparedFinding) issueList {
	groups := []issueGroup{{Title: "Fix"}, {Title: "Improve"}, {Title: "Look at it yourself"}}
	for _, f := range fs {
		i := 1
		if f.NeedsLook() {
			i = 2
		} else if f.Severity == "error" {
			i = 0
		}
		v := issueView{AuditFinding: f, Pair: m.Pair(f.ID), Clue: clues[f.ID]}
		v.New = slices.ContainsFunc(fresh, func(c scanner.ComparedFinding) bool { return c.ID == f.ID })
		if f.Area == "privacy" && len(f.Evidence) > 0 {
			v.Before, v.Leak, v.To = leak(f.Evidence[0])
		}
		groups[i].List = append(groups[i].List, v)
	}
	out := issueList{}
	for _, g := range groups {
		if len(g.List) == 0 {
			continue
		}
		if out.Rows == 0 {
			g.List[0].Open = true
		}
		out.Rows += 1 + len(g.List)
		out.Groups = append(out.Groups, g)
	}
	return out
}

var reLeak = regexp.MustCompile(`^(?:https?://[^/\s]+)?(/[^\s]*[?&])([^=&\s]+=[^&\s]*\*\*\*[^&\s]*)(\S*)$`)

// leak finds the masked part of a page address, which is what the reader has to look at.
func leak(address string) (before, part, after string) {
	if m := reLeak.FindStringSubmatch(address); m != nil {
		return m[1], m[2], m[3]
	}
	return "", "", ""
}

// mend marks the squares that were wrong in the audit before this one and are right now.
func (m *sheet) mend(before *sheet, gone []scanner.ComparedFinding) {
	if m == nil || before == nil {
		return
	}
	for _, old := range before.Rows {
		for i, p := range old.Cells {
			if !p.Bad || !slices.ContainsFunc(gone, func(f scanner.ComparedFinding) bool { return f.ID == p.Find }) {
				continue
			}
			for _, r := range m.Rows {
				for j := range r.Cells {
					if c := &r.Cells[j]; r.Name == old.Name && m.Cols[j].Name == before.Cols[i].Name && c.Plain() {
						c.Fixed = true
					}
				}
			}
		}
	}
}
