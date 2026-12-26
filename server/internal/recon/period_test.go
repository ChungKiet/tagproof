package recon_test

import (
	"fmt"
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
