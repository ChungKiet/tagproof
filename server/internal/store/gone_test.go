package store_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"tagproof/server/internal/store"
)

func TestNumbersAreNeverGivenOutAgain(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "t.db")
	seen := map[string]bool{}
	for i := range int64(3) {
		// Opened anew each time: the server may restart between a deletion and the next project.
		st, err := store.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		p := &store.Project{Name: "shop", Journeys: "j", Plan: "p"}
		if err := st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		scan, _, err := st.Enqueue(ctx, p.ID, "manual", "")
		if err != nil {
			t.Fatal(err)
		}
		run, _, err := st.EnqueueRecon(ctx, p.ID, "manual")
		if err != nil {
			t.Fatal(err)
		}
		if p.ID != i+1 || scan.ID != i+1 || run.ID != i+1 || seen[p.DeployToken] {
			t.Errorf("round %d: project %d, scan %d, comparison %d", i, p.ID, scan.ID, run.ID)
		}
		seen[p.DeployToken] = true
		if err := st.DeleteProject(ctx, p.ID, true); err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
}

// A share link from before links had an end gets one when the server is upgraded; a visitor's audit is deleted instead.
func TestOldLinksGetAnEnd(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	st.EnqueueAudit(ctx, "https://own.example/")
	if _, err := st.EnqueuePublicAudit(ctx, "https://visitor.example/", "", 5, "", 0); err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, _ := sql.Open("sqlite", "file:"+file)
	for _, q := range []string{`UPDATE audits SET share_token='old' WHERE public=0`, `ALTER TABLE audits DROP COLUMN share_until`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	for range 2 { // the end does not move with each start
		if st, err = store.Open(file); err != nil {
			t.Fatal(err)
		}
		a, err := st.AuditByShareToken(ctx, "old")
		if err != nil || a.ShareUntil == nil {
			t.Fatal(err, a)
		}
		if left := time.Until(*a.ShareUntil); left > store.ShareFor || left < store.ShareFor-time.Minute {
			t.Error("ends in", left)
		}
		if v, _ := st.GetAudit(ctx, 2); v.ShareUntil != nil || v.OwnerKey == "" {
			t.Error("visitor's audit:", v.ShareUntil)
		}
		st.Close()
	}
}

func TestOneServerPerDataDirectory(t *testing.T) {
	dir := t.TempDir()
	release, err := store.Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lock(dir); !errors.Is(err, store.ErrInUse) {
		t.Fatal("two servers in one directory:", err)
	}
	other, err := store.Lock(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other()
	release()
	again, err := store.Lock(dir)
	if err != nil {
		t.Fatal("still locked after the first server stopped:", err)
	}
	again()
}
