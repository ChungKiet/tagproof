package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// Databases created before server-side events existed get the column on open.
func TestOpenAddsIngestColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE projects (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, base_url TEXT NOT NULL DEFAULT '',
		devices TEXT NOT NULL DEFAULT '', journeys TEXT NOT NULL, plan TEXT NOT NULL, schedule TEXT NOT NULL DEFAULT '', next_run_at INTEGER,
		webhook_url TEXT NOT NULL DEFAULT '', deploy_token TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
		INSERT INTO projects (name, journeys, plan, deploy_token, created_at, updated_at) VALUES ('old', 'j', 'p', 'tok', 1, 1);`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	p, err := st.GetProject(ctx, 1)
	if err != nil || p.Name != "old" || p.IngestToken != "" {
		t.Fatalf("old project: %+v %v", p, err)
	}
	p.IngestToken = "ing"
	if err := st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ProjectByIngestToken(ctx, "ing"); err != nil || got.ID != 1 {
		t.Fatalf("by ingest token: %+v %v", got, err)
	}
	if _, err := st.ProjectByIngestToken(ctx, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("an empty token must match nothing")
	}
}

// Server-side events are attributed by time, so a project that uses them never runs two scans at once.
func TestClaimRunsOneScanPerIngestProject(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	a, b := project(t, st, "a"), project(t, st, "b")
	a.IngestToken = "ing-a"
	if err := st.UpdateProject(ctx, a); err != nil {
		t.Fatal(err)
	}
	st.Enqueue(ctx, a.ID, "api", "")
	if got, err := st.Claim(ctx, "w1"); err != nil || got.ProjectID != a.ID {
		t.Fatalf("first claim: %+v %v", got, err)
	}
	st.Enqueue(ctx, a.ID, "deploy", "x") // queued while a's scan runs
	st.Enqueue(ctx, b.ID, "api", "")
	got, err := st.Claim(ctx, "w2")
	if err != nil || got.ProjectID != b.ID {
		t.Fatalf("second worker must skip a and take b: %+v %v", got, err)
	}
	if _, err := st.Claim(ctx, "w3"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a's second scan must wait: %v", err)
	}
}
