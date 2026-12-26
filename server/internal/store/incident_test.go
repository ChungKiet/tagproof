package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// problem is an error in one step of a journey.
func problem(name, rule, journey string, steps ...int) report.Issue {
	i := report.Issue{Fingerprint: journey + "|iphone|" + rule + "|" + name, Rule: rule, Severity: "error", Message: name, Journey: journey, Device: "iphone", PlanEvent: name}
	if len(steps) > 0 {
		first := steps[0] - 1
		i.StepIndex = &first
	}
	if len(steps) > 1 {
		for _, s := range steps {
			i.Steps = append(i.Steps, s-1)
		}
	}
	return i
}

type follower struct {
	t  *testing.T
	st *store.Store
	p  *store.Project
}

func follow(t *testing.T) *follower {
	st, p := queueProject(t, nil)
	return &follower{t, st, p}
}

// start takes the next scan of the project off the queue.
func (f *follower) start() int64 {
	f.t.Helper()
	ctx := context.Background()
	if _, _, err := f.st.Enqueue(ctx, f.p.ID, "schedule", ""); err != nil {
		f.t.Fatal(err)
	}
	sc, err := f.st.Claim(ctx, "w")
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.ScanSetup(ctx, sc.ID, f.p.Setup(), 1); err != nil {
		f.t.Fatal(err)
	}
	return sc.ID
}

func (f *follower) finish(id int64, version string, issues ...report.Issue) (opened, ended string) {
	f.t.Helper()
	r := testutil.Report(issues...)
	r.Tool.Version = version
	if err := f.st.CompleteScan(context.Background(), id, r, ""); err != nil {
		f.t.Fatal(err)
	}
	return f.changed(id)
}

