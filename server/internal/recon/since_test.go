package recon

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Thirty days, ten orders each. What happens to them between two comparisons is known, so every number is too.
func followed(change func(o []Order) []Order, buys func(o Order) bool, gaps []Gap, covers Span) (*Orders, *Purchases) {
	f := &Orders{IDColumns: []string{"Id"}}
	for day := range 30 {
		for i := range 10 {
			f.List = append(f.List, Order{RawID: fmt.Sprintf("70%02d%02d", day, i), Revenue: 10, Currency: "USD", Status: "paid",
				Created: time.Date(2026, 11, 1+day, 9, i, 0, 0, time.UTC)})
		}
	}
	if change != nil {
		f.List = change(f.List)
	}
	p := &Purchases{Loaded: true, Gaps: gaps, Covers: covers}
	for _, o := range f.List {
		if buys(o) {
			p.List = append(p.List, Hit{Destination: "ga4", TxnID: NormID(o.RawID), RawTxnID: o.RawID, Time: o.Created, Value: 10, HasValue: true, Currency: "USD"})
		}
	}
	return f, p
}

func day(o Order) int {
	return o.Created.YearDay() - time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).YearDay() + 1
}

func TestFollowOrders(t *testing.T) {
	month := Span{time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	missing := func(o Order) bool { return strings.HasSuffix(o.RawID, "03") } // one a day
	hole := []Gap{{Span{time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)}, "Not loaded yet."}}
	run := func(f *Orders, p *Purchases) *Result {
		r := Reconcile(f, map[string]*Purchases{"ga4": p}, []string{"ga4"}, DefaultOptions())
		return &r
	}
	count := func(s *Since) map[string]int {
		out := map[string]int{}
		for _, g := range s.Groups {
			out[strings.TrimPrefix(g.Key, "since-")] = g.Count
			if len(g.Items) != g.Count || strings.Contains(g.Title+g.Why+g.Do, "{") {
				t.Errorf("%+v", g)
			}
		}
		return out
	}
	// Ten days in the middle are not there.
	first := run(followed(nil, func(o Order) bool { return !missing(o) && (day(o) < 11 || day(o) > 20) }, hole, month))
	if d := first.Destinations[0]; d.Missing != 20 || d.NotCompared != 100 {
		t.Fatalf("%+v", d)
	}
	snap := first.Snapshot("1")
	if s := fmt.Sprint(snap); len(snap["ga4"]) != 300 || strings.Contains(s, "701503") {
		t.Fatal("not every order is kept, or a whole id is")
	}
	check := func(name string, r *Result, same, fresh, older int, want map[string]int) {
		t.Helper()
		r.Follow(7, time.Now(), snap, "1", 1000)
		s := r.Destinations[0].Since
		if s == nil {
			t.Fatal(name, "not followed")
		}
		if got := count(s); fmt.Sprint(got) != fmt.Sprint(want) || s.Same != same || s.New != fresh || s.Older != older || s.Note != "" {
			t.Errorf("%s: %v, same %d, new %d, older %d, %q", name, got, s.Same, s.New, s.Older, s.Note)
		}
	}
	check("the same again", run(followed(nil, func(o Order) bool { return !missing(o) && (day(o) < 11 || day(o) > 20) }, hole, month)), 300, 0, 0, map[string]int{})

	// The ten days come: 90 of their orders are received, 10 are not. Nothing else moves.
	filled := run(followed(nil, func(o Order) bool { return !missing(o) }, nil, month))
	check("the days came", filled, 200, 0, 0, map[string]int{"settled": 100})
	items := filled.Destinations[0].Since.Groups[0].Items
	if n := len(slices.DeleteFunc(slices.Clone(items), func(i Item) bool { return i.Why != "without a purchase" })); n != 10 {
		t.Errorf("%d of them without a purchase", n)
	}
	// And it is the result of a comparison that never missed a day.
	never := run(followed(nil, func(o Order) bool { return !missing(o) }, nil, month))
	never.Destinations[0].Since, filled.Destinations[0].Since = nil, nil
	if a, b := fmt.Sprintf("%+v", never.Destinations[0].Groups), fmt.Sprintf("%+v", filled.Destinations[0].Groups); a != b {
		t.Error("late days leave a trace in the result")
	}

	check("everything at once", run(followed(func(list []Order) []Order {
		for i := range list {
			if day(list[i]) == 25 && i%10 < 4 {
				list[i].Cancelled = true // four, one of them had no purchase
			}
		}
		list = slices.DeleteFunc(list, func(o Order) bool { return day(o) <= 2 || o.RawID == "702907" }) // days 1 and 2 left the period
		return append(list, Order{RawID: "703001", Revenue: 5, Currency: "USD", Status: "paid", Created: time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)})
	}, func(o Order) bool {
		return (!missing(o) || day(o) == 5) && (day(o) < 11 || day(o) > 20) && o.RawID != "700808"
	}, hole, month)), 300-20-1-4-1-1, 1, 20, map[string]int{"arrived": 1, "lost": 1, "shop": 4, "gone": 1})

	// A shorter answer: what was judged is open again, not missing.
	check("a hole appears", run(followed(nil, func(o Order) bool { return !missing(o) && day(o) != 9 && (day(o) < 11 || day(o) > 20) },
		append([]Gap{{Span{time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)}, "Not loaded yet."}}, hole...), month)), 290, 0, 0, map[string]int{"waits": 10})

	// Days of orders that were not loaded are no deleted orders.
	f, p := followed(func(list []Order) []Order {
		return slices.DeleteFunc(list, func(o Order) bool { return day(o) == 8 })
	}, func(o Order) bool { return !missing(o) && (day(o) < 11 || day(o) > 20) }, hole, month)
	f.Covers, f.Gaps = month, []Gap{{Span{time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)}, "Not loaded yet."}}
	check("orders of a day are not there", run(f, p), 290, 0, 10, map[string]int{})

	// Ids of another kind, another project, and a file without ids: not followed, and nothing is said to be gone.
	other := run(followed(func(list []Order) []Order {
		for i := range list {
			list[i].RawID = "A-" + list[i].RawID
		}
		return list
	}, func(o Order) bool { return !missing(o) }, nil, month))
	other.Follow(7, time.Now(), snap, "1", 1000)
	if s := other.Destinations[0].Since; s == nil || s.Note == "" || len(s.Groups) != 0 || s.New != 0 {
		t.Errorf("%+v", s)
	}
	filled.Follow(7, time.Now(), snap, "2", 1000)
	if s := filled.Destinations[0].Since; s == nil || s.Note == "" {
		t.Error("two projects have the same hashes")
	}
	f, p = followed(nil, func(Order) bool { return true }, nil, month)
	p.NoIDs = true
	locked := run(f, p)
	if locked.Follow(7, time.Now(), snap, "1", 1000); locked.Destinations[0].Since != nil || len(locked.Snapshot("1")) != 0 {
		t.Error("orders are followed without ids")
	}
}
