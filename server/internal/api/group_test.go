package api

import "testing"

func TestProblemsOfOneKindAreOneGroup(t *testing.T) {
	row := func(label, tool string) problemRow {
		x := problemRow{Label: label}
		x.Finding.Fingerprint = "rule|visit|device|" + tool + ".event|1"
		return x
	}
	got := groupProblems([]problemRow{row("Ignores cookie consent", "ga4"), row("Event not sent", "meta"), row("Ignores cookie consent", "meta"), row("Ignores cookie consent", "ga4")})
	if len(got) != 2 || got[0].Label != "Ignores cookie consent" || len(got[0].Rows) != 3 || len(got[1].Rows) != 1 {
		t.Fatalf("%+v", got)
	}
	if tools := got[0].Tools(); len(tools) != 2 {
		t.Errorf("each tool once: %v", tools)
	}
	if groupProblems(nil) != nil {
		t.Error("no problem is no group")
	}
}

func TestAVisitThatWasNotCheckedIsNotAPass(t *testing.T) {
	js := []journeyStat{{Name: "Clean"}, {Name: "Broken", Errors: 1, Warnings: 2}, {Name: "Odd", Warnings: 1}}
	want := func(scanned bool, classes ...string) {
		t.Helper()
		for i, c := range journeyCells(js, scanned) {
			if c.Class != classes[i] {
				t.Errorf("scanned %v, %s: %s, want %s", scanned, js[i].Name, c.Class, classes[i])
			}
		}
	}
	want(true, "passing", "blocked", "error")
	want(false, "none", "blocked", "error")
	if a := (attention{Level: needKnown}); a.urgent() || !(attention{Level: needBroken}).urgent() {
		t.Error("a known problem can wait, a check that does not run cannot")
	}
}

func TestAnOldPassIsNotAllWell(t *testing.T) {
	row := func(class, need string) (x projectRow) { x.Gate.Class, x.Need.Level = class, need; return x }
	for _, c := range []struct {
		name string
		rows []projectRow
		want bool
	}{
		{"passed today", []projectRow{row("passing", needNothing)}, false},
		{"passed weeks ago", []projectRow{row("passing", needNothing), row("passing", needUnchecked)}, true},
		{"known problem, checked", []projectRow{row("blocked", needKnown)}, false},
		{"known problem beside a shop without a result", []projectRow{row("blocked", needKnown), row("none", needUnchecked)}, true},
		{"incomplete", []projectRow{row("error", needUnchecked)}, true},
	} {
		if got := gaps(c.rows); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
