package store_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func queueProject(t *testing.T, change func(*store.Project)) (*store.Store, *store.Project) {
	t.Helper()
	st := testutil.OpenStore(t)
	due := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	p := &store.Project{Name: "shop", Journeys: "j", Plan: "p", Schedule: "0 6 * * *", NextRunAt: &due}
	if change != nil {
		change(p)
	}
	if err := st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return st, p
}

func scans(t *testing.T, st *store.Store, p *store.Project) []store.Scan {
	t.Helper()
	out, err := st.ListScans(context.Background(), p.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Two servers, or two ticks, that find the same project due at the same moment start one scan.
func TestDueOnce(t *testing.T) {
	st, p := queueProject(t, nil)
	next := time.Now().Add(24 * time.Hour)
	var wg sync.WaitGroup
	made := make(chan bool, 8)
	for range 8 {
		wg.Go(func() {
			created, err := st.RunDue(context.Background(), p, &next)
			if err != nil {
				t.Error(err)
			}
			made <- created
		})
	}
	wg.Wait()
	close(made)
	n := 0
	for ok := range made {
		if ok {
			n++
		}
	}
	if n != 1 || len(scans(t, st, p)) != 1 {
		t.Fatalf("%d created, %d scans", n, len(scans(t, st, p)))
	}
	// Queued and not run yet: the next time adds nothing.
	p, _ = st.GetProject(context.Background(), p.ID)
	if created, err := st.RunDue(context.Background(), p, &next); created || err != nil {
		t.Fatal(created, err)
	}
}

func TestDueWhileRunning(t *testing.T) {
	ctx := context.Background()
	st, p := queueProject(t, nil)
	if _, _, err := st.Enqueue(ctx, p.ID, "manual", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Claim(ctx, "w"); err != nil {
		t.Fatal(err)
	}
	next := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	if created, err := st.RunDue(ctx, p, &next); created || err != nil {
		t.Fatal(created, err)
	}
	if got, _ := st.GetProject(ctx, p.ID); got.NextRunAt == nil || !got.NextRunAt.Equal(next) {
		t.Fatal("the next run was not planned")
	}
	// With other settings the scan that runs is no answer.
	due := next
	p, _ = st.GetProject(ctx, p.ID)
	p.BaseURL = "https://other.example"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.NextRunAt = &due
	if created, err := st.RunDue(ctx, p, &next); !created || err != nil {
		t.Fatal(created, err)
	}
}

// Saving the settings at the moment a scan is due neither loses it nor moves it.
func TestSettingsSavedWhileDue(t *testing.T) {
	ctx := context.Background()
	st, p := queueProject(t, nil)
	due := *p.NextRunAt
	later := time.Now().Add(20 * time.Hour)
	p.Name, p.NextRunAt = "new name", &later // what the form works out
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	list, err := st.DueProjects(ctx, time.Now())
	if err != nil || len(list) != 1 || !list[0].NextRunAt.Equal(due) {
		t.Fatalf("%+v %v", list, err)
	}
	// Another time or another zone is a new plan.
	for _, change := range []func(){func() { p.Schedule = "0 7 * * *" }, func() { p.Timezone = "Asia/Tokyo" }} {
		change()
		at := later.Add(time.Hour).Truncate(time.Millisecond)
		p.NextRunAt = &at
		if err := st.UpdateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		if got, _ := st.GetProject(ctx, p.ID); !got.NextRunAt.Equal(at) {
			t.Fatalf("next run %v, want %v", got.NextRunAt, at)
		}
	}
	// Found due before it was edited: nothing starts on the old plan.
	if created, err := st.RunDue(ctx, &list[0], &later); created || err != nil {
		t.Fatal(created, err)
	}
}

func TestDeployWaits(t *testing.T) {
	ctx := context.Background()
	st, p := queueProject(t, func(p *store.Project) { p.DeployDelay = 10 })
	first, created, err := st.Deployed(ctx, p, "v1")
	if err != nil || !created || first.NotBefore == nil || time.Until(*first.NotBefore) < 9*time.Minute {
		t.Fatalf("%+v %v %v", first, created, err)
	}
	if _, err := st.Claim(ctx, "w"); err != store.ErrNotFound {
		t.Fatalf("it did not wait: %v", err)
	}
	// Two more deploys, one of them reported twice: the same scan, later, with both names.
	time.Sleep(5 * time.Millisecond)
	for _, ref := range []string{"v2", "v2", ""} {
		sc, created, err := st.Deployed(ctx, p, ref)
		if err != nil || created || sc.ID != first.ID || !sc.NotBefore.After(*first.NotBefore) || sc.TriggerRef != "v1, v2" {
			t.Fatalf("%q: %+v %v %v", ref, sc, created, err)
		}
	}
	// A person does not have to wait for it, and does not use it up.
	now, created, err := st.EnqueueManual(ctx, p.ID)
	if err != nil || !created || now.ID == first.ID {
		t.Fatalf("%+v %v %v", now, created, err)
	}
	if got, err := st.Claim(ctx, "w"); err != nil || got.ID != now.ID {
		t.Fatalf("%+v %v", got, err)
	}
	if err := st.StartNow(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteScan(ctx, now.ID, testutil.Report(), ""); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Claim(ctx, "w"); err != nil || got.ID != first.ID || got.TriggerRef != "v1, v2" {
		t.Fatalf("%+v %v", got, err)
	}
	// The same release reported once more while it is scanned is that scan; another release is not.
	if sc, created, err := st.Deployed(ctx, p, "v1, v2"); err != nil || created || sc.ID != first.ID {
		t.Fatalf("%+v %v %v", sc, created, err)
	}
	if sc, created, err := st.Deployed(ctx, p, "v3"); err != nil || !created || sc.ID == first.ID {
		t.Fatalf("%+v %v %v", sc, created, err)
	}
}

// A team that deploys all day still gets its scan.
func TestDeployWaitEnds(t *testing.T) {
	ctx := context.Background()
	st, p := queueProject(t, func(p *store.Project) { p.DeployDelay = 10 })
	first, _, err := st.Deployed(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	p.DeployDelay = 1000 // as if it had been put off again and again
	sc, _, err := st.Deployed(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if limit := first.QueuedAt.Add(4000 * time.Minute); sc.NotBefore.After(limit) {
		t.Fatal("no end to the wait")
	}
	p.DeployDelay = 1
	again, _, err := st.Deployed(ctx, p, "")
	if err != nil || again.NotBefore.Before(sc.NotBefore.Add(-time.Millisecond)) {
		t.Fatalf("a time that was promised moved closer: %v %v", again.NotBefore, err)
	}
}

func TestPauseAndResume(t *testing.T) {
	ctx := context.Background()
	st, p := queueProject(t, func(p *store.Project) { p.DeployDelay = 5 })
	byItself, _, _ := st.Deployed(ctx, p, "v1")
	byHand, _, err := st.Enqueue(ctx, p.ID, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // twice is the same
		if err := st.Pause(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Pause(ctx, 999); err != store.ErrNotFound {
		t.Fatal(err)
	}
	if sc, _ := st.GetScan(ctx, byItself.ID); sc.Status != store.StatusCancelled || !strings.Contains(sc.Message, "paused") {
		t.Fatalf("%+v", sc)
	}
	if sc, _ := st.GetScan(ctx, byHand.ID); sc.Status != store.StatusQueued {
		t.Fatalf("%+v", sc)
	}
	if sc, created, err := st.Deployed(ctx, p, "v2"); sc != nil || created || err != nil {
		t.Fatalf("%+v %v %v", sc, created, err)
	}
	if created, err := st.RunDue(ctx, p, p.NextRunAt); created || err != nil {
		t.Fatal(created, err)
	}
	// Saving other settings does not end the pause.
	paused, _ := st.GetProject(ctx, p.ID)
	at := time.Now().Add(-time.Second)
	paused.Name, paused.Schedule, paused.NextRunAt = "renamed", "@hourly", &at
	if err := st.UpdateProject(ctx, paused); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.DueProjects(ctx, time.Now()); len(list) != 0 {
		t.Fatal("a paused project is due")
	}
	next := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	if err := st.Resume(ctx, p.ID, &next, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetProject(ctx, p.ID)
	if got.PausedAt != nil || got.NextRunAt == nil || !got.NextRunAt.Equal(next) {
		t.Fatalf("%+v", got)
	}
	// Resume pressed twice does not move the plan.
	other := next.Add(time.Hour)
	if err := st.Resume(ctx, p.ID, &other, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetProject(ctx, p.ID); !got.NextRunAt.Equal(next) {
		t.Fatal("resumed twice")
	}
}

func TestCancelQueuedScan(t *testing.T) {
	ctx := context.Background()
	st, p := queueProject(t, nil)
	sc, _, err := st.EnqueueOrder(ctx, p.ID, "manual", "", "first-key")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := st.CancelScan(ctx, sc.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got, _ := st.GetScan(ctx, sc.ID); got.Status != store.StatusCancelled || strings.Contains(got.Message, "order") {
		t.Fatalf("no browser was open, so there is no order to warn of: %+v", got)
	}
	if _, err := st.Claim(ctx, "w"); err != store.ErrNotFound {
		t.Fatalf("a cancelled scan was started: %v", err)
	}
	// The confirmation was used: sent again, it is no second permission.
	if again, created, err := st.EnqueueOrder(ctx, p.ID, "manual", "", "first-key"); err != nil || created || again.ID != sc.ID {
		t.Fatalf("%+v %v %v", again, created, err)
	}
	// A result that comes after the cancel is not taken.
	x, _, _ := st.Enqueue(ctx, p.ID, "manual", "")
	if _, err := st.Claim(ctx, "w"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CancelScan(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteScan(ctx, x.ID, testutil.Report(testutil.Issue("a", "missing_event", "error")), "dir"); err != store.ErrCancelled {
		t.Fatalf("late result: %v", err)
	}
	if err := st.FailScan(ctx, x.ID, "late", "dir"); err != store.ErrCancelled {
		t.Fatalf("late failure: %v", err)
	}
	if fs, _ := st.Findings(ctx, x.ID); len(fs) != 0 {
		t.Fatal("findings of a cancelled scan were kept")
	}
	if got, _ := st.GetScan(ctx, x.ID); got.Status != store.StatusCancelled || got.Errors != 0 {
		t.Fatalf("%+v", got)
	}
}
