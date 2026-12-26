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

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := Zone(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestNext(t *testing.T) {
	base := time.Date(2026, 1, 14, 10, 7, 0, 0, time.UTC)
	for spec, want := range map[string]time.Time{
		"0 * * * *":   time.Date(2026, 1, 14, 11, 0, 0, 0, time.UTC),
		"@every 30m":  base.Add(30 * time.Minute),
		"@daily":      time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
		"0 6 * * 1-5": time.Date(2026, 1, 15, 6, 0, 0, 0, time.UTC),
		"0 6 29 2 *":  time.Date(2028, 2, 29, 6, 0, 0, 0, time.UTC),
		"":            {},
		// The zone in the expression goes before the one of the project.
		"TZ=Asia/Tokyo 0 6 * * *": time.Date(2026, 1, 14, 21, 0, 0, 0, time.UTC),
	} {
		got, err := Next(spec, time.UTC, base)
		if err != nil {
			t.Fatalf("%q: %v", spec, err)
		}
		if spec == "" {
			if got != nil {
				t.Fatalf("no schedule, but it runs at %s", got)
			}
			continue
		}
		if !got.Equal(want) {
			t.Errorf("%q: next = %s, want %s", spec, got, want)
		}
	}
	// 06:00 is another moment in each zone.
	for name, want := range map[string]string{"Asia/Ho_Chi_Minh": "2026-01-14T23:00:00Z", "Europe/Berlin": "2026-01-15T05:00:00Z", "America/New_York": "2026-01-14T11:00:00Z"} {
		got, err := Next("0 6 * * *", zone(t, name), base)
		if err != nil || got.UTC().Format(time.RFC3339) != want {
			t.Errorf("%s: %v %v, want %s", name, got, err, want)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, spec := range []string{"", "@hourly", "*/5 * * * *", "0 6 * * *", "0 */6 * * *", "0 6 29 2 *", "0,30 9-17 * * 1-5", "@every 5m"} {
		if err := Check(spec, time.UTC); err != nil {
			t.Errorf("%q: %v", spec, err)
		}
	}
	for _, spec := range []string{
		"* * * * *", "@every 1m", "0,1 6 * * *", "59,0 * * * *", // too often, some of the time
		"0 6 31 2 *", // no such day
		"not a cron", "0 25 * * *", "TZ=Mars/Base 0 6 * * *",
	} {
		if err := Check(spec, time.UTC); err == nil {
			t.Errorf("%q was accepted", spec)
		}
	}
	for _, name := range []string{"Local", "Mars/Base", "../etc/passwd"} {
		if _, err := Zone(name); err == nil {
			t.Errorf("zone %q was accepted", name)
		}
	}
}

// The days on which clocks change: each fixed time once a day, each hour of an hourly schedule once.
func TestClockChanges(t *testing.T) {
	const f = "2006-01-02 15:04 MST"
	for _, c := range []struct {
		name, zone, spec, after string
		want                    []string
	}{
		{"skipped time runs when the clocks have moved", "Europe/Berlin", "30 2 * * *", "2026-03-28T12:00:00Z",
			[]string{"2026-03-29 03:00 CEST", "2026-03-30 02:30 CEST", "2026-03-31 02:30 CEST"}},
		{"doubled time runs the first time", "Europe/Berlin", "30 2 * * *", "2026-10-24T12:00:00Z",
			[]string{"2026-10-25 02:30 CEST", "2026-10-26 02:30 CET", "2026-10-27 02:30 CET"}},
		{"six in the morning stays six", "Europe/Berlin", "0 6 * * *", "2026-03-27T12:00:00Z",
			[]string{"2026-03-28 06:00 CET", "2026-03-29 06:00 CEST", "2026-03-30 06:00 CEST"}},
		{"hourly over a skipped hour", "Europe/Berlin", "@hourly", "2026-03-29T00:10:00Z",
			[]string{"2026-03-29 03:00 CEST", "2026-03-29 04:00 CEST"}},
		{"hourly over a doubled hour", "Europe/Berlin", "@hourly", "2026-10-24T23:10:00Z",
			[]string{"2026-10-25 02:00 CEST", "2026-10-25 02:00 CET", "2026-10-25 03:00 CET"}},
		{"every six hours", "Europe/Berlin", "0 */6 * * *", "2026-03-28T20:00:00Z",
			[]string{"2026-03-29 00:00 CET", "2026-03-29 06:00 CEST", "2026-03-29 12:00 CEST"}},
		{"two times that fall together run once", "Europe/Berlin", "0,30 2 * * *", "2026-03-28T12:00:00Z",
			[]string{"2026-03-29 03:00 CEST", "2026-03-30 02:00 CEST", "2026-03-30 02:30 CEST"}},
		{"New York, spring", "America/New_York", "30 2 * * *", "2026-03-07T12:00:00Z",
			[]string{"2026-03-08 03:00 EDT", "2026-03-09 02:30 EDT"}},
		{"New York, autumn", "America/New_York", "30 1 * * *", "2026-10-31T12:00:00Z",
			[]string{"2026-11-01 01:30 EDT", "2026-11-02 01:30 EST"}},
		{"midnight that does not exist", "America/Santiago", "0 0 * * *", "2026-09-05T12:00:00Z",
			[]string{"2026-09-06 01:00 -03", "2026-09-07 00:00 -03"}},
	} {
		at, _ := time.Parse(time.RFC3339, c.after)
		for i, want := range c.want {
			next, err := Next(c.spec, zone(t, c.zone), at)
			if err != nil {
				t.Fatal(err)
			}
			if got := next.Format(f); got != want {
				t.Errorf("%s: run %d at %s, want %s", c.name, i+1, got, want)
			}
			if !next.After(at) {
				t.Fatalf("%s: does not move forward", c.name)
			}
			at = *next
		}
	}
	// Whatever moment it is asked at, a daily schedule comes once each day of the year.
	for _, name := range []string{"Europe/Berlin", "America/New_York", "Australia/Lord_Howe", "America/Santiago"} {
		loc, seen := zone(t, name), map[string]int{}
		at := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
		for at.Year() == 2026 {
			next, err := Next("15 2 * * *", loc, at)
			if err != nil {
				t.Fatal(err)
			}
			if next.Year() == 2026 {
				seen[next.Format(time.DateOnly)]++
			}
			at = *next
		}
		if len(seen) != 365 {
			t.Errorf("%s: ran on %d days", name, len(seen))
		}
		for day, n := range seen {
			if n != 1 {
				t.Errorf("%s: %d runs on %s", name, n, day)
			}
		}
	}
}

func project(t *testing.T, st *store.Store, name, spec, tz string, next *time.Time) *store.Project {
	t.Helper()
	p := &store.Project{Name: name, Journeys: "j", Plan: "p", Schedule: spec, Timezone: tz, NextRunAt: next}
	if err := st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

func scheduler(st *store.Store, now *time.Time) *Scheduler {
	return &Scheduler{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return *now }}
}

func TestRunOnceQueuesDueProjects(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	due := project(t, st, "due", "@every 1h", "", &past)
	project(t, st, "later", "@every 1h", "", &future)
	project(t, st, "manual", "", "", nil)
	s := scheduler(st, &now)
	if n, err := s.RunOnce(ctx); err != nil || n != 1 {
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
	if n, _ := s.RunOnce(ctx); n != 0 {
		t.Fatalf("second run queued %d", n)
	}
}

// The server was down for three days: one scan when it is back, then the next one at its usual time.
func TestRestartAfterDays(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	loc := zone(t, "Europe/Berlin")
	missed := time.Date(2026, 3, 27, 6, 0, 0, 0, loc)
	p := project(t, st, "shop", "0 6 * * *", "Europe/Berlin", &missed)
	now := time.Date(2026, 3, 30, 10, 0, 0, 0, loc)
	for i, want := range []int{1, 0} { // the second time as a server that starts once more
		if n, err := scheduler(st, &now).RunOnce(ctx); err != nil || n != want {
			t.Fatalf("start %d: queued %d, %v", i+1, n, err)
		}
	}
	got, _ := st.GetProject(ctx, p.ID)
	if want := time.Date(2026, 3, 31, 6, 0, 0, 0, loc); got.NextRunAt == nil || !got.NextRunAt.Equal(want) {
		t.Fatalf("next run %v, want %v", got.NextRunAt, want)
	}
}

// A schedule that became invalid in the database stops, and does not hold up the others.
func TestInvalidScheduleIsTurnedOff(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	past := now.Add(-time.Minute)
	bad := project(t, st, "bad", "0 6 31 2 *", "", &past)
	lost := project(t, st, "lost", "0 6 * * *", "Mars/Base", &past)
	good := project(t, st, "good", "@hourly", "", &past)
	s := scheduler(st, &now)
	if _, err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{bad.ID, lost.ID} {
		if p, _ := st.GetProject(ctx, id); p.NextRunAt != nil {
			t.Errorf("%s is still scheduled: %v", p.Name, p.NextRunAt)
		}
	}
	if p, _ := st.GetProject(ctx, good.ID); p.NextRunAt == nil {
		t.Error("the valid schedule stopped too")
	}
	if n, _ := s.RunOnce(ctx); n != 0 {
		t.Errorf("%d scans at the next look", n)
	}
}
