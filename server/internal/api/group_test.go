package api

import (
	"fmt"
	"testing"
)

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

func TestWhatIsUrgent(t *testing.T) {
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

func TestTheMostSeriousProblemIsTheHeadline(t *testing.T) {
	row := func(rule, severity string) problemRow {
		x := problemRow{Label: rule}
		x.Rule, x.Severity = rule, severity
		return x
	}
	got := groupProblems([]problemRow{row("unplanned_event", "warning"), row("wrong_type", "error"), row("missing_event", "error"), row("consent_violation", "error")})
	var order []string
	for _, g := range got {
		order = append(order, g.Label)
	}
	if want := "[consent_violation wrong_type missing_event unplanned_event]"; fmt.Sprint(order) != want {
		t.Errorf("%v, want %s", order, want)
	}
}
