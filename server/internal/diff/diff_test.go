package diff

import "testing"

func f(fp, sev string) Finding { return Finding{Fingerprint: fp, Severity: sev, Rule: "r"} }

func fps(fs []Finding) []string {
	var out []string
	for _, x := range fs {
		out = append(out, x.Fingerprint)
	}
	return out
}

func eq(t *testing.T, name string, got []Finding, want ...string) {
	t.Helper()
	g := fps(got)
	if len(g) != len(want) {
		t.Fatalf("%s = %v, want %v", name, g, want)
	}
	for i := range g {
		if g[i] != want[i] {
			t.Fatalf("%s = %v, want %v", name, g, want)
		}
	}
}

func TestCompare(t *testing.T) {
	prev := []Finding{f("a", "error"), f("b", "error"), f("c", "warning")}
	cur := []Finding{f("b", "error"), f("c", "error"), f("d", "warning"), f("e", "error")}
	r := Compare(prev, cur, "")
	eq(t, "new", r.New, "c", "e", "d") // c escalated warning -> error; errors sorted first
	eq(t, "resolved", r.Resolved, "a")
	eq(t, "persisting", r.Persisting, "b")
	if r.NewErrors() != 2 || r.ResolvedErrors() != 1 {
		t.Fatalf("counts: new errors %d resolved %d", r.NewErrors(), r.ResolvedErrors())
	}
}

// A journey that stopped early proves nothing about the steps after it.
func TestCompareStoppedJourney(t *testing.T) {
	at := func(fp, rule, journey, device string) Finding {
		return Finding{Fingerprint: fp, Severity: "error", Rule: rule, Journey: journey, Device: device}
	}
	prev := []Finding{at("a", "duplicate_event", "buy", "iphone"), at("b", "duplicate_event", "buy", "desktop"), at("c", "never_observed", "(all)", "(all)")}
	r := Compare(prev, []Finding{at("s", StepFailed, "buy", "iphone")}, "")
	eq(t, "unverified", r.Unverified, "a", "c")
	eq(t, "resolved", r.Resolved, "b")
	r = Compare([]Finding{at("s", StepFailed, "buy", "iphone")}, []Finding{at("s2", StepFailed, "buy", "iphone")}, "")
	eq(t, "a step that runs again is resolved", r.Resolved, "s")
	// Stopped at an earlier step, it never came to the one that failed last time.
	step := func(fp string, n int) Finding {
		x := at(fp, StepFailed, "buy", "iphone")
		x.Step = n
		return x
	}
	r = Compare([]Finding{step("s", 4)}, []Finding{step("s2", 2)}, "")
	eq(t, "not reached", r.Unverified, "s")
	r = Compare([]Finding{step("s", 2)}, []Finding{step("s2", 4)}, "")
	eq(t, "passed by", r.Resolved, "s")
}

func TestCompareFirstScan(t *testing.T) {
	r := Compare(nil, []Finding{f("a", "error")}, "")
	eq(t, "new", r.New, "a")
	if len(r.Resolved)+len(r.Persisting) != 0 {
		t.Fatal("first scan should only have new findings")
	}
}

func TestCompareDowngradeIsNotNew(t *testing.T) {
	r := Compare([]Finding{f("a", "error")}, []Finding{f("a", "warning")}, "")
	eq(t, "persisting", r.Persisting, "a")
	if len(r.New) != 0 {
		t.Fatal("error -> warning is not a new finding")
	}
}

// An order that was not allowed this time says nothing about the purchase errors of last time.
func TestCompareOrderLeftOut(t *testing.T) {
	at := func(fp, rule, journey, device string) Finding {
		return Finding{Fingerprint: fp, Severity: "error", Rule: rule, Journey: journey, Device: device}
	}
	prev := []Finding{at("a", "duplicate_event", "Test order", "desktop"), at("b", "duplicate_event", "Customer", "desktop")}
	r := Compare(prev, []Finding{at("n", NotChecked, "Test order", "desktop")}, "")
	eq(t, "unverified", r.Unverified, "a")
	eq(t, "resolved", r.Resolved, "b")
}

// Another plan or device: what is gone is not fixed, and what is new may be older.
func TestCompareOtherSettings(t *testing.T) {
	r := Compare([]Finding{f("a", "error")}, []Finding{f("b", "error")}, "the plan was changed")
	eq(t, "resolved", r.Resolved)
	eq(t, "unverified", r.Unverified, "a")
	if r.Unverified[0].Why != "the plan was changed" || r.New[0].Why != "the plan was changed, so it may be older" {
		t.Fatalf("%+v", r)
	}
}

// An event that is no longer sent is not sent twice either. That repairs nothing.
func TestCompareSilentEvent(t *testing.T) {
	at := func(fp, rule, device string) Finding {
		return Finding{Fingerprint: fp, Severity: "error", Rule: rule, Journey: "buy", Device: device, Event: "ga4 purchase"}
	}
	r := Compare([]Finding{at("a", "duplicate_event", "iphone"), at("b", "duplicate_event", "desktop")}, []Finding{at("m", "missing_event", "iphone")}, "")
	eq(t, "unverified", r.Unverified, "a")
	eq(t, "resolved", r.Resolved, "b")
	r = Compare([]Finding{at("m", "missing_event", "iphone")}, []Finding{}, "")
	eq(t, "an event that is sent again", r.Resolved, "m")
}

func TestCompareNewAfterStop(t *testing.T) {
	stop := Finding{Fingerprint: "s", Severity: "error", Rule: StepFailed, Journey: "buy", Device: "iphone"}
	r := Compare([]Finding{stop}, []Finding{{Fingerprint: "x", Severity: "error", Rule: "r", Journey: "buy", Device: "iphone"}}, "")
	if len(r.New) != 1 || r.New[0].Why == "" {
		t.Fatalf("%+v", r.New)
	}
}
