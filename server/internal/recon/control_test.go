package recon_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"tagproof/server/internal/recon"
)

// read opens a folder of testdata: orders.csv and one file per tool.
func read(t *testing.T, folder string, tools ...string) (*recon.Orders, map[string]*recon.Purchases) {
	t.Helper()
	open := func(name string) *os.File {
		f, err := os.Open("testdata/" + folder + "/" + name + ".csv")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	orders, err := recon.ReadOrders(open("orders"), recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*recon.Purchases{}
	for _, tool := range tools {
		if got[tool], err = recon.ReadPurchases(open(tool), tool, recon.Reading{}); err != nil {
			t.Fatal(err)
		}
	}
	return orders, got
}

func groupOf(t *testing.T, d recon.Destination, key string) recon.Group {
	t.Helper()
	i := slices.IndexFunc(d.Groups, func(g recon.Group) bool { return g.Key == key })
	if i < 0 {
		return recon.Group{Key: key}
	}
	return d.Groups[i]
}

// checkSteps: the way to the denominator adds up.
func checkSteps(t *testing.T, d recon.Destination) {
	t.Helper()
	n := 0
	for _, s := range d.Steps[:len(d.Steps)-1] {
		n += s.N
		if s.Key != "" && groupOf(t, d, s.Key).Count != -s.N {
			t.Errorf("%s: the step %q leaves out %d, its group lists %d", d.Name, s.Text, -s.N, groupOf(t, d, s.Key).Count)
		}
	}
	if last := d.Steps[len(d.Steps)-1]; last.Text != "compared" || last.N != n || n != d.Orders {
		t.Errorf("%s: the steps lead to %d, compared were %d: %+v", d.Name, n, d.Orders, d.Steps)
	}
}

// The answers were worked out by hand first: see testdata/control/README.md.
func TestTenOrdersByHand(t *testing.T) {
	orders, tools := read(t, "control", "ga4", "meta")
	res := recon.Reconcile(orders, tools, []string{"ga4", "meta"}, recon.DefaultOptions())
	if res.Orders != 9 || res.Excluded != 1 || res.Value.String() != "467.00 EUR" {
		t.Errorf("orders %d, left out %d, value %s; by hand 9, 1, 467.00", res.Orders, res.Excluded, res.Value)
	}
	type answer struct {
		basis                                                                    string
		received, missing, repeated, extra, notRight, currency, unknown, refunds int
		missingMoney, extraMoney, gap                                            string
	}
	want := map[string]answer{
		"ga4":  {"goods", 7, 2, 1, 1, 1, 0, 1, 1, "118.00 EUR", "48.00 EUR", "5.00 EUR"},
		"meta": {"total", 8, 1, 0, 0, 2, 1, 0, 0, "100.00 EUR", "0.00", "-5.00 EUR"},
	}
	for _, d := range res.Destinations {
		got := answer{d.Basis, d.Matched, d.Missing, d.Duplicated, d.ExtraHits, d.Mismatched, d.CurrencyDiff, d.Orphans, d.Excluded,
			d.MissingValue.String(), d.RepeatValue.String(), d.ValueGap.String()}
		if got != want[d.Name] {
			t.Errorf("%s\n got  %+v\n hand %+v", d.Name, got, want[d.Name])
		}
		checkSteps(t, d)
	}
}

// See testdata/orders110/README.md.
func TestHundredAndTenOrders(t *testing.T) {
	orders, tools := read(t, "orders110", "ga4")
	res := recon.Reconcile(orders, tools, []string{"ga4"}, recon.DefaultOptions())
	d := res.Destinations[0]
	if res.InFile != 110 || orders.Lines != 146 || res.Excluded != 10 || res.Orders != 100 || res.Value.String() != "5,047.61 USD" {
		t.Errorf("in the file %d on %d lines, left out %d, kept %d worth %s", res.InFile, orders.Lines, res.Excluded, res.Orders, res.Value)
	}
	if d.Orders != 100 || d.Matched != 92 || d.Match.P != 0.92 || d.Missing != 8 || d.MissingValue.String() != "397.44 USD" ||
		d.Duplicated != 2 || d.ExtraHits != 2 || d.RepeatValue.String() != "61.74 USD" || d.Orphans != 3 || d.Excluded != 5 ||
		d.Mismatched != 0 || d.Hits != 102 || d.IDColumn != "Id" || d.Basis != recon.BasisGoods {
		t.Errorf("%+v", d)
	}
	checkSteps(t, d)
	missing := groupOf(t, d, "missing")
	var ids []string
	for _, x := range missing.Items {
		ids = append(ids, x.ID)
		if x.Line == 0 || x.Day == "" || !strings.HasSuffix(x.Order, " USD") {
			t.Errorf("an order nobody can look up: %+v", x)
		}
	}
	if len(ids) != 8 || missing.Class != recon.Check {
		t.Errorf("missing: %v %s", ids, missing.Class)
	}
	if g := groupOf(t, d, "unknown"); g.Count != 3 || !slices.ContainsFunc(g.Items, func(x recon.Item) bool { return strings.Contains(x.Why, "test") }) {
		t.Errorf("unknown: %+v", g)
	}
	// Nothing written about it holds a whole id, and no word calls the gap lost money.
	all, _ := json.Marshal(res)
	for _, o := range orders.List {
		if strings.Contains(string(all), o.OtherIDs[0]) || strings.Contains(string(all), o.RawID+"\"") {
			t.Fatalf("the id %s is in the result", o.RawID)
		}
	}
	if low := strings.ToLower(string(all)); strings.Contains(low, "lost revenue") || strings.Contains(low, "revenue lost") || strings.Contains(low, "never received") {
		t.Error("a gap in tracking is told as lost revenue")
	}
}

// See testdata/edges/README.md.
func TestEdgeCases(t *testing.T) {
	orders, tools := read(t, "edges", "ga4")
	res := recon.Reconcile(orders, tools, []string{"ga4"}, recon.DefaultOptions())
	d := res.Destinations[0]
	if res.InFile != 18 || d.Orders != 14 || d.Matched != 11 || d.Missing != 3 || d.MissingValue.String() != "171.00 USD" || d.Undecided != 4 ||
		d.NoID != 1 || d.Orphans != 1 || d.Mismatched != 0 || d.ValueUnclear != 1 {
		t.Errorf("%+v", d)
	}
	checkSteps(t, d)
	if !slices.Equal(orders.NoID, []int{8}) || res.NoID != 1 {
		t.Errorf("rows without an id: %v", orders.NoID)
	}
	where := func(key string) (out []int) {
		for _, x := range groupOf(t, d, key).Items {
			out = append(out, max(x.Line, x.ToolLine))
		}
		return out
	}
	for key, want := range map[string][]int{
		"missing": {5, 16, 18}, "undecided": {3, 6, 7, 14}, "undecided_hits": {3, 5}, "no_id": {8}, "unknown": {10}, "refund": {17}, "amount": {12},
	} {
		if got := where(key); !slices.Equal(got, want) {
			t.Errorf("%s: lines %v, by hand %v", key, got, want)
		}
	}
	text := ""
	for _, f := range res.Findings {
		text += f.Text + "\n"
	}
	for _, want := range []string{"Up to 1 of them may be among the purchases without an id", "line 8", "4 orders cannot be decided"} {
		if !strings.Contains(text, want) {
			t.Errorf("the findings do not say %q:\n%s", want, text)
		}
	}
}
