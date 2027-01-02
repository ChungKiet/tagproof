package api

import (
	"strings"
	"testing"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
)

// drawn writes a sheet as text: a line for each device, with "!" for the red ring.
func drawn(m *sheet) string {
	if m == nil {
		return "nothing"
	}
	var cols []string
	for _, c := range m.Cols {
		cols = append(cols, c.Name)
	}
	out := strings.Join(cols, " | ")
	for _, r := range m.Rows {
		var cells []string
		for _, p := range r.Cells {
			s := p.Class
			for _, k := range p.Inks {
				s += " " + k.Key
				if k.State != "" {
					s += "-" + k.State
				}
			}
			if p.Bad {
				s += " !"
			}
			cells = append(cells, s)
		}
		out += "\n" + r.Name + ": " + strings.Join(cells, " | ")
	}
	return out
}

func wantSheet(t *testing.T, m *sheet, want string) {
	t.Helper()
	if got := drawn(m); got != strings.TrimSpace(want) {
		t.Errorf("got\n%s\n\nwant\n%s", got, strings.TrimSpace(want))
	}
}

// The report of the demo shop. test/unit/sheet.test.ts expects the same of the sheet in the reports that are files.
func TestDemoSheet(t *testing.T) {
	d, err := loadDemo()
	if err != nil {
		t.Fatal(err)
	}
	m := auditSheet(&d.audit)
	wantSheet(t, m, `
Before the cookie answer | After a refusal | Any page | Product page | Add to cart | Checkout | Purchase
On a computer: early y c ! | early y c ! | twice y-dbl c ! | ok y c | ok y c | ok y c | off
On a phone: early y c ! | off | ok y c | ok y c | none y-miss c-miss ! | ok y c | off`)
	// Every ring leads to a finding that is in the report.
	for _, r := range m.Rows {
		for _, p := range r.Cells {
			if p.Bad && findingOf(&d.audit, "", p.Find) == nil && m.Pair(p.Find) == nil {
				t.Errorf("%q leads nowhere: %+v", p.Find, p)
			}
		}
	}
	if x := m.Pair("consent-before"); x == nil || x.Now.Class != "early" || x.Then.Class != "clear" {
		t.Errorf("the repair of a tool that is told too early is silence: %+v", x)
	}
	if m.Pair("no such finding") != nil {
		t.Error("a finding without a square has none")
	}
}

func TestAuditSheet(t *testing.T) {
	n := func(i int) *int { return &i }
	cell := func(vendor, stage, device string, count *int) scanner.AuditCell {
		return scanner.AuditCell{Vendor: vendor, Stage: stage, Device: device, Count: count}
	}
	rep := &scanner.AuditReport{IsShop: true, Matrix: []scanner.AuditCell{
		cell("meta", "page", "computer", n(2)), cell("meta", "product", "computer", n(1)), cell("meta", "checkout", "computer", n(1)),
		cell("ga4", "page", "computer", n(2)), cell("ga4", "product", "computer", n(0)), cell("ga4", "checkout", "computer", nil),
	}}
	// A gap no finding proves has no ring. One tool that was not looked at is not a pass, and a stage without data neither.
	wantSheet(t, auditSheet(rep), `
Any page | Product page | Add to cart | Checkout | Purchase
On a computer: ok y c | some y-miss c | off | part c | off`)

	// The same gap with its finding, on this device only.
	rep.Findings = []scanner.AuditFinding{{ID: "shop-missing-ga4-product", Severity: "error", Seen: []scanner.Sighting{{Device: "computer"}}}}
	if p := auditSheet(rep).Rows[0].Cells[1]; !p.Bad || p.Find != "shop-missing-ga4-product" || p.Word != "GA4 was not told" {
		t.Errorf("%+v", p)
	}
	rep.Findings[0].Seen[0].Device = "phone"
	if p := auditSheet(rep).Rows[0].Cells[1]; p.Bad || p.Find != "" {
		t.Errorf("a finding of the phone on the computer: %+v", p)
	}

	// A site that sells nothing has no steps of a shop. Without anything measured there is no sheet.
	rep.IsShop = false
	wantSheet(t, auditSheet(rep), "Any page\nOn a computer: ok y c")
	if auditSheet(nil) != nil || auditSheet(&scanner.AuditReport{Matrix: []scanner.AuditCell{cell("ga4", "page", "computer", nil)}}) != nil {
		t.Error("a sheet without anything to draw")
	}
}

