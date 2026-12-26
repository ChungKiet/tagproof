package recon_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"tagproof/server/internal/recon"
)

func ordersOf(t *testing.T, text string) *recon.Orders {
	t.Helper()
	o, err := recon.ReadOrders(strings.NewReader(text), recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func purchasesOf(t *testing.T, text string) *recon.Purchases {
	t.Helper()
	p, err := recon.ReadPurchases(strings.NewReader(text), "ga4", recon.Reading{})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func one(orders *recon.Orders, p *recon.Purchases) (recon.Destination, string) {
	res := recon.Reconcile(orders, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions())
	text := ""
	for _, f := range res.Findings {
		text += fmt.Sprintf("[%s %s] %s\n", f.Severity, f.Kind, f.Text)
	}
	return res.Destinations[0], text
}

// shop writes n orders of 20.00 goods + 5.00 shipping, one an hour, and what fn makes of each.
func shop(n int, header string, fn func(i int, at time.Time) string) string {
	var b strings.Builder
	b.WriteString(header + "\n")
	at := time.Date(2026, 12, 1, 6, 0, 0, 0, time.FixedZone("", 7*3600))
	for i := range n {
		b.WriteString(fn(i, at.Add(time.Duration(i)*time.Hour)) + "\n")
	}
	return b.String()
}

const zoned = "2006-01-02 15:04:05 -0700"

func plain(n int) string {
	return shop(n, "order_id,created_at,subtotal,total,currency", func(i int, at time.Time) string {
		return fmt.Sprintf("%d,%s,%d.00,%d.00,USD", 7000+i, at.Format(zoned), 20+i, 25+i)
	})
}

func TestTheRightIDColumnIsFound(t *testing.T) {
	shopify := shop(6, "Name,Email,Created at,Total,Id", func(i int, at time.Time) string {
		return fmt.Sprintf("#%d,,%s,25.00,%d", 1001+i, at.Format(zoned), 5890805694672+i)
	})
	for col, first := range map[string]int{"Id": 5890805694672, "Name": 1001} {
		d, text := one(ordersOf(t, shopify), purchasesOf(t, fmt.Sprintf("transaction_id,value\n%d,25\n%d,25\n", first, first+1)))
		if d.IDColumn != col || d.Matched != 2 {
			t.Errorf("%s: column %q, matched %d\n%s", col, d.IDColumn, d.Matched, text)
		}
	}
	// Elsewhere "name" is the customer: two orders of one person stay two, and the name is nowhere.
	o := ordersOf(t, "id,name,date,total\n1,Ann Example,2026-12-01,10\n2,Ann Example,2026-12-02,20\n")
	if len(o.List) != 2 || !slices.Equal(o.IDColumns, []string{"id"}) {
		t.Errorf("%+v", o)
	}
	if _, err := recon.ReadOrders(strings.NewReader("name,date,total\nAnn Example,2026-12-01,10\n"), recon.Reading{}); err == nil || strings.Contains(err.Error(), "Ann") {
		t.Errorf("a column of names is no id: %v", err)
	}
	o, err := recon.ReadOrders(strings.NewReader("ref,id,date,total\nX1,1,2026-12-01,10\nX2,1,2026-12-02,20\n"), recon.Reading{Columns: map[string]string{"id": "ref"}})
	if err != nil || len(o.List) != 2 || o.List[0].RawID != "X1" {
		t.Errorf("a chosen column wins: %+v %v", o, err)
	}
}

func TestNoComparisonPerOrderWithoutIDs(t *testing.T) {
	orders := ordersOf(t, plain(10))
	for name, c := range map[string]struct{ file, says string }{
		"no column":       {"date,value\n20261201,25\n20261201,26\n", "no column with an order id"},
		"most are empty":  {"transaction_id,value\n7000,20\n(not set),21\n,22\n", "2 of 3 purchases"},
		"another number":  {"transaction_id,value\nabc1,20\nabc2,21\nabc3,22\n", "None of the 3 ids"},
		"a total per day": {"date,ecommerce_purchases,purchase_revenue\n20261201,10,245\n", "no column with an order id"},
	} {
		d, text := one(orders, purchasesOf(t, c.file))
		if d.Locked == "" || !strings.Contains(text, c.says) || d.Orders != 0 || d.Missing != 0 || strings.Contains(text, "has no purchase for") {
			t.Errorf("%s: locked %q, %d compared\n%s", name, d.Locked, d.Orders, text)
		}
	}
	// An empty file with an id column is no such case: nothing was recorded.
	if d, _ := one(orders, purchasesOf(t, "transaction_id,value\n")); d.Locked != "" || d.Missing != 10 {
		t.Errorf("%+v", d)
	}
}

func TestRecentOrdersAreNotJudged(t *testing.T) {
	orders := ordersOf(t, plain(100)) // from 1 December 06:00 +07:00
	p := purchasesOf(t, shop(60, "transaction_id,value,timestamp", func(i int, at time.Time) string {
		return fmt.Sprintf("%d,%d,%s", 7000+i, 20+i, at.Format(zoned))
	}))
	p.MadeAt, p.Delay = orders.List[99].Created, 48*time.Hour
	d, text := one(orders, p)
	checkSteps(t, d)
	// The last 48 orders are pending, 8 of them received: neither helps nor hurts the share.
	if d.Pending != 48 || d.Orders != 52 || d.Matched != 52 || strings.Contains(text, "missing") {
		t.Errorf("pending %d, compared %d, received %d\n%s", d.Pending, d.Orders, d.Matched, text)
	}
	if g := groupOf(t, d, "pending"); g.Class != recon.Explained || g.Items[0].Why != "already received" || g.Items[47].Why != "not received yet" {
		t.Errorf("%+v", g)
	}
}

func TestTimeZones(t *testing.T) {
	orders := ordersOf(t, plain(48))
	written := func(layout string, loc *time.Location) *recon.Purchases {
		return purchasesOf(t, shop(48, "transaction_id,value,timestamp", func(i int, at time.Time) string {
			return fmt.Sprintf("%d,%d,%s", 7000+i, 20+i, at.Add(9*time.Second).In(loc).Format(layout))
		}))
	}
	la := time.FixedZone("", -8*3600)
	// With an offset, or in UTC, nothing is wrong. (A time without an offset is read as UTC unless said otherwise.)
	if _, text := one(orders, written(zoned, la)); text != "" {
		t.Errorf("times with an offset: %s", text)
	}
	d, text := one(orders, written("2006-01-02 15:04:05", la))
	if !strings.Contains(text, "8 hours behind") || d.OutsideHits != 0 || d.Matched != 48 {
		t.Errorf("a file in another time zone: %d outside\n%s", d.OutsideHits, text)
	}
	if _, text = one(orders, written("20060102", la)); !strings.Contains(text, "are on another day than their order") {
		t.Errorf("days of another time zone: %s", text)
	}
}

func TestAmounts(t *testing.T) {
	type order struct {
		cur    string
		factor float64
	}
	files := func(n int, of func(i int) order, toolCurrency bool) (*recon.Orders, *recon.Purchases) {
		orders := shop(n, "order_id,created_at,subtotal,shipping,total,currency", func(i int, at time.Time) string {
			return fmt.Sprintf("%d,%s,%d.00,5.00,%d.00,%s", 7000+i, at.Format(zoned), 20+i, 25+i, of(i).cur)
		})
		hits := shop(n, "transaction_id,value,currency", func(i int, _ time.Time) string {
			cur := ""
			if toolCurrency {
				cur = of(i).cur
			}
			return fmt.Sprintf("%d,%.2f,%s", 7000+i, float64(20+i)*of(i).factor, cur)
		})
		return ordersOf(t, orders), purchasesOf(t, hits)
	}
	usd := func(f float64) func(int) order { return func(int) order { return order{"USD", f} } }

	if d, text := one(files(10, usd(1), true)); text != "" || d.Mismatched != 0 {
		t.Errorf("right amounts: %s", text)
	}
	d, text := one(files(10, usd(26100), false))
	if d.Mismatched != 0 || d.ValueUnclear != 10 || !strings.Contains(text, "about 26,100 times") || d.Matched != 10 {
		t.Errorf("a property in another currency: %+v\n%s", d.Mismatched, text)
	}
	if _, text = one(files(10, usd(100), true)); !strings.Contains(text, "about 100 times") {
		t.Errorf("cents: %s", text)
	}
	d, text = one(files(20, func(i int) order { return order{"USD", 1.3 + float64(i%7)} }, true))
	if d.Mismatched != 0 || !strings.Contains(text, "Only 0 of 20 USD orders") {
		t.Errorf("amounts of no known kind: %d wrong\n%s", d.Mismatched, text)
	}
	// Two currencies: the orders of one are converted by the report, and nothing is added up across them.
	orders, hits := files(20, func(i int) order {
		if i%2 == 0 {
			return order{"USD", 1}
		}
		return order{"EUR", 1.17}
	}, false)
	res := recon.Reconcile(orders, map[string]*recon.Purchases{"ga4": hits}, []string{"ga4"}, recon.DefaultOptions())
	d = res.Destinations[0]
	if res.Value.String() != "350.00 EUR and 340.00 USD" || d.ValueUnclear != 10 || d.Mismatched != 0 || len(res.Currencies) != 2 {
		t.Errorf("two currencies: %s, %d unclear, %d wrong", res.Value, d.ValueUnclear, d.Mismatched)
	}
	hits.List = hits.List[:17]
	d, text = one(orders, hits)
	if d.MissingValue.String() != "86.00 EUR and 43.00 USD" || !strings.Contains(text, "86.00 EUR and 43.00 USD") {
		t.Errorf("missing in two currencies: %s\n%s", d.MissingValue, text)
	}
	// Shipping sent along: consistent, but not what Google calls the value.
	with := purchasesOf(t, shop(10, "transaction_id,value", func(i int, _ time.Time) string { return fmt.Sprintf("%d,%d", 7000+i, 25+i) }))
	if d, text = one(ordersOf(t, plain(10)), with); d.Basis != recon.BasisTotal || d.Mismatched != 0 || !strings.Contains(text, "GA4 receives the order total") {
		t.Errorf("%s\n%s", d.Basis, text)
	}
}

// What a GA4 report downloads: a heading, a chart, the table, a row with the total.
func TestDownloadedReport(t *testing.T) {
	file := "# ----------------------------------------\n# Transactions: Transaction ID\n# Property: Demo\n# ----------------------------------------\n#\n# All Users\n" +
		"# Start date: 20261201\n# End date: 20261202\nNth day,7001\n0000,1\n0001,2\n\n" +
		"# All Users\n# Start date: 20261201\n# End date: 20261202\nTransaction ID,Ecommerce purchases,Ecommerce purchase quantity,Purchase revenue\n" +
		",5,5,106\n7000,1,1,20\n7001,2,2,42\n7002,1,1,22\n(not set),1,1,22\n\n# All Users\nCountry,Total users\nVietnam,3\n"
	p := purchasesOf(t, file)
	if len(p.List) != 5 || p.Rows != 4 || p.List[0].Line != 18 || p.List[1].Value != 21 || p.List[4].TxnID != "" {
		t.Fatalf("%+v", p)
	}
	if p.Covers.From.Format(time.DateOnly) != "2026-12-01" || p.Covers.To.Format("2006-01-02 15:04") != "2026-12-02 23:59" {
		t.Errorf("covers %v", p.Covers)
	}
	// 52 orders, the first at 23:00 UTC: the last three are from 3 December and not held against the file.
	d, text := one(ordersOf(t, plain(52)), p)
	if d.NotCompared != 3 || !strings.Contains(text, "does not cover") {
		t.Errorf("not compared %d\n%s", d.NotCompared, text)
	}
}

func TestFilesOfSpreadsheetPrograms(t *testing.T) {
	want := func(o *recon.Orders, err error) {
		t.Helper()
		if err != nil || len(o.List) != 2 || o.List[0].Revenue != 12.5 || o.List[1].RawID != "8" {
			t.Errorf("%+v %v", o, err)
		}
	}
	text := "Order ID;Date;Total\r\n7;2026-12-01;12,50\r\n8;2026-12-02;9,00\r\n"
	want(recon.ReadOrders(strings.NewReader(text), recon.Reading{}))
	tabs := strings.ReplaceAll(text, ";", "\t")
	want(recon.ReadOrders(strings.NewReader(tabs), recon.Reading{}))
	wide := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(tabs)) {
		wide = append(wide, byte(u), byte(u>>8))
	}
	want(recon.ReadOrders(strings.NewReader(string(wide)), recon.Reading{}))
}

func TestProblemsByLine(t *testing.T) {
	_, err := recon.ReadOrders(strings.NewReader("order_id,customer,created_at,total\n1,Ann Example,2026-12-01,10\n5.89081E+12,Ann Example,2026-12-01,11\n3,Ann Example,Ann Example,12\n4,\"Ann\nExample\",2026-12-01,x-y\n5,Ann Example,,9\n"), recon.Reading{})
	var bad *recon.Unreadable
	if !errors.As(err, &bad) || bad.Count != 3 {
		t.Fatalf("%v", err)
	}
	var got []string
	for _, p := range bad.Problems {
		got = append(got, fmt.Sprint(p.Line, " ", p.Column))
		if strings.Contains(p.Text, "Ann") || strings.Contains(p.Text, "Example") {
			t.Errorf("a name in the message: %s", p.Text)
		}
	}
	if !slices.Equal(got, []string{"3 order_id", "4 created_at", "5 total"}) {
		t.Errorf("%v", got)
	}
	if _, err = recon.ReadOrders(strings.NewReader("order_id,created_at,total\n5,,9\n"), recon.Reading{}); err == nil || !strings.Contains(err.Error(), "line 2, column created_at: the order has no date") {
		t.Errorf("%v", err)
	}
}

func TestOrdersOutsideTheWebsite(t *testing.T) {
	file := "Name,Created at,Total,Source,Cancelled at,Payment Method,Financial Status\n#1,2026-12-01,10,web,,card,paid\n#2,2026-12-01,10,pos,,card,paid\n#3,2026-12-01,10,shopify_draft_order,,card,paid\n" +
		"#4,2026-12-01,10,web,2026-12-02,card,paid\n#5,2026-12-01,10,web,,bogus,paid\n"
	d, _ := one(ordersOf(t, file), purchasesOf(t, "transaction_id,value\n1,10\n4,10\n"))
	checkSteps(t, d)
	if d.Orders != 1 || d.Matched != 1 || d.Excluded != 1 || groupOf(t, d, "offsite").Count != 2 || groupOf(t, d, "excluded").Count != 2 {
		t.Errorf("%+v", d)
	}
}

func TestMask(t *testing.T) {
	for id, want := range map[string]string{"#1001": "•••01", "5890805694672": "•••4672", "": "(no id)", "a@b.example": "(an email address)", "7": "•••"} {
		if got := recon.Mask(id); got != want {
			t.Errorf("Mask(%q) = %q, want %q", id, got, want)
		}
	}
}
