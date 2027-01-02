package api

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

func TestDeadbandScalesToTheBusiestScan(t *testing.T) {
	scans := []store.Scan{ // newest first, like ListScans
		{ID: 4, Status: store.StatusRunning},
		{ID: 3, Status: store.StatusFailed, Hits: 60, Errors: 30, Warnings: 10},
		{ID: 2, Status: store.StatusPassed, Hits: 90},
		{ID: 1, Status: store.StatusPassed, Hits: 30, Warnings: 1},
	}
	d := buildDeadband(scans, 30, 960)
	if d == nil || len(d.Cols) != 3 {
		t.Fatalf("want 3 completed columns, got %+v", d)
	}
	if d.Cols[0].ID != 1 || d.Cols[2].ID != 3 {
		t.Fatalf("columns not oldest first: %d..%d", d.Cols[0].ID, d.Cols[2].ID)
	}
	count := func(c dbCol, class string) (n int) {
		for _, x := range c.Dots {
			if x.Class == class {
				n++
				if class == "h" && x.Y >= d.Base || class != "h" && x.Y <= d.Base {
					t.Fatalf("%s dot on the wrong side of the baseline: y=%d base=%d", class, x.Y, d.Base)
				}
			}
		}
		return n
	}
	perCol := min(5, ((d.W-d.Left)/3-8)/dbPitch)
	if got, room := count(d.Cols[1], "h"), dbUp*perCol; got != ceilDiv(90, d.HitUnit) || got > room || got*2 <= room {
		t.Fatalf("busiest scan should mostly fill the top: %d dots of %d (unit %d)", got, room, d.HitUnit)
	}
	if e, w := count(d.Cols[2], "e"), count(d.Cols[2], "w"); e+w > dbDown*perCol || (e+w)*2 <= dbDown*perCol || e <= w {
		t.Fatalf("problems: %d errors + %d warnings dots", e, w)
	}
	if got := count(d.Cols[0], "w"); got != 1 {
		t.Fatalf("a single warning still shows one dot, got %d", got)
	}
	if buildDeadband(scans[:2], 30, 960) != nil {
		t.Fatal("one completed scan is not a trend")
	}
}

func TestDeadbandMarksFlipsAndDeploys(t *testing.T) {
	mk := func(id int64, st, trig, ref string) store.Scan {
		return store.Scan{ID: id, Status: st, Trigger: trig, TriggerRef: ref, Hits: 10}
	}
	// newest first, like ListScans
	scans := []store.Scan{
		mk(5, store.StatusPassed, "manual", ""),
		mk(4, store.StatusPassed, "deploy", "v1.4.2"),
		mk(3, store.StatusFailed, "schedule", ""),
		mk(2, store.StatusPassed, "schedule", ""),
		mk(1, store.StatusPassed, "schedule", ""),
	}
	d := buildDeadband(scans, 30, 960)
	var got []string
	for _, c := range d.Cols {
		if c.Mark != nil {
			got = append(got, c.Mark.Class+":"+c.Mark.Text)
		}
	}
	want := []string{"bad:broke #3", "dep:deploy v1.4.2"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("marks = %v, want %v", got, want)
	}
	if d.Cols[0].Top <= dbTopPad-6 {
		t.Fatalf("chips need room above the columns, top=%d", d.Cols[0].Top)
	}
}

func TestRegisterComparesRules(t *testing.T) {
	f := func(rule, sev string) diff.Finding { return diff.Finding{Rule: rule, Severity: sev} }
	r := &diff.Result{
		New:        []diff.Finding{f("pii_leak", "error"), f("missing_param", "error")},
		Persisting: []diff.Finding{f("missing_param", "error"), f("duplicate_event", "warning")},
		Resolved:   []diff.Finding{f("consent_violation", "error"), f("duplicate_event", "warning")},
	}
	r.Unverified = []diff.Finding{f("wrong_type", "error")}
	var got []string
	for _, x := range buildRegister(r) {
		got = append(got, fmt.Sprintf("%s %d→%d %s", x.Rule, x.Base, x.Cur, x.Evidence))
	}
	want := []string{"pii_leak 0→1 new", "missing_param 1→2 worse, +1", "wrong_type 1→0 1 cannot be compared", "duplicate_event 2→1 better, −1", "consent_violation 1→0 fixed"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("register:\n got %q\nwant %q", got, want)
	}
}

func TestMatrixCounts(t *testing.T) {
	fs := []diff.Finding{{Rule: "pii_leak", Severity: "error", Journey: "a", Fingerprint: "pii_leak|a|desktop|ga4.page_view"},
		{Rule: "unexpected_event", Severity: "warning", Journey: "a", Fingerprint: "unexpected_event|a|desktop|ga4.scroll"}}
	m := buildMatrix([]string{"a", "b"}, []string{"ga4"}, fs)
	if m == nil || len(m.Rows) != 2 || m.Rows[0].Cells[0].Says() != "1 error, 1 warning" || m.Rows[1].Cells[0].Says() != "clean" {
		t.Fatalf("matrix = %+v", m)
	}
}

// A page that asks for a part nobody defined only fails when somebody opens it.
func TestTemplatesAreThere(t *testing.T) {
	var all strings.Builder
	files, err := fs.Glob(webFS, "web/templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		b, err := webFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	have := map[string]bool{}
	for _, m := range regexp.MustCompile(`\{\{-?\s*define "([^"]+)"`).FindAllStringSubmatch(all.String(), -1) {
		have[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`\{\{-?\s*template "([^"]+)"`).FindAllStringSubmatch(all.String(), -1) {
		if !have[m[1]] {
			t.Errorf("no template %q", m[1])
		}
	}
}

// A scan in which nothing could be opened and nothing was sent passes no check.
func TestMarksOfABlindScan(t *testing.T) {
	stuck := []diff.Finding{{Rule: "step_failed", Severity: "error"}}
	for _, m := range releaseMarks(stuck, 0, true) {
		if m.Class != "none" || m.Says == "Passed" {
			t.Errorf("%s: %s %q", m.Label, m.Class, m.Says)
		}
	}
	if m := releaseMarks(stuck, 12, true); m[1].Says != "Passed" {
		t.Errorf("a scan that saw hits: %+v", m[1])
	}
	if m := releaseMarks(nil, 0, false); m[1].Says != "Passed" {
		t.Errorf("a site that sends nothing: %+v", m[1])
	}
}
