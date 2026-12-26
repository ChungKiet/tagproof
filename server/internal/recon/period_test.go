package recon_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/recon"
)

// Ten orders a day for thirty days, 50 each.
func month() []recon.Order {
	var out []recon.Order
	for i := range 300 {
		id := fmt.Sprint(1000 + i)
		out = append(out, recon.Order{ID: id, RawID: "#" + id, Revenue: 50, Created: time.Date(2026, 11, 1+i/10, 8+i%10, 0, 0, 0, time.UTC), Precision: recon.Exact})
	}
	return out
}

func received(orders []recon.Order, keep func(i int) bool) []recon.Hit {
	var out []recon.Hit
	for i, o := range orders {
		if keep(i) {
			out = append(out, recon.Hit{TxnID: o.ID, RawTxnID: o.ID, Value: 50, HasValue: true, Time: o.Created, Precision: recon.Exact})
		}
	}
	return out
}

func TestDifferentPeriods(t *testing.T) {
	all := month()
	test := func(id string, day int) recon.Hit {
		return recon.Hit{TxnID: id, RawTxnID: id, Value: 1, HasValue: true, Time: time.Date(2026, 11, day, 12, 0, 0, 0, time.UTC), Precision: recon.Exact}
	}
	noTime := received(all, func(i int) bool { return i >= 200 })
	for i := range noTime {
		noTime[i].Time = time.Time{}
	}
	middle := func(i int) bool { return i < 100 || i >= 200 }
	cases := []struct {
		name                      string
		orders                    []recon.Order
		hits                      []recon.Hit
		span                      [2]string
		compared, missing, not    int
		orphans, outside          int
		kind, severity, mustMatch string
	}{
		{"file starts later", all, received(all, func(i int) bool { return i >= 200 }), [2]string{}, 100, 0, 200, 0, 0, "not_compared", "serious", "up to 2026-11-20"},
		{"no times in the file", all, noTime, [2]string{}, 100, 0, 200, 0, 0, "not_compared", "serious", "up to 2026-11-20"},
		{"file ends earlier, or tracking stopped", all, received(all, func(i int) bool { return i < 250 && i%10 != 3 }), [2]string{}, 250, 25, 50, 0, 0, "not_compared", "serious", "from 2026-11-26"},
		{"the export has other events of those days: tracking stopped", all, received(all, func(i int) bool { return i < 250 }), [2]string{"2026-11-01", "2026-11-30"}, 300, 50, 0, 0, 0, "missing", "serious", "50 of 300"},
		{"the export is known to end", all, received(all, func(i int) bool { return i < 250 }), [2]string{"2026-11-01", "2026-11-25"}, 250, 0, 50, 0, 0, "not_compared", "warning", "does not cover"},
		{"a test purchase shows the days are covered", all, append(received(all, func(i int) bool { return i < 250 }), test("T1", 30)), [2]string{}, 300, 50, 0, 1, 0, "missing", "serious", "50 of 300"},
		{"ten days in the middle are not in the file", all, received(all, middle), [2]string{}, 200, 0, 100, 0, 0, "not_compared", "serious", "between 2026-11-11 and 2026-11-20"},
		{"the same with ordinary loss around them", all, received(all, func(i int) bool { return middle(i) && i%10 != 3 }), [2]string{}, 200, 20, 100, 0, 0, "not_compared", "serious", "between 2026-11-11 and 2026-11-20"},
		{"the tool answered for the ten days: they are reported", all, received(all, middle), [2]string{"2026-11-01", "2026-11-30"}, 300, 100, 0, 0, 0, "missing", "critical", "100 of 300"},
		{"a test purchase in the ten days shows that they are covered", all, append(received(all, middle), test("T1", 15)), [2]string{}, 300, 100, 0, 1, 0, "missing", "critical", "100 of 300"},
		{"two half days in a row are loss", all, received(all, func(i int) bool { return i < 105 || i >= 115 }), [2]string{}, 300, 10, 0, 0, 0, "missing", "warning", "10 of 300"},
		{"four lost in a row at the end are lost", all, received(all, func(i int) bool { return i < 296 }), [2]string{}, 300, 4, 0, 0, 0, "missing", "warning", "4 of 300"},
		{"heavy loss is loss, not a period", all, received(all, func(i int) bool { return i%6 == 5 }), [2]string{}, 300, 250, 0, 0, 0, "missing", "critical", "250 of 300"},
		{"nothing in common", all[:100], []recon.Hit{test("9001", 20), test("9002", 21)}, [2]string{}, 0, 0, 100, 0, 2, "not_compared", "critical", "no day in common"},
		{"nothing recorded in the same days", all, []recon.Hit{test("T1", 12)}, [2]string{}, 300, 300, 0, 1, 0, "missing", "critical", "300 of 300"},
		{"file longer than the orders", all[100:200], received(all, func(int) bool { return true }), [2]string{}, 100, 0, 0, 0, 200, "outside_hits", "warning", "200 purchases"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &recon.Purchases{List: c.hits}
			if c.span[0] != "" {
				from, _ := time.Parse(time.DateOnly, c.span[0])
				to, _ := time.Parse(time.DateOnly, c.span[1])
				p.Covers = recon.Span{From: from, To: to.AddDate(0, 0, 1)}
			}
			res := recon.Reconcile(&recon.Orders{List: c.orders}, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions())
			d := res.Destinations[0]
			if d.Orders != c.compared || d.Missing != c.missing || d.NotCompared != c.not || d.Orphans != c.orphans || d.OutsideHits != c.outside {
				t.Fatalf("compared %d missing %d not compared %d orphans %d outside %d\n%+v", d.Orders, d.Missing, d.NotCompared, d.Orphans, d.OutsideHits, res.Findings)
			}
			checkSteps(t, d)
			if want := (recon.Sums{{Value: float64(c.missing) * 50}}); c.missing > 0 && d.MissingValue.String() != want.String() {
				t.Errorf("value: %s, want %s", d.MissingValue, want)
			}
			for _, f := range res.Findings {
				if f.Kind == "missing" && c.missing == 0 {
					t.Errorf("false alarm: %s", f.Text)
				}
				if f.Kind == c.kind && f.Severity == c.severity && strings.Contains(f.Text, c.mustMatch) {
					return
				}
			}
			t.Errorf("no %s %s finding with %q: %+v", c.severity, c.kind, c.mustMatch, res.Findings)
		})
	}
}

