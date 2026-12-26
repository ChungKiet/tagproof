package store_test

import (
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func TestRunLog(t *testing.T) {
	ctx, st := t.Context(), testutil.OpenStore(t)
	p := project(t, st, "shop")
	ready := time.Now().Add(-time.Minute)
	id, err := st.BeginRun(ctx, store.RunScan, 5, p.ID, ready)
	if err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.Runs(ctx, time.Now().Add(time.Hour)); len(runs) != 1 || runs[0].End != "" || runs[0].EndedAt != nil {
		t.Fatalf("what runs is listed whenever it began: %+v", runs)
	}
	if err := st.EndRun(ctx, id, store.EndDone, 90*time.Second, 700<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginRun(ctx, store.RunAudit, 6, 0, time.Now().Add(time.Hour)); err != nil { // never a wait below zero
		t.Fatal(err)
	}
	if err := st.CloseRunLog(ctx); err != nil { // the next start of the server
		t.Fatal(err)
	}
	runs, err := st.Runs(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(runs) != 2 {
		t.Fatal(runs, err)
	}
	if a := runs[0]; a.End != store.EndDone || a.CPU != 90*time.Second || a.Memory != 700<<20 || a.StartedAt.Sub(a.ReadyAt).Round(time.Second) != time.Minute {
		t.Fatalf("%+v", a)
	}
	if b := runs[1]; b.End != store.EndStopped || b.ReadyAt.After(b.StartedAt) {
		t.Fatalf("%+v", b)
	}
	if err := st.TrimRunLog(ctx, time.Now().Add(100*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.Runs(ctx, time.Time{}); len(runs) != 0 {
		t.Fatal("kept for ever")
	}
}

// What never comes back is ended, so that its project can be checked again; what is in time is left alone.
func TestFreeStuck(t *testing.T) {
	ctx, st := t.Context(), testutil.OpenStore(t)
	p := project(t, st, "shop")
	if _, _, err := st.EnqueueOrder(ctx, p.ID, "manual", "", "key-of-a-page"); err != nil {
		t.Fatal(err)
	}
	sc, err := st.Claim(ctx, "w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginRun(ctx, store.RunScan, sc.ID, p.ID, sc.QueuedAt); err != nil {
		t.Fatal(err)
	}
	a, _, err := st.EnqueueOwnAudit(ctx, "https://x.example/", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if a, err = st.ClaimAudit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginRun(ctx, store.RunAudit, a.ID, 0, a.QueuedAt); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.EnqueueRecon(ctx, p.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	rr, err := st.ClaimRecon(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginRun(ctx, store.RunRecon, rr.ID, p.ID, rr.QueuedAt); err != nil {
		t.Fatal(err)
	}
	limits := map[string]time.Duration{store.RunScan: time.Hour, store.RunAudit: time.Hour, store.RunRecon: time.Hour}
	if freed, err := st.FreeStuck(ctx, limits); len(freed) != 0 || err != nil {
		t.Fatal(freed, err)
	}
	for k := range limits {
		limits[k] = 0
	}
	if freed, err := st.FreeStuck(ctx, limits); len(freed) != 3 || err != nil {
		t.Fatal(freed, err)
	}
	if sc, _ = st.GetScan(ctx, sc.ID); sc.Status != store.StatusError || !strings.Contains(sc.Message, "gave it up") || !strings.Contains(sc.Message, "may have been placed already") {
		t.Fatalf("%+v", sc)
	}
	if a, _ = st.GetAudit(ctx, a.ID); a.Status != store.AuditError {
		t.Fatalf("%+v", a)
	}
	if rr, _ = st.GetReconRun(ctx, rr.ID); rr.Status != store.ReconError {
		t.Fatalf("%+v", rr)
	}
	if freed, _ := st.FreeStuck(ctx, limits); len(freed) != 0 {
		t.Fatal("freed twice")
	}
	if untold, _ := st.Untold(ctx, store.FromScan); len(untold) != 1 {
		t.Fatal("nobody will be told that the scan gave no result")
	}
}

func TestWaitingRuns(t *testing.T) {
	ctx, st := t.Context(), testutil.OpenStore(t)
	p := project(t, st, "shop")
	p.DeployDelay = 30
	if _, _, err := st.Deployed(ctx, p, "v1"); err != nil {
		t.Fatal(err)
	}
	if w, err := st.WaitingRuns(ctx); len(w) != 0 || err != nil {
		t.Fatal("a scan that waits after a deploy is not late:", w, err)
	}
	if _, _, err := st.EnqueueOwnAudit(ctx, "https://x.example/", "", false); err != nil {
		t.Fatal(err)
	}
	if w, _ := st.WaitingRuns(ctx); len(w) != 1 || w[0].Kind != store.RunAudit {
		t.Fatal(w)
	}
}
