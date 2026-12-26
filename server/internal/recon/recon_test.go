package recon_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/recon"
	"tagproof/server/internal/recon/demo"
)

// load writes the demo data in its export formats and reads it back with the real loaders.
func load(t *testing.T, d demo.Data) (*recon.Orders, map[string]*recon.Purchases, recon.DailyCounts) {
	t.Helper()
	var ob, gb, mb bytes.Buffer
	if err := d.WriteOrdersCSV(&ob); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteGA4Export(&gb); err != nil {
		t.Fatal(err)
	}
	if err := demo.WriteHitsCSV(&mb, d.Meta); err != nil {
		t.Fatal(err)
	}
	orders, err := recon.ReadOrders(&ob, recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	ga4, daily, err := recon.LoadGA4Export(&gb)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := recon.ReadPurchases(&mb, "meta", recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	return orders, map[string]*recon.Purchases{"ga4": ga4, "meta": meta}, daily
}

func flagged(d recon.Destination, flag string) []string {
	var out []string
	for _, s := range d.Segments {
		if slices.Contains(s.Flags, flag) {
			out = append(out, s.Dimension+"="+s.Value)
		}
	}
	slices.Sort(out)
	return out
}

func unexplained(d recon.Destination) []string {
	var out []string
	for _, s := range d.Segments {
		if slices.Contains(s.Flags, "low_match") && s.ExplainedBy == "" {
			out = append(out, s.Dimension+"="+s.Value)
		}
	}
	slices.Sort(out)
	return out
}

func TestReconcileFindsPlantedProblems(t *testing.T) {
	d := demo.Generate(7, 63)
	orders, hits, daily := load(t, d)
	res := recon.Reconcile(orders, hits, []string{"ga4", "meta"}, recon.DefaultOptions())

	if res.Excluded == 0 || res.Orders+res.Excluded != len(d.Orders) {
		t.Fatalf("orders kept %d excluded %d of %d", res.Orders, res.Excluded, len(d.Orders))
	}
	ga4, meta := res.Destinations[0], res.Destinations[1]
	t.Logf("GA4 match %.3f, dup %d, mismatch %d, orphans %d; Meta match %.3f", ga4.Match.P, ga4.Duplicated, ga4.Mismatched, ga4.Orphans, meta.Match.P)

	if ga4.Match.P < 0.75 || ga4.Match.P > 0.88 {
		t.Errorf("GA4 match rate %.3f outside the planted range", ga4.Match.P)
	}
	if got := unexplained(ga4); !slices.Equal(got, []string{"browser=Safari"}) {
		t.Errorf("GA4 low-match segments not explained by another dimension = %v, want only Safari", got)
	}
	for _, s := range ga4.Segments {
		if s.Value == "tablet" && s.ExplainedBy != "browser" {
			t.Errorf("tablet is low only through its Safari share: %+v", s)
		}
	}
	if got := flagged(ga4, "high_mismatch"); !slices.Equal(got, []string{"channel=email"}) {
		t.Errorf("GA4 value-mismatch segments = %v, want only email", got)
	}
	if got := flagged(ga4, "high_duplicates"); len(got) != 0 {
		t.Errorf("duplicates are spread evenly, no segment should be flagged: %v", got)
	}
	dupShare := float64(ga4.Duplicated) / float64(ga4.Matched)
	if dupShare < 0.02 || dupShare > 0.045 {
		t.Errorf("GA4 duplicate share %.3f, planted 3%%", dupShare)
	}
	if ga4.Basis != recon.BasisGoods || meta.Basis != recon.BasisTotal {
		t.Errorf("value basis: ga4 %s, meta %s", ga4.Basis, meta.Basis)
	}
	if len(ga4.ValueGap) != 1 || ga4.ValueGap[0].Value <= 0 {
		t.Errorf("email orders include shipping, so the value gap must be positive: %s", ga4.ValueGap)
	}
	if g := groupOf(t, ga4, "unknown"); ga4.Orphans != d.Truth.TestPurchases || g.Count != ga4.Orphans || g.Items[0].Why == "" {
		t.Errorf("orphans = %d %+v", ga4.Orphans, g)
	}
	checkSteps(t, ga4)
	checkSteps(t, meta)
	if ga4.Excluded == 0 {
		t.Error("purchases of cancelled orders should be counted separately")
	}

	// Meta: lower but even coverage, no value or duplicate problems; Safari slightly worse.
	if meta.Match.P < 0.78 || meta.Match.P > 0.87 || meta.Duplicated != 0 || meta.Mismatched != 0 || meta.Orphans != 0 {
		t.Errorf("meta: %+v", meta.Match)
	}
	if got := flagged(meta, "high_mismatch"); len(got) != 0 {
		t.Errorf("meta mismatch flags: %v", got)
	}

	// The broken-deploy days show in the daily match rate.
	inc := d.Truth.IncidentStart.Format(time.DateOnly)
	for _, p := range ga4.Daily {
		if p.Day == inc && p.Rate > 0.6 {
			t.Errorf("GA4 daily match on incident day %s = %.2f", inc, p.Rate)
		}
	}
	if len(daily["purchase"]) == 0 {
		t.Error("daily counts not derived from the GA4 export")
	}

	// Findings read like an audit: the biggest problems first.
	if len(res.Findings) == 0 || res.Findings[0].Severity == "warning" {
		t.Fatalf("findings: %+v", res.Findings)
	}
	text := ""
	for _, f := range res.Findings {
		text += f.Text + "\n"
	}
	for _, want := range []string{"browser = Safari", "channel = email", "more than once", "matches no order"} {
		if !strings.Contains(text, want) {
			t.Errorf("findings do not mention %q:\n%s", want, text)
		}
	}
}

func TestLoadersAcceptCommonFormats(t *testing.T) {
	// Shopify: one row per line item, totals on the first row only, "#" ids, BOM in the header.
	shopify := "\ufeffName,Created at,Financial Status,Total,Currency,Lineitem name\n" +
		"#1001,2026-01-14 10:00:00 +0100,paid,\"1,234.50\",eur,Shirt\n" +
		"#1001,,,,,Socks\n" +
		"#1002,2026-01-14 11:00:00 +0100,voided,10.00,EUR,Hat\n"
	file, err := recon.ReadOrders(strings.NewReader(shopify), recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	orders := file.List
	if len(orders) != 2 || orders[0].ID != "1001" || orders[0].Revenue != 1234.5 || orders[0].Currency != "EUR" || orders[1].Status != "voided" {
		t.Fatalf("orders: %+v", orders)
	}
	if _, err := recon.ReadOrders(strings.NewReader("foo,bar\n1,2\n"), recon.Reading{}); err == nil || !strings.Contains(err.Error(), "no id column") {
		t.Fatalf("missing columns should name the field: %v", err)
	}

	for in, want := range map[string]float64{"1.234,50": 1234.5, "$29.00": 29, "29,90 €": 29.9, "1,234": 1234, "-5.10": -5.1, "1.250.000 ₫": 1250000} {
		if v, ok, err := recon.ParseMoney(in); err != nil || !ok || v != want {
			t.Errorf("ParseMoney(%q) = %v %v %v", in, v, ok, err)
		}
	}
	for _, in := range []string{"2026-01-14", "2026-01-14T10:00:00Z", "1768384800", "1768384800000000", "20260114"} {
		if _, _, err := recon.ParseTime(in, nil); err != nil {
			t.Errorf("ParseTime(%q): %v", in, err)
		}
	}

	// GA4 BigQuery export: ints as strings, transaction id in ecommerce or in event_params.
	jsonl := `{"event_date":"20260114","event_timestamp":"1768384800000000","event_name":"purchase","ecommerce":{"transaction_id":"1001","purchase_revenue":12.5},"event_params":[{"key":"currency","value":{"string_value":"eur"}}]}
{"event_date":"20260114","event_timestamp":"1768384801000000","event_name":"purchase","ecommerce":{"transaction_id":"(not set)"},"event_params":[{"key":"transaction_id","value":{"string_value":"#1002"}},{"key":"value","value":{"int_value":"10"}}]}
{"event_date":"20260114","event_timestamp":"1768384802000000","event_name":"purchase","event_params":[{"key":"transaction_id","value":{"int_value":"5890805694672"}}]}
{"event_date":"20260114","event_name":"page_view","event_params":[]}
`
	export, daily, err := recon.LoadGA4Export(strings.NewReader(jsonl))
	if err != nil {
		t.Fatal(err)
	}
	if hits := export.List; len(hits) != 3 || hits[2].TxnID != "5890805694672" || hits[0].TxnID != "1001" || hits[0].Value != 12.5 || hits[0].Currency != "EUR" || hits[1].TxnID != "1002" || hits[1].Value != 10 {
		t.Fatalf("hits: %+v", export.List)
	}
	if daily["purchase"]["2026-01-14"] != 3 || daily["page_view"]["2026-01-14"] != 1 {
		t.Fatalf("daily: %v", daily)
	}
}

func TestLoadHitsFromGA4DataAPI(t *testing.T) {
	file, err := recon.ReadPurchases(strings.NewReader("transactionId,date,ecommercePurchases,purchaseRevenue\n1001,20261220,1,50\n1002,20261220,2,40\n1003,20261221,0,-20\n(not set),20261221,1,9\n"), "ga4", recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	hits := file.List
	if len(hits) != 4 || hits[0].TxnID != "1001" || hits[0].Value != 50 || hits[1].Value != 20 || hits[2].TxnID != "1002" || hits[3].TxnID != "" {
		t.Fatalf("%+v", hits)
	}
	if hits[0].Time.Format("2006-01-02") != "2026-12-20" {
		t.Fatal(hits[0].Time)
	}
	if _, err := recon.ReadPurchases(strings.NewReader("transactionId,transactions\n1,x\n"), "ga4", recon.Reading{}); err == nil {
		t.Fatal("a count that is no number must be refused")
	}
}

func small(orders []recon.Order, name string, hits []recon.Hit, opt recon.Options) recon.Result {
	return recon.Reconcile(&recon.Orders{List: orders}, map[string]*recon.Purchases{name: {List: hits}}, []string{name}, opt)
}

func TestReconcileSmall(t *testing.T) {
	at := time.Date(2026, 1, 14, 9, 0, 0, 0, time.UTC)
	orders := []recon.Order{
		{ID: "1", RawID: "#1", Created: at, Revenue: 10, Currency: "EUR"},
		{ID: "2", RawID: "#2", Created: at, Revenue: 20, Currency: "EUR"},
		{ID: "3", RawID: "#3", Created: at, Revenue: 30, Currency: "EUR"},
		{ID: "4", RawID: "#4", Created: at, Revenue: 40, Currency: "EUR", Status: "cancelled"},
	}
	hits := []recon.Hit{
		{TxnID: "1", RawTxnID: "1", Value: 10, HasValue: true},
		{TxnID: "1", RawTxnID: "1", Value: 10, HasValue: true},
		{TxnID: "2", RawTxnID: "2", Value: 20.001, HasValue: true, Currency: "EUR"}, // within tolerance
		{TxnID: "4", RawTxnID: "4", Value: 40, HasValue: true},
		{TxnID: "x", RawTxnID: "x", Value: 5, HasValue: true},
	}
	res := small(orders, "ga4", hits, recon.DefaultOptions())
	d := res.Destinations[0]
	if res.Orders != 3 || res.Excluded != 1 || d.Matched != 2 || d.Missing != 1 || d.MissingValue.String() != "30.00 EUR" ||
		d.Duplicated != 1 || d.ExtraHits != 1 || d.RepeatValue.String() != "10.00 EUR" || d.Mismatched != 0 || d.Orphans != 1 || d.Excluded != 1 {
		t.Fatalf("result: %+v", d)
	}
}

// Goods 24, shipping 5, paid 29: GA4 with 24 is right, and so is an ad tool with 29.
func TestValueBasis(t *testing.T) {
	at := time.Date(2026, 1, 14, 9, 0, 0, 0, time.UTC)
	order := func(id string) recon.Order {
		return recon.Order{ID: id, RawID: "#" + id, Created: at, Revenue: 29, Goods: 24, HasGoods: true}
	}
	hit := func(id string, v float64) recon.Hit {
		return recon.Hit{TxnID: id, RawTxnID: id, Value: v, HasValue: true}
	}
	orders := []recon.Order{order("1"), order("2"), order("3")}
	run := func(orders []recon.Order, name string, opt recon.Options, vs ...float64) (recon.Destination, []recon.Finding) {
		var hs []recon.Hit
		for i, v := range vs {
			hs = append(hs, hit(orders[i].ID, v))
		}
		r := small(orders, name, hs, opt)
		return r.Destinations[0], r.Findings
	}
	def := recon.DefaultOptions()
	for _, c := range []struct {
		name     string
		values   []float64
		basis    string
		mismatch int
		gap      float64
	}{
		{"ga4", []float64{24, 24, 24}, "goods", 0, 0},
		{"ga4", []float64{24, 24, 29}, "goods", 1, 5},
		{"ga4", []float64{29, 29, 29}, "total", 0, 0}, // another definition, used consistently
		{"ga4", []float64{24, 29}, "goods", 1, 5},     // undecided: Google's definition
		{"meta", []float64{29, 29, 24}, "total", 1, -5},
		{"meta", []float64{24, 29}, "total", 1, -5},
		{"ga4", []float64{7, 24, 24}, "goods", 1, -17},
	} {
		d, _ := run(orders, c.name, def, c.values...)
		if d.Basis != c.basis || d.Mismatched != c.mismatch || d.ValueGap.String() != (recon.Sums{{Value: c.gap}}).String() {
			t.Errorf("%s %v: basis %s, %d mismatched, gap %s; want %+v", c.name, c.values, d.Basis, d.Mismatched, d.ValueGap, c)
		}
	}
	opt := def
	opt.Basis = map[string]string{"ga4": "total"}
	if d, _ := run(orders, "ga4", opt, 24, 24, 24); d.Mismatched != 3 {
		t.Errorf("a chosen basis must win: %+v", d)
	}
	// Without a subtotal the difference may be shipping: a warning that says so, not an error.
	bare := []recon.Order{{ID: "1", RawID: "1", Created: at, Revenue: 29}}
	if _, fs := run(bare, "ga4", def, 24); !slices.ContainsFunc(fs, func(f recon.Finding) bool {
		return f.Kind == "value_mismatch" && f.Severity == "warning" && strings.Contains(f.Text, "Subtotal")
	}) {
		t.Errorf("findings: %+v", fs)
	}
	file, err := recon.ReadOrders(strings.NewReader("Name,Created at,Subtotal,Shipping,Total\n#1,2026-01-14,24.00,5.00,29.00\n#1,,,,\n"), recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	if got := file.List; len(got) != 1 || got[0].Goods != 24 || !got[0].HasGoods || got[0].Revenue != 29 {
		t.Errorf("%+v", got)
	}
}