func (f *follower) changed(id int64) (opened, ended string) {
	f.t.Helper()
	a, b, err := f.st.ScanIncidents(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	text := func(xs []store.Incident) string {
		var out []string
		for _, x := range xs {
			s := fmt.Sprintf("%s@%d", x.Message, x.Step)
			if x.Times > 1 {
				s += fmt.Sprintf(" x%d", x.Times)
			}
			if x.State != store.IncidentOpen {
				s += " " + x.State
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	return text(a), text(b)
}

func (f *follower) scan(issues ...report.Issue) (opened, ended string) {
	f.t.Helper()
	return f.finish(f.start(), "1", issues...)
}

func (f *follower) want(what, opened, ended, wantOpened, wantEnded string) {
	f.t.Helper()
	if opened != wantOpened || ended != wantEnded {
		f.t.Errorf("%s: opened %q ended %q, want %q and %q", what, opened, ended, wantOpened, wantEnded)
	}
}

func (f *follower) open() []store.Incident {
	f.t.Helper()
	xs, err := f.st.Incidents(context.Background(), f.p.ID, true, 100)
	if err != nil {
		f.t.Fatal(err)
	}
	return xs
}

func TestIncidentLife(t *testing.T) {
	f := follow(t)
	a, b := problem("a", "missing_event", "buy", 2), problem("b", "pii_leak", "buy", 1, 3)
	o, e := f.scan(a)
	f.want("first", o, e, "a@2", "")
	for range 3 {
		o, e = f.scan(a)
		f.want("the same again", o, e, "", "")
	}
	if x := f.open()[0]; x.Seen != 4 || x.FirstScan != 1 || x.LastScan != 4 {
		t.Fatalf("%+v", x)
	}
	o, e = f.scan(a, b)
	f.want("one more, in two steps", o, e, "b@1, b@3", "")
	b = problem("b", "pii_leak", "buy", 3)
	o, e = f.scan(a, b)
	f.want("repaired in one of the steps", o, e, "", "b@1 fixed")
	b = problem("b", "pii_leak", "buy", 3, 4)
	o, e = f.scan(a, b)
	f.want("and now in another step", o, e, "b@4", "")
	o, e = f.scan()
	f.want("all repaired", o, e, "", "a@2 fixed, b@3 fixed, b@4 fixed")
	o, e = f.scan()
	f.want("nothing", o, e, "", "")
	// The same mistake on another device, or in another journey, is another incident.
	c := a
	c.Device, c.Fingerprint = "desktop", "buy|desktop|missing_event|a"
	f.scan(c)
	o, e = f.scan(c, problem("a", "missing_event", "look", 2))
	f.want("another journey", o, e, "a@2", "")
}

// Only a scan that did the same thing to the end proves a repair.
func TestIncidentNeedsProof(t *testing.T) {
	stop := problem("stopped", diff.StepFailed, "buy", 2)
	left := problem("left", diff.NotChecked, "buy")
	left.Severity = "warning"
	gone := problem("purchase", "missing_event", "buy", 4)
	other := problem("elsewhere", "missing_event", "look", 1)
	a := problem("purchase", "value_mismatch", "buy", 4)
	weaker := a
	weaker.Severity = "warning"
	for name, c := range map[string]struct {
		next []report.Issue
		note string
	}{
		"the journey stopped before":           {[]report.Issue{stop}, "did not get to the end"},
		"the visit that buys was left out":     {[]report.Issue{left}, "left out"},
		"the event did not come at all":        {[]report.Issue{gone}, "event itself was missing"},
		"the same finding proves nothing here": {[]report.Issue{weaker}, "only as a warning"},
	} {
		f := follow(t)
		f.scan(a)
		if _, e := f.scan(c.next...); strings.Contains(e, "purchase") {
			t.Errorf("%s: %s", name, e)
		}
		var still *store.Incident
		for _, x := range f.open() {
			if x.Rule == a.Rule {
				still = &x
			}
		}
		if still == nil || !strings.Contains(still.Note, c.note) {
			t.Errorf("%s: %+v", name, still)
		}
		// Seen again after that, it is no news.
		if o, _ := f.scan(a); strings.Contains(o, "purchase") {
			t.Errorf("%s: told again: %s", name, o)
		}
		if _, e := f.scan(); !strings.Contains(e, "purchase@4 fixed") {
			t.Errorf("%s: a full scan did not end it: %q", name, e)
		}
	}
	f := follow(t)
	f.scan(a)
	o, e := f.scan(other)
	f.want("a problem in another journey does not matter", o, e, "elsewhere@1", "purchase@4 fixed")
}

func TestIncidentAfterOtherSettings(t *testing.T) {
	ctx := context.Background()
	f := follow(t)
	a := problem("a", "missing_event", "buy", 2)
	f.scan(a)
	f.p.Plan = "another plan"
	if err := f.st.UpdateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	o, e := f.scan(a)
	f.want("still there with other settings", o, e, "", "")
	f.p.BaseURL = "https://staging.example.com"
	if err := f.st.UpdateProject(ctx, f.p); err != nil {
		t.Fatal(err)
	}
	o, e = f.scan()
	f.want("gone at another address", o, e, "", "a@2 closed")
	xs, _ := f.st.Incidents(ctx, f.p.ID, false, 10)
	if len(xs) != 1 || !strings.Contains(xs[0].Note, "nothing proves a repair") {
		t.Fatalf("%+v", xs)
	}
	// A new TagProof may have other rules.
	f.scan(problem("b", "missing_event", "buy", 3))
	if _, e := f.finish(f.start(), "2"); e != "b@3 closed" {
		t.Fatal(e)
	}
	if xs, _ = f.st.Incidents(ctx, f.p.ID, false, 1); !strings.Contains(xs[0].Note, "TagProof itself was updated") {
		t.Fatalf("%+v", xs)
	}
}

// A problem that comes and goes is told twice at most, not at every change.
func TestIncidentFlaps(t *testing.T) {
	f := follow(t)
	a := problem("a", "missing_event", "buy", 2)
	f.scan(a)
	o, e := f.scan()
	f.want("gone", o, e, "", "a@2 fixed")
	o, e = f.scan(a)
	f.want("back", o, e, "a@2 x2", "")
	for range 4 { // every second scan
		o, e = f.scan()
		f.want("away for one scan", o, e, "", "")
		o, e = f.scan(a)
		f.want("and back", o, e, "", "")
	}
	stop := problem("stopped", diff.StepFailed, "buy", 1)
	for i, issues := range [][]report.Issue{{}, {stop}, {}, {}} { // the scan that stopped neither counts nor starts over
		o, e = f.scan(issues...)
		if want := i == 3; strings.Contains(e, "a@2 x2 fixed") != want {
			t.Fatalf("scan %d: ended %q", i+1, e)
		}
	}
	if x, _ := f.st.Incidents(context.Background(), f.p.ID, false, 1); x[0].Before == 0 {
		t.Fatalf("%+v", x)
	}
}

func TestIncidentNoResult(t *testing.T) {
	f := follow(t)
	ctx := context.Background()
	a := problem("a", "missing_event", "buy", 2)
	f.scan(a)
	fail := func() (string, string) {
		id := f.start()
		if err := f.st.FailScan(ctx, id, "timed out", ""); err != nil {
			t.Fatal(err)
		}
		return f.changed(id)
	}
	o, e := fail()
	f.want("no result", o, e, "timed out@0", "")
	o, e = fail()
	f.want("again", o, e, "", "")
	if len(f.open()) != 2 {
		t.Fatalf("a scan without a result ended something: %+v", f.open())
	}
	o, e = f.scan(a)
	f.want("a result again, with the known error", o, e, "", "timed out@0 fixed")
}

// Two workers: the scan that started first ends last. It opens what it saw, but its silence ends nothing.
func TestIncidentLateScan(t *testing.T) {
	f := follow(t)
	a, b := problem("a", "missing_event", "buy", 2), problem("b", "missing_event", "buy", 3)
	first, second := f.start(), f.start()
	o, e := f.finish(second, "1", a)
	f.want("second", o, e, "a@2", "")
	o, e = f.finish(first, "1", b)
	f.want("first, late", o, e, "b@3", "")
	if len(f.open()) != 2 {
		t.Fatalf("%+v", f.open())
	}
	o, e = f.scan()
	f.want("next", o, e, "", "a@2 fixed, b@3 fixed")
}

// The first start of a version that follows incidents: what was known stays known.
func TestIncidentsOfAnOlderDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tp.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := &store.Project{Name: "shop", Journeys: "j", Plan: "p"}
	broken := &store.Project{Name: "broken", Journeys: "j", Plan: "p"}
	for _, x := range []*store.Project{p, broken} {
		if err := st.CreateProject(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	f := &follower{t, st, p}
	f.scan(problem("long gone", "missing_event", "buy", 1))
	f.scan(problem("a", "pii_leak", "buy", 2), problem("b", "missing_event", "buy", 3))
	g := &follower{t, st, broken}
	if err := st.FailScan(ctx, g.start(), "timed out", ""); err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, _ := sql.Open("sqlite", "file:"+path)
	if _, err := db.Exec(`DROP TABLE incidents`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // the second start adds nothing
		if st, err = store.Open(path); err != nil {
			t.Fatal(err)
		}
		f.st, g.st = st, st
		if a, b := len(f.open()), len(g.open()); a != 2 || b != 1 {
			t.Fatalf("%d and %d open", a, b)
		}
		if a, b := f.open()[0], g.open()[0]; a.FirstScan != 2 || time.Since(a.FirstAt) > time.Minute || b.Kind != store.KindScanner {
			t.Fatalf("%+v %+v", a, b)
		}
		defer st.Close()
	}
	// The new scanner names every step of a problem: still nothing new.
	o, e := f.scan(problem("a", "pii_leak", "buy", 2, 4), problem("c", "missing_event", "buy", 1))
	f.want("after the upgrade", o, e, "c@1", "b@3 fixed")
	if n := len(f.open()); n != 3 {
		t.Fatalf("%d open: %+v", n, f.open())
	}
	if o, e = g.scan(); e != "timed out@0 fixed" {
		t.Fatal(o, e)
	}
}

func TestIncidentsGoWithTheirProject(t *testing.T) {
	ctx := context.Background()
	f := follow(t)
	f.scan(problem("a", "missing_event", "buy", 2))
	if _, err := f.st.DeleteBefore(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(f.open()) != 0 {
		t.Error("older than agreed, and still there")
	}
	f.scan(problem("a", "missing_event", "buy", 2))
	if err := f.st.DeleteProject(ctx, f.p.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(f.open()) != 0 {
		t.Error("the project is gone, its incidents are not")
	}
}
