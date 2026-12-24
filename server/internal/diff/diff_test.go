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
	r := Compare(prev, cur)
	eq(t, "new", r.New, "c", "e", "d") // c escalated warning -> error; errors sorted first
	eq(t, "resolved", r.Resolved, "a")
	eq(t, "persisting", r.Persisting, "b")
	if r.NewErrors() != 2 || r.ResolvedErrors() != 1 {
		t.Fatalf("counts: new errors %d resolved %d", r.NewErrors(), r.ResolvedErrors())
	}
}

func TestCompareFirstScan(t *testing.T) {
	r := Compare(nil, []Finding{f("a", "error")})
	eq(t, "new", r.New, "a")
	if len(r.Resolved)+len(r.Persisting) != 0 {
		t.Fatal("first scan should only have new findings")
	}
}

func TestCompareDowngradeIsNotNew(t *testing.T) {
	r := Compare([]Finding{f("a", "error")}, []Finding{f("a", "warning")})
	eq(t, "persisting", r.Persisting, "a")
	if len(r.New) != 0 {
		t.Fatal("error -> warning is not a new finding")
	}
}
