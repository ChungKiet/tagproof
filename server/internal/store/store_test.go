package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func project(t *testing.T, st *store.Store, name string) *store.Project {
	t.Helper()
	p := &store.Project{Name: name, Journeys: "j", Plan: "p", Devices: []string{"desktop-chrome", "iphone"}}
	if err := st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProjectsRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	p := project(t, st, "shop")
	if p.DeployToken == "" {
		t.Fatal("deploy token not generated")
	}
	got, err := st.GetProject(ctx, p.ID)
	if err != nil || got.Name != "shop" || len(got.Devices) != 2 || got.Devices[1] != "iphone" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if byTok, err := st.ProjectByToken(ctx, p.DeployToken); err != nil || byTok.ID != p.ID {
		t.Fatalf("by token: %v", err)
	}
	if _, err := st.ProjectByToken(ctx, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("empty token must not match")
	}
	if err := st.CreateProject(ctx, &store.Project{Name: "shop", Journeys: "j", Plan: "p"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if err := st.DeleteProject(ctx, p.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetProject(ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("project still there after delete")
	}
}

func TestQueue(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	a, b := project(t, st, "a"), project(t, st, "b")

	s1, created, _ := st.Enqueue(ctx, a.ID, "api", "")
	if !created {
		t.Fatal("first enqueue should create")
	}
	if again, created, _ := st.Enqueue(ctx, a.ID, "deploy", "abc"); created || again.ID != s1.ID {
		t.Fatal("a second queued scan for the same project must be coalesced")
	}
	st.Enqueue(ctx, b.ID, "api", "")

	got, err := st.Claim(ctx, "w1")
	if err != nil || got.ID != s1.ID || got.Status != store.StatusRunning || got.StartedAt == nil {
		t.Fatalf("claim: %+v %v", got, err)
	}
	// While a's scan runs, a deploy should queue a new one (the site changed after the scan started).
	if _, created, _ := st.Enqueue(ctx, a.ID, "deploy", "def"); !created {
		t.Fatal("enqueue while running should create a new scan")
	}
	st.Claim(ctx, "w1")
	st.Claim(ctx, "w1")
	if _, err := st.Claim(ctx, "w1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("queue should be empty, got %v", err)
	}
	// The server stops: each project gets one of its scans again.
	again, failed, err := st.RecoverInterrupted(ctx)
	if err != nil || again+failed != 3 || again < 2 {
		t.Fatalf("recover: %d again, %d ended, %v", again, failed, err)
	}
}

func TestInterruptedScans(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	plain, order, next := project(t, st, "plain"), project(t, st, "order"), project(t, st, "next")
	s1, _, _ := st.Enqueue(ctx, plain.ID, "schedule", "")
	s2, _, err := st.EnqueueOrder(ctx, order.ID, "manual", "", "a-key-for-this")
	if err != nil {
		t.Fatal(err)
	}
	s3, _, _ := st.Enqueue(ctx, next.ID, "deploy", "one")
	for range 3 {
		if _, err := st.Claim(ctx, "w"); err != nil {
			t.Fatal(err)
		}
	}
	s4, created, _ := st.Enqueue(ctx, next.ID, "deploy", "two")
	if !created {
		t.Fatal("no successor")
	}
	if again, failed, err := st.RecoverInterrupted(ctx); err != nil || again != 1 || failed != 2 {
		t.Fatalf("%d again, %d ended, %v", again, failed, err)
	}
	get := func(id int64) *store.Scan {
		t.Helper()
		sc, err := st.GetScan(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	if sc := get(s1.ID); sc.Status != store.StatusQueued || sc.StartedAt != nil || sc.Restarts != 1 {
		t.Errorf("the plain scan does not wait again: %+v", sc)
	}
	if sc := get(s2.ID); sc.Status != store.StatusError || !strings.Contains(sc.Message, "may have been placed already") {
		t.Errorf("the scan with an order: %+v", sc)
	}
	if open, _ := st.Incidents(ctx, order.ID, true, 9); len(open) != 1 || open[0].Kind != store.KindScanner {
		t.Errorf("nobody hears that the scan with an order has no result: %+v", open)
	}
	if sc := get(s3.ID); sc.Status != store.StatusError || get(s4.ID).Status != store.StatusQueued {
		t.Errorf("the scan with a successor: %+v", sc)
	}
	if open, _ := st.Incidents(ctx, next.ID, true, 9); len(open) != 0 {
		t.Errorf("a problem is told although the next scan is waiting: %+v", open)
	}

	// The same scan stops the server again: that is enough.
	for {
		if _, err := st.Claim(ctx, "w"); err != nil {
			break
		}
	}
	if again, _, err := st.RecoverInterrupted(ctx); err != nil || again != 1 { // the successor of the third, for the first time
		t.Fatalf("%d again, %v", again, err)
	}
	if sc := get(s1.ID); sc.Status != store.StatusError || !strings.Contains(sc.Message, "for the second time") || sc.FinishedAt == nil {
		t.Errorf("after two stops: %+v", sc)
	}
}

func TestCompleteScanStoresFindingsAndVolumes(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	p := project(t, st, "shop")
	sc, _, _ := st.Enqueue(ctx, p.ID, "api", "")
	st.Claim(ctx, "w")
	step := 3
	iss := testutil.Issue("fp1", "missing_event", "error")
	iss.StepIndex = &step
	legacy := report.Issue{Rule: "never_observed", Severity: "warning", Journey: "(all)", Device: "(all)", PlanEvent: "x"}
	if err := st.CompleteScan(ctx, sc.ID, testutil.Report(iss, legacy), "dir"); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetScan(ctx, sc.ID)
	if got.Status != store.StatusFailed || got.Errors != 1 || got.Warnings != 1 || got.Hits != 3 || got.ReportDir != "dir" {
		t.Fatalf("scan: %+v", got)
	}
	fs, _ := st.Findings(ctx, sc.ID)
	if len(fs) != 2 || fs[0].Fingerprint != "fp1" || fs[1].Fingerprint != "(all)|(all)|never_observed|x|" {
		t.Fatalf("findings: %+v", fs)
	}
	vols, _ := st.EventVolumes(ctx, p.ID, 10)
	want := map[string]int{"ga4/page_view": 2, "meta/Purchase": 1}
	if len(vols) != 2 {
		t.Fatalf("volumes: %+v", vols)
	}
	for _, v := range vols {
		if want[v.Destination+"/"+v.Event] != v.Count {
			t.Fatalf("volume %+v", v)
		}
	}
	if prev, err := st.PreviousCompleted(ctx, p.ID, sc.ID+1); err != nil || prev.ID != sc.ID {
		t.Fatalf("previous completed: %v", err)
	}
}

// Only the same site, devices, journeys and plan can show that something was repaired.
func TestSettingsNote(t *testing.T) {
	base := store.Project{BaseURL: "https://a.example", Devices: []string{"iphone"}, Journeys: "j", Plan: "p"}
	before := &store.Scan{ID: 7, Setup: base.Setup()}
	for name, c := range map[string]struct {
		change func(*store.Project)
		same   bool
	}{
		"name and schedule": {func(p *store.Project) { p.Name, p.Schedule = "x", "0 6 * * *" }, true},
		"address":           {func(p *store.Project) { p.BaseURL = "https://staging.a.example" }, false},
		"devices":           {func(p *store.Project) { p.Devices = []string{"pixel"} }, false},
		"journeys":          {func(p *store.Project) { p.Journeys = "k" }, false},
		"plan":              {func(p *store.Project) { p.Plan = "q" }, false},
		"server events":     {func(p *store.Project) { p.IngestToken = "t" }, false},
	} {
		p := base
		c.change(&p)
		if got := store.SettingsNote(&p, before, &store.Scan{Setup: p.Setup()}); (got == "") != c.same {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A scan of an older version recorded nothing: only trusted when the project was not edited since.
	start := time.Now()
	old, p := &store.Scan{ID: 7, StartedAt: &start}, base
	if p.UpdatedAt = start.Add(-time.Hour); store.SettingsNote(&p, old, &store.Scan{Setup: p.Setup()}) != "" {
		t.Error("not edited, and still not compared")
	}
	if p.UpdatedAt = start.Add(time.Hour); store.SettingsNote(&p, old, &store.Scan{Setup: p.Setup()}) == "" {
		t.Error("edited since, and compared all the same")
	}
}
