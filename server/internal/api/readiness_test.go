package api

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/pull"
)

func periodSources() []connRow {
	return []connRow{
		{Slot: "orders", Kind: "shopify", Zone: "UTC", Currency: "USD", State: "working", calendar: map[string]pull.LoadedDay{}},
		{Slot: "tracked-ga4", Kind: "ga4", Zone: "UTC", Currency: "USD", State: "working", calendar: map[string]pull.LoadedDay{}},
	}
}

func TestReadinessGapAndZeroOrders(t *testing.T) {
	rows := periodSources()
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 14; i++ {
		start := time.Date(2026, 6, i, 0, 0, 0, 0, time.UTC)
		name := start.Format(time.DateOnly)
		d := pull.LoadedDay{From: start, To: start.AddDate(0, 0, 1), Count: 5, Final: true}
		if i == 2 {
			d.Count = 0
		}
		rows[0].calendar[name] = d
		if i < 3 || i > 12 {
			d.Final = i != 14
			rows[1].calendar[name] = d
		}
	}
	got := checkPeriod(rows, url.Values{"from": {"2026-06-01"}, "to": {"2026-06-14"}}, now)
	if got.Ready != 3 || got.Total != 14 || got.Empty != 1 || !got.Retry || len(got.Ranges) != 5 {
		t.Fatalf("unexpected summary %+v", got)
	}
	if r := got.Ranges[2]; r.From != "2026-06-03" || r.To != "2026-06-12" || r.Days != 10 || r.Reason != "GA4 not loaded" || r.Ready {
		t.Fatalf("lost middle gap %+v", r)
	}
	if got.Ranges[4].Reason != "GA4 may still change" {
		t.Fatal(got.Ranges)
	}
}

// Sources without a gap show a full period, whatever the time of day.
func TestReadinessStartsWithSettledDays(t *testing.T) {
	for hour := range 24 {
		rows := periodSources()
		now := time.Date(2026, 6, 20, hour, 30, 0, 0, time.UTC)
		loaded := now.Add(-pull.Every)
		for start := now.Truncate(24*time.Hour).AddDate(0, 0, -30); start.Before(loaded); start = start.AddDate(0, 0, 1) {
			d := pull.LoadedDay{From: start, To: start.AddDate(0, 0, 1), Count: 5, Final: true}
			rows[0].calendar[start.Format(time.DateOnly)] = d
			d.Final = !loaded.Before(d.To.Add(pull.Settles))
			rows[1].calendar[start.Format(time.DateOnly)] = d
		}
		if got := checkPeriod(rows, nil, now); got.Ready != 14 || got.Total != 14 {
			t.Errorf("at %d:30: %d of %d, %s to %s", hour, got.Ready, got.Total, got.From, got.To)
		}
	}
}

func TestReadinessBoundaries(t *testing.T) {
	rows := periodSources()
	const day = "2026-03-08"
	start := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)
	q := url.Values{"from": {day}, "to": {day}}
	rows[0].Zone = "America/New_York"
	rows[1].Zone = "America/Toronto"
	rows[1].Currency = "CAD"
	d := pull.LoadedDay{From: start, To: start.Add(23 * time.Hour), Final: true, Count: 2}
	rows[0].calendar[day], rows[1].calendar[day] = d, d
	got := checkPeriod(rows, q, start)
	if got.Ready != 1 || len(got.Warnings) != 2 {
		t.Fatalf("same 23-hour day %+v", got)
	}
	for _, tc := range []struct {
		name   string
		change func(*pull.LoadedDay)
		want   string
	}{
		{"different midnight", func(d *pull.LoadedDay) { d.To = d.To.Add(time.Hour) }, "Different day boundaries"},
		{"partial", func(d *pull.LoadedDay) { d.Incomplete = true }, "partial data"},
		{"changed", func(d *pull.LoadedDay) { d.Retry = true }, "needs a refresh"},
		{"missing", func(d *pull.LoadedDay) { *d = pull.LoadedDay{} }, "GA4 not loaded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := d
			tc.change(&other)
			rows[1].calendar[day] = other
			got := checkPeriod(rows, q, start)
			if got.Ready != 0 || !strings.Contains(got.Ranges[0].Reason, tc.want) {
				t.Fatal(got.Ranges)
			}
		})
	}
}

func TestReadinessDatesAndScope(t *testing.T) {
	rows := periodSources()
	now := time.Date(2026, 2, 28, 18, 0, 0, 0, time.UTC)
	rows[0].Zone = "Asia/Ho_Chi_Minh"
	if got := checkPeriod(rows, nil, now); got.From != "2026-02-11" || got.To != "2026-02-24" || got.Ready != 0 || got.Empty != 0 {
		t.Fatal(got)
	}
	for _, query := range []string{"from=2026-01-01", "from=2026-01-02&to=2026-01-01", "from=2026-02-29&to=2026-03-01", "from=2025-01-01&to=2026-02-05"} {
		q, _ := url.ParseQuery(query)
		if got := checkPeriod(rows, q, now); got.Error == "" || got.Total != 0 {
			t.Errorf("accepted %q", query)
		}
	}
	q, _ := url.ParseQuery("from=2025-01-01&to=2026-02-04")
	if got := checkPeriod(rows, q, now); got.Total != 400 {
		t.Fatal(got)
	}
	rows[1].State = "unused"
	if checkPeriod(rows, q, now) != nil || checkPeriod(rows[:1], q, now) != nil {
		t.Fatal("included an inactive source")
	}
}