// Which days were loaded is known when TagProof loads them itself, and can be told from an export with all events.
func TestGaps(t *testing.T) {
	all := month()
	middle := func(i int) bool { return i < 100 || i >= 200 }
	at := func(day int) time.Time { return time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC) }
	month := recon.Span{From: at(1), To: at(31)}
	run := func(p *recon.Purchases) (recon.Destination, []recon.Finding) {
		res := recon.Reconcile(&recon.Orders{List: all}, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions())
		checkSteps(t, res.Destinations[0])
		return res.Destinations[0], res.Findings
	}
	// Five of the ten days could not be loaded, the tool answered for the others and had nothing.
	d, found := run(&recon.Purchases{List: received(all, middle), Covers: month, Gaps: []recon.Gap{{Span: recon.Span{From: at(11), To: at(16)}, Why: "not loaded yet"}}, Loaded: true})
	if d.NotCompared != 50 || d.Missing != 50 || d.Orders != 250 {
		t.Fatalf("not compared %d, missing %d of %d", d.NotCompared, d.Missing, d.Orders)
	}
	if g := groupOf(t, d, "period"); g.Count != 50 || g.Class != recon.Explained || g.Items[0].Why != "not loaded yet" || g.Items[0].Day != "2026-11-11 08:00" || g.Title != "Days that were not loaded" {
		t.Fatalf("days that were not loaded: %+v", g)
	}
	for _, f := range found {
		if f.Kind == "not_compared" && f.Severity != "warning" {
			t.Errorf("days that were not loaded raise an alarm: %+v", f)
		}
	}
	// An order that did arrive counts, also when its day was not loaded whole.
	if d, _ = run(&recon.Purchases{List: received(all, func(i int) bool { return middle(i) || i == 105 }), Covers: month, Gaps: []recon.Gap{{Span: recon.Span{From: at(11), To: at(21)}, Why: "not loaded yet"}}}); d.NotCompared != 99 || d.Matched != 201 || d.Missing != 0 {
		t.Fatalf("not compared %d, matched %d, missing %d", d.NotCompared, d.Matched, d.Missing)
	}

	// The BigQuery export: page views on every day show that a day is there.
	export := func(views func(day int) bool) *recon.Purchases {
		var b strings.Builder
		line := func(day, micro int64, name, more string) {
			fmt.Fprintf(&b, "{\"event_date\":\"202611%02d\",\"event_timestamp\":\"%d\",\"event_name\":\"%s\"%s}\n", day, micro, name, more)
		}
		for day := 1; day <= 30; day++ {
			if views(day) {
				line(int64(day), at(day).UnixMicro(), "page_view", "")
				line(int64(day), at(day).Add(23*time.Hour).UnixMicro(), "page_view", "")
			}
		}
		for i, o := range all {
			if middle(i) {
				line(int64(o.Created.Day()), o.Created.UnixMicro(), "purchase", `,"ecommerce":{"transaction_id":"`+o.ID+`","purchase_revenue":50}`)
			}
		}
		p, _, err := recon.LoadGA4Export(strings.NewReader(b.String()))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if d, _ = run(export(func(int) bool { return true })); d.Missing != 100 || d.NotCompared != 0 {
		t.Fatalf("visits but no purchases for ten days: missing %d, not compared %d", d.Missing, d.NotCompared)
	}
	d, found = run(export(func(day int) bool { return day <= 10 || day > 20 }))
	if d.Missing != 0 || d.NotCompared != 100 || groupOf(t, d, "period_open").Class != recon.Unclear {
		t.Fatalf("ten days are not in the export: missing %d, not compared %d", d.Missing, d.NotCompared)
	}
	if !slices.ContainsFunc(found, func(f recon.Finding) bool {
		return f.Kind == "not_compared" && f.Severity == "serious" && strings.Contains(f.Text, "between 2026-11-11 and 2026-11-20")
	}) {
		t.Fatalf("nobody is told: %+v", found)
	}
}
