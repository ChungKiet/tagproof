package schedule

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func TestNext(t *testing.T) {
	base := time.Date(2026, 1, 14, 10, 7, 0, 0, time.UTC)
	cases := []struct {
		spec string
		want time.Time
		err  bool
	}{
		{"", time.Time{}, false},
		{"0 * * * *", time.Date(2026, 1, 14, 11, 0, 0, 0, time.UTC), false},
		{"@every 30m", base.Add(30 * time.Minute), false},
		{"@daily", time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), false},
		{"* * * * *", time.Time{}, true},  // every minute: too often
		{"@every 1m", time.Time{}, true},  // too often
		{"not a cron", time.Time{}, true}, // invalid
	}
	for _, c := range cases {
		got, err := Next(c.spec, base)
		if c.err != (err != nil) {
			t.Fatalf("%q: err = %v", c.spec, err)
		}
		if c.err || c.spec == "" {
			if got != nil {
				t.Fatalf("%q: expected no time", c.spec)
			}
			continue
		}
		if !got.Equal(c.want) {
			t.Fatalf("%q: next = %s, want %s", c.spec, got, c.want)
		}
	}
}

func TestRunOnceQueuesDueProjects(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	due := &store.Project{Name: "due", Journeys: "j", Plan: "p", Schedule: "@every 1h", NextRunAt: &past}
	later := &store.Project{Name: "later", Journeys: "j", Plan: "p", Schedule: "@every 1h", NextRunAt: &future}
	manual := &store.Project{Name: "manual", Journeys: "j", Plan: "p"}
	for _, p := range []*store.Project{due, later, manual} {
		if err := st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	s := &Scheduler{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	n, err := s.RunOnce(ctx)
	if err != nil || n != 1 {
		t.Fatalf("queued %d, err %v", n, err)
	}
	scans, _ := st.ListScans(ctx, due.ID, 10)
	if len(scans) != 1 || scans[0].Trigger != "schedule" {
		t.Fatalf("scans: %+v", scans)
	}
	p, _ := st.GetProject(ctx, due.ID)
	if p.NextRunAt == nil || !p.NextRunAt.After(now) {
		t.Fatalf("next run not moved forward: %v", p.NextRunAt)
	}
	// Running again immediately queues nothing.
	if n, _ := s.RunOnce(ctx); n != 0 {
		t.Fatalf("second run queued %d", n)
	}
}
