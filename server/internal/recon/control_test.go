package recon_test

import (
	"math"
	"os"
	"testing"

	"tagproof/server/internal/recon"
)

// The answers were worked out by hand first: see testdata/control/README.md.
func TestTenOrdersByHand(t *testing.T) {
	open := func(name string) *os.File {
		f, err := os.Open("testdata/control/" + name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	orders, err := recon.LoadOrders(open("orders.csv"))
	if err != nil {
		t.Fatal(err)
	}
	hits := map[string][]recon.Hit{}
	for _, tool := range []string{"ga4", "meta"} {
		if hits[tool], err = recon.LoadHitsCSV(open(tool+".csv"), tool); err != nil {
			t.Fatal(err)
		}
	}
	res := recon.Reconcile(orders, hits, []string{"ga4", "meta"}, recon.DefaultOptions())
	if res.Orders != 9 || res.Excluded != 1 || math.Abs(res.Revenue-467) > 0.001 {
		t.Errorf("orders %d, left out %d, revenue %.2f; by hand 9, 1, 467.00", res.Orders, res.Excluded, res.Revenue)
	}
	type answer struct {
		basis                                                                    string
		received, missing, repeated, extra, notRight, currency, unknown, refunds int
		missingMoney, extraMoney, gap                                            float64
	}
	want := map[string]answer{
		"ga4":  {"goods", 7, 2, 1, 1, 1, 0, 1, 1, 118, 48, 5},
		"meta": {"total", 8, 1, 0, 0, 2, 1, 0, 0, 100, 0, -5},
	}
	cents := func(v float64) float64 { return math.Round(v*100) / 100 }
	for _, d := range res.Destinations {
		got := answer{d.Basis, d.Matched, d.Missing, d.Duplicated, d.ExtraHits, d.Mismatched, d.CurrencyDiff, d.Orphans, d.Excluded,
			cents(d.MissingRevenue), cents(d.ExtraRevenue), cents(d.ValueGap)}
		if got != want[d.Name] {
			t.Errorf("%s\n got  %+v\n hand %+v", d.Name, got, want[d.Name])
		}
	}
}
