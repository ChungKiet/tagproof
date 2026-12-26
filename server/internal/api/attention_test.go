package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
)

func TestWhatNeedsSomebodyFirst(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	scan := func(status string, d time.Duration) store.Scan {
		sc := store.Scan{ID: 7, Status: status, QueuedAt: now.Add(-d)}
		if sc.Done() || status == store.StatusError {
			sc.FinishedAt = ago(d)
		}
		return sc
	}
	problem := func(kind string, d time.Duration) store.Incident {
		return store.Incident{Kind: kind, FirstAt: now.Add(-d)}
	}
	day, hour := 24*time.Hour, time.Hour
	planned := func(at *time.Time) store.Project { return store.Project{ID: 1, Schedule: "@daily", NextRunAt: at} }
	soon := now.Add(hour)

	for _, c := range []struct {
		name        string
		p           store.Project
		scans       []store.Scan
		open        []store.Incident
		sources     []store.Connection
		level, says string
	}{
		{"fine", planned(&soon), []store.Scan{scan(store.StatusPassed, hour)}, nil, nil, needNothing, ""},
		{"new and old problems", planned(&soon), []store.Scan{scan(store.StatusFailed, hour)}, []store.Incident{problem(store.KindTracking, 9*day), problem(store.KindTracking, day), problem(store.KindTracking, 2*day)}, nil, needNew, "2 new problems since 24 Dec"},
		{"only old ones", planned(&soon), []store.Scan{scan(store.StatusFailed, hour)}, []store.Incident{problem(store.KindTracking, 9*day)}, nil, needKnown, "1 known problem"},
		{"a new one and a scan that did not run", planned(&soon), []store.Scan{scan(store.StatusError, hour)}, []store.Incident{problem(store.KindTracking, hour)}, nil, needNew, "1 new problem since 26 Dec"},
		{"did not run", planned(&soon), []store.Scan{scan(store.StatusError, hour), scan(store.StatusPassed, day)}, []store.Incident{problem(store.KindScanner, hour)}, nil, needBroken, "did not run"},
		{"stopped by a person is no fault", planned(&soon), []store.Scan{scan(store.StatusCancelled, hour), scan(store.StatusPassed, day)}, nil, nil, needNothing, ""},
		{"late", planned(ago(time.Hour)), []store.Scan{scan(store.StatusPassed, day)}, nil, nil, needBroken, "26 Dec, 11:00 UTC has not started"},
		{"a little late", planned(ago(5 * time.Minute)), []store.Scan{scan(store.StatusPassed, day)}, nil, nil, needNothing, ""},
		{"late, but it waits for a worker", planned(ago(time.Hour)), []store.Scan{scan(store.StatusQueued, hour), scan(store.StatusPassed, day)}, nil, nil, needNothing, ""},
		{"a schedule that was turned off", store.Project{ID: 1, Schedule: "nonsense"}, []store.Scan{scan(store.StatusPassed, day)}, nil, nil, needBroken, "not valid"},
		{"paused", store.Project{ID: 1, Schedule: "@daily", NextRunAt: ago(day), PausedAt: ago(2 * day)}, []store.Scan{scan(store.StatusPassed, 2*day)}, nil, nil, needNothing, ""},
		{"paused for long", store.Project{ID: 1, Schedule: "@daily", PausedAt: ago(20 * day)}, []store.Scan{scan(store.StatusPassed, 20*day)}, nil, nil, needUnchecked, "20 days, paused"},
		{"orders cannot be loaded", planned(&soon), []store.Scan{scan(store.StatusPassed, hour)}, nil, []store.Connection{{State: "refused"}}, needBroken, "orders cannot be loaded"},
		{"never", store.Project{ID: 1}, nil, nil, nil, needUnchecked, "Never checked"},
		{"first one runs", store.Project{ID: 1}, []store.Scan{scan(store.StatusRunning, 0)}, nil, nil, needUnchecked, "on its way"},
		{"old", store.Project{ID: 1}, []store.Scan{scan(store.StatusPassed, 12*day)}, nil, nil, needUnchecked, "Not checked for 12 days"},
		{"not everything", planned(&soon), []store.Scan{scan(store.StatusIncomplete, hour)}, []store.Incident{problem(store.KindCheck, hour), problem(store.KindCheck, hour)}, nil, needUnchecked, "2 things could not be checked"},
	} {
		got := attend(&c.p, c.scans, c.open, c.sources, now)
		if got.Level != c.level || !strings.Contains(got.Why, c.says) || (got.Level != needNothing) != (got.Href != "") {
			t.Errorf("%s: %+v, not %q %q", c.name, got, c.level, c.says)
		}
	}

	list := []attention{{Level: needKnown, Why: "b", count: 9}, {}, {Level: needUnchecked, Why: "c"}, {Level: needNew, Why: "few", count: 1}, {Level: needBroken, Why: "x"}, {Level: needNew, Why: "many", count: 4}}
	byAttention(list, func(a attention) (attention, string) { return a, a.Why })
	var order []string
	for _, a := range list {
		order = append(order, a.Why)
	}
	if want := []string{"many", "few", "x", "c", "b", ""}; !slices.Equal(order, want) {
		t.Errorf("%q", order)
	}
}
