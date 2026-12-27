package api

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// The line diagram: every tool is a line, every step of a visitor a stop. A dot is an event that was sent, a cross one
// that was not, an open ring a stop where nobody looked. It is drawn from the report and from nothing else: a report
// without this data has no diagram.

type stopMark struct{ Class, Word string }

var (
	markSent = stopMark{"sent", "sent"}
	markGap  = stopMark{"gap", "not sent"}
	markOff  = stopMark{"off", "not checked"}
	markNone = stopMark{"none", "not required"} // the line runs through without a stop
)

type line struct {
	Name, Sub string // the tool, and on which devices
	Marks     []stopMark
	devices   []string
}

// Reached is the last stop where somebody looked, counted from 0, or -1.
func (l line) Reached() int {
	for i := len(l.Marks) - 1; i >= 0; i-- {
		if l.Marks[i].Class != markOff.Class {
			return i
		}
	}
	return -1
}

type lineMap struct {
	Stops []string
	Lines []line
	Down  bool // too many stops for one row: the lines run down the page on every screen
	Fresh bool // the result has just arrived, so the lines are drawn once
}

// maxAcross is how many stops fit beside each other on a computer.
const maxAcross = 8

// add puts a line on the map. A device with the same result as another shares its line, so that a second line for a tool
// always means a difference.
func (m *lineMap) add(name, device string, marks []stopMark) {
	for i := range m.Lines {
		if l := &m.Lines[i]; l.Name == name && slices.Equal(l.Marks, marks) {
			l.devices = append(l.devices, device)
			n := len(l.devices) - 1
			l.Sub = strings.Join(l.devices[:n], ", ") + " and " + l.devices[n]
			return
		}
	}
	m.Lines = append(m.Lines, line{name, device, marks, []string{device}})
}

func (m *lineMap) has(c string) bool {
	return slices.ContainsFunc(m.Lines, func(l line) bool {
		return slices.ContainsFunc(l.Marks, func(k stopMark) bool { return k.Class == c })
	})
}

// Gap, Off and None say which words of the legend are needed.
func (m *lineMap) Gap() bool  { return m.has("gap") }
func (m *lineMap) Off() bool  { return m.has("off") }
func (m *lineMap) None() bool { return m.has("none") }

func fresh(at *time.Time) bool { return at != nil && time.Since(*at) < 90*time.Second }

var auditStages = [][2]string{{"page", "Any page"}, {"product", "Product page"}, {"add_to_cart", "Add to cart"}, {"checkout", "Checkout"}}

// auditLines draws the visits of an audit. Only shops have the stops, and the last one is never reached.
func auditLines(rep *scanner.AuditReport) *lineMap {
	if rep == nil || !rep.IsShop || !slices.ContainsFunc(rep.Matrix, func(c scanner.AuditCell) bool { return c.Stage != "page" && c.Count != nil }) {
		return nil
	}
	type key struct{ vendor, device string }
	var keys []key
	cells := map[key]map[string]stopMark{}
	for _, c := range rep.Matrix {
		k := key{c.Vendor, c.Device}
		if cells[k] == nil {
			cells[k] = map[string]stopMark{}
			keys = append(keys, k)
		}
		switch {
		case c.Count == nil:
			cells[k][c.Stage] = markOff
		case *c.Count > 0:
			cells[k][c.Stage] = markSent
		default:
			cells[k][c.Stage] = markGap
		}
	}
	slices.SortStableFunc(keys, func(a, b key) int { return vendorRank(a.vendor) - vendorRank(b.vendor) })
	m := &lineMap{}
	for _, st := range auditStages {
		m.Stops = append(m.Stops, st[1])
	}
	m.Stops = append(m.Stops, "Purchase")
	for _, k := range keys {
		marks := make([]stopMark, 0, len(m.Stops))
		for _, st := range auditStages {
			mark, ok := cells[k][st[0]]
			if !ok {
				mark = markOff
			}
			marks = append(marks, mark)
		}
		m.add(vendorLabel(k.vendor), k.device, append(marks, markOff))
	}
	return m
}

// steps gives the names tools have for the same step of a visit one name, in the order of the visit.
var steps = []struct {
	Name   string
	Events []string
}{
	{"Any page", []string{"page_view", "PageView", "pageview"}},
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

// scanLines draws the required events of a scan: a line for each tool on each device.
func scanLines(rep *report.Report) *lineMap {
	if rep == nil {
		return nil
	}
	type key struct{ vendor, device string }
	m := &lineMap{}
	var keys []key
	rows := map[key]map[string]stopMark{} // by the name of the stop
	ranks := map[string]int{}
	for _, c := range rep.Coverage {
		vendor, step, rank := stepOf(c.PlanEvent)
		for _, d := range c.Devices {
			// Two requirements of one tool for the same step keep their own names, so that neither hides the other.
			if _, taken := rows[key{vendor, d.Device}][step]; taken {
				step, rank = c.PlanEvent, len(steps)
			}
		}
		for _, d := range c.Devices {
			k := key{vendor, d.Device}
			if rows[k] == nil {
				rows[k] = map[string]stopMark{}
				keys = append(keys, k)
			}
			mark := markOff
			switch d.Status {
			case "sent":
				mark = markSent
			case "missing":
				mark = markGap
			}
			rows[k][step] = mark
			if _, ok := ranks[step]; !ok {
				ranks[step] = rank
				m.Stops = append(m.Stops, step)
			}
		}
	}
	if len(m.Stops) == 0 {
		return nil
	}
	slices.SortStableFunc(m.Stops, func(a, b string) int { return ranks[a] - ranks[b] })
	slices.SortStableFunc(keys, func(a, b key) int { return vendorRank(a.vendor) - vendorRank(b.vendor) })
	for _, k := range keys {
		marks := make([]stopMark, 0, len(m.Stops))
		for _, st := range m.Stops {
			mark, ok := rows[k][st]
			if !ok {
				mark = markNone
			}
			marks = append(marks, mark)
		}
		m.add(cmp.Or(vendorLabels[k.vendor], "Required events"), k.device, marks)
	}
	m.Down = len(m.Stops) > maxAcross
	return m
}

// lastLines is the diagram of the last scan of a project.
func lastLines(sc *store.Scan) *lineMap {
	if sc == nil || sc.ReportDir == "" {
		return nil
	}
	rep, err := report.Load(filepath.Join(sc.ReportDir, "report.json"))
	if err != nil {
		return nil
	}
	return scanLines(rep)
}