func TestScanSheet(t *testing.T) {
	rep := &report.Report{}
	add := func(event string, status ...string) {
		c := report.Coverage{PlanEvent: event}
		for i, s := range status {
			if s != "" {
				c.Devices = append(c.Devices, report.CoverageDevice{Device: []string{"computer", "phone"}[i], Status: s})
			}
		}
		rep.Coverage = append(rep.Coverage, c)
	}
	if scanSheet(rep) != nil || scanSheet(nil) != nil {
		t.Error("nothing is required, nothing to draw")
	}
	add("optional")
	add("meta.AddToCart", "sent", "missing")
	add("ga4.purchase", "sent", "sent")
	add("ga4.add_to_cart", "sent", "sent")
	add("ga4.begin_checkout", "sent")
	add("ga4.view_item", "not_checked", "sent")
	m := scanSheet(rep)
	wantSheet(t, m, `
Product page | Add to cart | Checkout | Purchase
On a computer: off | ok y c | ok y | ok y
On a phone: ok y | some y c-miss ! | na | ok y`)

	// Sent twice, and sent although the visitor said no: a column that is there only when there is a case.
	rep.Issues = []report.Issue{
		{Rule: "duplicate_transaction", Severity: "error", PlanEvent: "ga4.purchase", Device: "phone"},
		{Rule: "consent_violation", Severity: "error", Device: "phone", Fingerprint: "consent_violation:meta", Message: "Meta Pixel sent PageView", Where: &diff.Where{Consent: "Refused"}},
	}
	m = scanSheet(rep)
	if m.Cols[0].Name != "After a refusal" || m.Rows[0].Cells[0].Class != "na" || m.Rows[1].Cells[4].Class != "twice" || !m.Rows[1].Cells[4].Bad {
		t.Errorf("%s", drawn(m))
	}
	// In the table of all shops each has the same columns.
	if w := m.wall(); len(w) != len(wallSteps) || w[1].Cells[0].Class != "na" || w[5].Cells[1].Class != "twice" {
		t.Errorf("%+v", w)
	}
	if w := (*sheet)(nil).wall(); len(w) != len(wallSteps) || w[2].Cells[0].Class != "off" {
		t.Errorf("a shop that was never checked: %+v", w)
	}

	// A second requirement for the same step may not cover up the first, and too many steps stand below each other.
	add("ga4.page_view", "missing")
	add("ga4.PageView", "sent")
	if m = scanSheet(rep); len(m.Cols) != 7 || !m.Bad() || m.Down {
		t.Errorf("%s", drawn(m))
	}
	for i := range maxAcross {
		add("more"+strings.Repeat("e", i), "sent")
	}
	if !scanSheet(rep).Down {
		t.Error("too many steps for one row still stand in one")
	}
}

func TestIssueGroups(t *testing.T) {
	fs := []scanner.AuditFinding{{ID: "a", Severity: "error"}, {ID: "b", Severity: "warning"}, {ID: "c", Severity: "error"}}
	g := issueGroups(fs, nil, map[string]string{"c": "here"}, []scanner.ComparedFinding{{ID: "b"}})
	if len(g.Groups) != 2 || g.Rows != 5 || g.Groups[0].Title != "Fix" || len(g.Groups[0].List) != 2 || !g.Groups[0].List[0].Open || g.Groups[1].List[0].Open || g.Groups[0].List[1].Clue != "here" || !g.Groups[1].List[0].New || g.Groups[0].List[0].New {
		t.Errorf("%+v", g)
	}
	if g = issueGroups(nil, nil, nil, nil); len(g.Groups) != 0 {
		t.Errorf("%+v", g)
	}
}

// Every compared order is one square, and none is two.
func TestOrderSquares(t *testing.T) {
	d := recon.Destination{Name: "ga4", Orders: 10, Matched: 8, Missing: 2, Duplicated: 1, Mismatched: 2, Groups: []recon.Group{
		{Key: "repeat", Count: 1, Items: []recon.Item{{ID: "#7", Line: 7}}},
		{Key: "value", Count: 2, Items: []recon.Item{{ID: "#7", Line: 7}, {ID: "#8", Line: 8}}},
	}}
	got := map[string]int{}
	for _, k := range newOrderSquares(d).Kinds {
		got[k.Class] = len(k.Squares)
	}
	if got["miss"] != 2 || got["twice"] != 1 || got["other"] != 1 || got["same"] != 6 {
		t.Errorf("%v", got)
	}
	d = recon.Destination{Name: "meta", Orders: 1000, Matched: 999, Missing: 1}
	if o := newOrderSquares(d); o.Each != 3 || len(o.Kinds[0].Squares) != 1 || len(o.Kinds[1].Squares) != 333 {
		t.Errorf("%+v", o)
	}
	if newOrderSquares(recon.Destination{Name: "ga4"}) != nil || newOrderSquares(recon.Destination{Orders: 5, Locked: "no ids"}) != nil {
		t.Error("squares for orders that were not compared")
	}
}

// The masked part of an address is what the reader has to see, wherever it stands.
func TestLeak(t *testing.T) {
	for in, want := range map[string][3]string{
		"https://shop.example/newsletter?email=***&status=confirmed": {"/newsletter?", "email=***", "&status=confirmed"},
		"https://shop.example/a?x=1&mail=a***@b.example":             {"/a?x=1&", "mail=a***@b.example", ""},
		"https://shop.example/a?x=1":                                 {},
		"GA4 sent it***":                                             {},
	} {
		if a, b, c := leak(in); [3]string{a, b, c} != want {
			t.Errorf("%s: %q %q %q", in, a, b, c)
		}
	}
}

// A square is shown as repaired where it was wrong before, is right now and the finding is known to be gone.
func TestMend(t *testing.T) {
	mk := func(computer, phone patch) *sheet {
		return &sheet{Cols: []sheetCol{{Name: "Checkout"}}, Rows: []sheetRow{{"On a computer", []patch{computer}}, {"On a phone", []patch{phone}}}}
	}
	bad, good := patch{Class: "none", Bad: true, Find: "a"}, patch{Class: "ok"}
	gone := []scanner.ComparedFinding{{ID: "a"}}
	for _, c := range []struct {
		name        string
		before, now *sheet
		gone        []scanner.ComparedFinding
		want        [2]bool
	}{
		{"repaired on the phone", mk(good, bad), mk(good, good), gone, [2]bool{false, true}},
		{"not looked at again", mk(good, bad), mk(good, patch{Class: "off"}), gone, [2]bool{}},
		{"still there", mk(good, bad), mk(good, good), nil, [2]bool{}},
		{"no sheet before", nil, mk(good, good), gone, [2]bool{}},
	} {
		c.now.mend(c.before, c.gone)
		if got := [2]bool{c.now.Rows[0].Cells[0].Fixed, c.now.Rows[1].Cells[0].Fixed}; got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	(*sheet)(nil).mend(mk(good, bad), gone)
}
