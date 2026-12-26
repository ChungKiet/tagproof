package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"tagproof/server/internal/store"
)

func twoWorkspaces(t *testing.T) (st *store.Store, a, b context.Context, second int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	w, err := st.CreateWorkspace(context.Background(), "Second")
	if err != nil {
		t.Fatal(err)
	}
	return st, store.In(context.Background(), store.FirstWorkspace), store.In(context.Background(), w.ID), w.ID
}

func addProject(t *testing.T, st *store.Store, ctx context.Context, name string) *store.Project {
	t.Helper()
	p := &store.Project{Name: name, Journeys: "j", Plan: "p"}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAWorkspaceFindsOnlyItsOwn(t *testing.T) {
	st, a, b, second := twoWorkspaces(t)
	p := addProject(t, st, b, "shop")
	sc, _, err := st.Enqueue(b, p.ID, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := st.EnqueueRecon(b, p.ID, "manual")
	if err != nil {
		t.Fatal(err)
	}
	au, _, err := st.EnqueueAudit(b, "https://shop.example")
	if err != nil || au.WorkspaceID != second || p.WorkspaceID != second {
		t.Fatalf("audit %+v project %+v %v", au, p, err)
	}
	up, _, err := st.EnqueueUpgradeAudit(b, p.ID, "https://shop.example", "")
	if err != nil || up.WorkspaceID != second {
		t.Fatalf("upgrade audit in workspace %d %v", up.WorkspaceID, err)
	}
	for _, ctx := range []context.Context{a, store.In(context.Background(), 0), store.In(context.Background(), -3)} {
		for what, f := range map[string]func() error{
			"project":        func() error { _, err := st.GetProject(ctx, p.ID); return err },
			"scan":           func() error { _, err := st.GetScan(ctx, sc.ID); return err },
			"comparison":     func() error { _, err := st.GetReconRun(ctx, run.ID); return err },
			"audit":          func() error { _, err := st.GetAudit(ctx, au.ID); return err },
			"delete project": func() error { return st.DeleteProject(ctx, p.ID, true) },
			"delete audit":   func() error { _, err := st.DeleteAudit(ctx, au.ID); return err },
			"share audit":    func() error { _, err := st.ShareAudit(ctx, au.ID, nil); return err },
			"update":         func() error { return st.UpdateProject(ctx, p) },
			"alerts":         func() error { return st.SetAlerts(ctx, p.ID, "https://evil.example", "") },
		} {
			if err := f(); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("%s of another workspace: %v", what, err)
			}
		}
		if ps, err := st.ListProjects(ctx); err != nil || len(ps) != 0 {
			t.Errorf("%d projects of another workspace, %v", len(ps), err)
		}
		if as, err := st.ListAudits(ctx, 0); err != nil || len(as) != 0 {
			t.Errorf("%d audits of another workspace, %v", len(as), err)
		}
	}
	// The same address waits already in one workspace: the other gets an audit of its own.
	if x, created, err := st.EnqueueAudit(a, "https://shop.example"); err != nil || !created || x.ID == au.ID {
		t.Errorf("the audit of another workspace was given out: %+v %v %v", x, created, err)
	}
	// The workers act for nobody and find everything.
	if _, err := st.GetProject(context.Background(), p.ID); err != nil {
		t.Error(err)
	}
	for kind, id := range map[string]int64{"projects": p.ID, "scans": sc.ID, "audits": au.ID, "recon-runs": run.ID} {
		if w, err := st.WorkspaceOf(a, kind, id); err != nil || w != second {
			t.Errorf("%s %d belongs to %d, %v", kind, id, w, err)
		}
	}
}

func TestSettingsArePerWorkspace(t *testing.T) {
	st, a, b, _ := twoWorkspaces(t)
	for ctx, v := range map[context.Context]string{a: "One", b: "Two"} {
		if err := st.SetSetting(ctx, "brand_name", v); err != nil {
			t.Fatal(err)
		}
	}
	for ctx, want := range map[context.Context]string{a: "One", b: "Two", context.Background(): "One"} {
		if v, err := st.Setting(ctx, "brand_name"); v != want || err != nil {
			t.Errorf("got %q, want %q (%v)", v, want, err)
		}
	}
}

func TestWorkspacesTakeTurns(t *testing.T) {
	st, a, b, second := twoWorkspaces(t)
	ctx := context.Background()
	for _, name := range []string{"a1", "a2", "a3", "a4"} {
		if _, _, err := st.Enqueue(a, addProject(t, st, a, name).ID, "manual", ""); err != nil {
			t.Fatal(err)
		}
	}
	late := addProject(t, st, b, "b1")
	if _, _, err := st.Enqueue(b, late.ID, "manual", ""); err != nil {
		t.Fatal(err)
	}
	if first, err := st.Claim(ctx, "w"); err != nil || first.ID != 1 {
		t.Fatalf("first %+v %v", first, err)
	}
	// Three more of the first workspace came earlier, but it has one running.
	if next, err := st.Claim(ctx, "w"); err != nil || next.ProjectID != late.ID {
		t.Fatalf("the second workspace waits behind the first: %+v %v", next, err)
	}

	// With a limit, a free worker stays free rather than running more of the same workspace.
	w, _ := st.GetWorkspace(ctx, store.FirstWorkspace)
	w.MaxRunning = 1
	if err := st.SaveWorkspace(ctx, w); err != nil {
		t.Fatal(err)
	}
	if sc, err := st.Claim(ctx, "w"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("over the limit: %+v %v", sc, err)
	}
	if _, _, err := st.EnqueueAudit(a, "https://shop.example"); err != nil {
		t.Fatal(err)
	}
	if x, err := st.ClaimAudit(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an audit over the limit: %+v %v", x, err)
	}
	if ws, err := st.WaitingRuns(ctx); err != nil || len(ws) != 0 {
		t.Errorf("what may not run counts as late: %+v %v", ws, err)
	}
	if err := st.FailScan(ctx, 1, "x", ""); err != nil {
		t.Fatal(err)
	}
	if sc, err := st.Claim(ctx, "w"); err != nil || sc.ID != 2 {
		t.Fatalf("after the first one ended: %+v %v", sc, err)
	}

	// The queue has a limit too, and only for the workspace it is set for.
	x, _ := st.GetWorkspace(ctx, second)
	x.MaxWaiting = 1
	if err := st.SaveWorkspace(ctx, x); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.EnqueueAudit(b, "https://1.example"); err != nil {
		t.Fatal(err)
	}
	if _, created, err := st.EnqueueAudit(b, "https://1.example"); err != nil || created {
		t.Errorf("asking again for the one that waits: %v %v", created, err)
	}
	if _, _, err := st.EnqueueAudit(b, "https://2.example"); !errors.Is(err, store.ErrWorkspaceFull) {
		t.Errorf("over the limit: %v", err)
	}
	if _, _, err := st.EnqueueAudit(a, "https://2.example"); err != nil {
		t.Errorf("another workspace: %v", err)
	}
}

func TestDeletingAWorkspaceLeavesTheOthers(t *testing.T) {
	st, a, b, second := twoWorkspaces(t)
	mine, gone := addProject(t, st, a, "shop"), addProject(t, st, b, "shop")
	if _, _, err := st.EnqueueAudit(b, "https://shop.example"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(b, "brand_name", "Two"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWorkspace(b, store.FirstWorkspace); !errors.Is(err, store.ErrFirstWorkspace) {
		t.Errorf("the first one: %v", err)
	}
	if _, err := st.ClaimAudit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWorkspace(b, second); !errors.Is(err, store.ErrBusy) {
		t.Errorf("while an audit runs: %v", err)
	}
	if err := st.FailAudit(context.Background(), 1, "x", ""); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWorkspace(b, second); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetProject(context.Background(), gone.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("its project: %v", err)
	}
	if as, _ := st.ListAudits(context.Background(), 0); len(as) != 0 {
		t.Errorf("%d audits left", len(as))
	}
	if v, _ := st.Setting(b, "brand_name"); v != "" {
		t.Errorf("its settings are still there: %q", v)
	}
	if _, err := st.GetProject(a, mine.ID); err != nil {
		t.Errorf("the project of the other workspace: %v", err)
	}
	if w, err := st.CreateWorkspace(context.Background(), "Third"); err != nil || w.ID <= second {
		t.Errorf("number %d was given out again, %v", w.ID, err)
	}
}
