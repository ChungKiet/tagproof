package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// A database of the version before: its earlier plans get numbers and keep what they are, and nothing counts as approved.
func TestVersionsOfAnOlderDatabase(t *testing.T) {
	ctx, file := context.Background(), filepath.Join(t.TempDir(), "old.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	a, b := project(t, st, "a"), project(t, st, "b")
	st.Close()
	db, _ := sql.Open("sqlite", "file:"+file)
	for _, q := range []string{
		`ALTER TABLE projects DROP COLUMN version`, `ALTER TABLE projects DROP COLUMN approved_at`, `ALTER TABLE projects DROP COLUMN approved_by`, `ALTER TABLE scans DROP COLUMN plan_version`,
		`DROP TABLE plan_versions`, `CREATE TABLE plan_versions (id INTEGER PRIMARY KEY AUTOINCREMENT, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, journeys TEXT NOT NULL, plan TEXT NOT NULL, base_audit INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL, replaced_at INTEGER NOT NULL)`,
		`INSERT INTO plan_versions (project_id, journeys, plan, reason, replaced_at) VALUES (1,'j1','p1','upgrade',1000),(2,'x','x','upgrade',1500),(1,'j2','p2','restore',2000)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()
	for range 2 { // the second start changes nothing
		if st, err = store.Open(file); err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		p, _ := st.GetProject(ctx, a.ID)
		o, _ := st.GetProject(ctx, b.ID)
		if p.Version != 3 || o.Version != 2 || p.ApprovedAt != nil {
			t.Fatal(p.Version, o.Version, p.ApprovedAt)
		}
		vs, err := st.PlanVersions(ctx, a.ID, 10)
		if err != nil || len(vs) != 2 || vs[0].Version != 2 || vs[1].Version != 1 || vs[1].Plan != "p1" || vs[1].Complete {
			t.Fatalf("%+v %v", vs, err)
		}
		// Its site and devices were not noted, so they stay.
		if then := vs[1].At(p); len(then.Devices) != 2 || then.Plan != "p1" || then.ApprovedAt != nil {
			t.Fatalf("%+v", then)
		}
	}
}

func TestApprovalIsForOneVersion(t *testing.T) {
	ctx, st := context.Background(), testutil.OpenStore(t)
	p := project(t, st, "a")
	seen := *p
	p.Plan = "p2"
	if err := st.UpdateProject(ctx, p); err != nil || p.Version != 2 {
		t.Fatal(p.Version, err)
	}
	if err := st.ApprovePlan(ctx, &seen, "x"); !errors.Is(err, store.ErrChanged) {
		t.Fatal(err)
	}
	if err := st.ReplacePlan(ctx, &seen, &seen, "restore"); !errors.Is(err, store.ErrChanged) {
		t.Fatal(err)
	}
	if err := st.ApprovePlan(ctx, p, "x"); err != nil {
		t.Fatal(err)
	}
	// Someone saves the settings from a page that is older than the approval.
	if err := st.UpdateProject(ctx, p); err != nil || p.ApprovedAt == nil {
		t.Fatal("approval lost", err)
	}
	// Many edits later the approved version is still there, and the rest is not kept forever.
	for i := range 70 {
		p.Plan = fmt.Sprint("edit ", i)
		if err := st.UpdateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	vs, _ := st.PlanVersions(ctx, p.ID, 500)
	if v, err := st.LastApproved(ctx, p.ID); err != nil || v.Version != 2 || len(vs) != 51 || p.Version != 72 {
		t.Fatal(v, err, len(vs), p.Version)
	}
	if err := st.DeleteProject(ctx, p.ID, false); err != nil {
		t.Fatal(err)
	}
	if vs, _ = st.PlanVersions(ctx, p.ID, 500); len(vs) != 0 {
		t.Fatal("versions of a deleted project are still there")
	}
}
