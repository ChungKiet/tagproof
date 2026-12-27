package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What every list of projects asks for must not take longer with every scan there ever was.
func TestOutcomesReadsOnlyWhatIsNew(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var id, parent, unused int
	var plan string
	if err := s.db.QueryRow(`EXPLAIN QUERY PLAN `+outcomes, 0, StatusPassed, StatusFailed, StatusIncomplete).Scan(&id, &parent, &unused, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "SEARCH") || !strings.Contains(plan, "scans_finished") {
		t.Fatal(plan)
	}
}

// A page does not wait for something that is being saved. It sees what is saved, and only that; and it cannot write.
func TestReadersDoNotWait(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	names := func() (out []string) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		ps, err := s.ListProjects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			out = append(out, p.Name)
		}
		return out
	}
	p := &Project{Name: "before", Journeys: "x", Plan: "x"}
	if err := s.CreateProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE projects SET name='after'`); err != nil {
		t.Fatal(err)
	}
	if got := names(); len(got) != 1 || got[0] != "before" {
		t.Fatal(got)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := names(); got[0] != "after" {
		t.Fatal("what was saved is not there:", got)
	}
	if _, err := s.read.Exec(`UPDATE projects SET name='x'`); err == nil {
		t.Fatal("a reader can write")
	}
}
