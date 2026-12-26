package recon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/recon"
)

func pagesOf(t *testing.T, pattern string) (pages [][]byte) {
	t.Helper()
	files, _ := filepath.Glob("testdata/" + pattern)
	slices.Sort(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, b)
	}
	if len(pages) == 0 {
		t.Fatal("no pages at", pattern)
	}
	return pages
}

func fromAPI(t *testing.T, folder, from, to string) (*recon.Orders, *recon.Purchases) {
	t.Helper()
	orders, err := recon.FromShopify(pagesOf(t, folder+"/api/shopify-*.json"), time.FixedZone("", 7*3600))
	if err != nil {
		t.Fatal(err)
	}
	ga4, err := recon.FromGA4(pagesOf(t, folder+"/api/ga4-*.json"), from, to)
	if err != nil {
		t.Fatal(err)
	}
	return orders, ga4
}

// What an order and a purchase mean, without where they were read from.
func canon(o *recon.Orders, p *recon.Purchases, column string) (out []string) {
	for _, x := range o.List {
		id := x.RawID
		if i := slices.Index(o.IDColumns, column); i > 0 {
			id = x.OtherIDs[i-1]
		}
		out = append(out, fmt.Sprintf("order %s %s %.2f %v %.2f %.2f %s %s cancelled=%v test=%v note=%q", id, x.Created.UTC().Format(time.RFC3339),
			x.Revenue, x.HasGoods, x.Goods, x.Refunded, x.Currency, x.Status, x.Cancelled, x.Test, x.AmountNote))
	}
	for _, h := range p.List {
		id := h.RawTxnID
		if id == "(not set)" {
			id = ""
		}
		out = append(out, fmt.Sprintf("purchase %s %s %.2f %v %s", id, h.Time.UTC().Truncate(time.Minute).Format(time.RFC3339), h.Value, h.HasValue, h.Currency))
	}
	slices.Sort(out)
	return out
}

// result is what a reader gets, without lines and seconds.
func result(t *testing.T, o *recon.Orders, p *recon.Purchases) string {
	t.Helper()
	res := recon.Reconcile(o, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions())
	d := &res.Destinations[0]
	checkSteps(t, *d)
	d.IDColumn = ""
	for i := range d.Groups {
		for k := range d.Groups[i].Items {
			it := &d.Groups[i].Items[k]
			it.Line, it.ToolLine = 0, 0
		}
		slices.SortFunc(d.Groups[i].Items, func(a, b recon.Item) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	}
	b, err := json.MarshalIndent(res, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return clock.ReplaceAllString(string(b), `$1"`)
}

// Without a file there are no lines, so the time of day is told as well.
var clock = regexp.MustCompile(`("day": "\d{4}-\d\d-\d\d) \d\d:\d\d"`)

func TestSameTransactionsFromFilesAndInterfaces(t *testing.T) {
	for _, c := range []struct{ folder, column, from, to string }{
		{"orders110", "Id", "2026-12-01", "2026-12-20"},
		{"orders110", "Name", "2026-12-01", "2026-12-20"},
		{"ambiguous", "Name", "2026-12-10", "2026-12-11"},
	} {
		fo, tools := read(t, c.folder, "ga4")
		fp := tools["ga4"]
		ao, ap := fromAPI(t, c.folder, c.from, c.to)
		column := c.column
		if c.folder == "ambiguous" {
			fo.IDColumns = []string{"Name"} // the file has one number per order
		}
		was, is := canon(fo, fp, column), canon(ao, ap, column)
		if !reflect.DeepEqual(was, is) {
			for i := range was {
				if i >= len(is) || was[i] != is[i] {
					t.Fatalf("%s: the file says\n%s\nthe interface\n%s", c.folder, was[i], is[min(i, len(is)-1)])
				}
			}
			t.Fatalf("%s: %d and %d records", c.folder, len(was), len(is))
		}
		if a, b := result(t, fo, fp), result(t, ao, ap); a != b {
			la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
			for i := range la {
				if i >= len(lb) || la[i] != lb[i] {
					t.Fatalf("%s: results differ from line %d:\n%s\n---\n%s", c.folder, i, strings.Join(la[max(0, i-6):min(len(la), i+3)], "\n"), strings.Join(lb[max(0, i-6):min(len(lb), i+3)], "\n"))
				}
			}
		}
	}
	// What is ambiguous stays so, whichever way it came.
	o, p := fromAPI(t, "ambiguous", "2026-12-10", "2026-12-11")
	d := recon.Reconcile(o, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions()).Destinations[0]
	if d.IDColumn != "Name" || d.Undecided != 3 || groupOf(t, d, "undecided_hits").Count != 2 || d.NoID != 1 || d.Orphans != 1 {
		t.Fatalf("undecided %d, purchases %d, without id %d, unknown %d (%s)", d.Undecided, groupOf(t, d, "undecided_hits").Count, d.NoID, d.Orphans, d.IDColumn)
	}
}

// Whatever leaves the data incomplete is an error, or said. Nothing incomplete is taken for all.
func TestIncompleteAnswers(t *testing.T) {
	shop := pagesOf(t, "orders110/api/shopify-*.json")
	ga := pagesOf(t, "orders110/api/ga4-*.json")
	change := func(b []byte, from, to string) []byte {
		if !strings.Contains(string(b), from) {
			t.Fatalf("no %q in the answer", from)
		}
		return []byte(strings.Replace(string(b), from, to, 1))
	}
	for name, pages := range map[string][][]byte{
		"the last page is missing":     shop[:1],
		"no pages":                     nil,
		"comes after the last one":     {shop[1], shop[0]},
		"Access denied":                {[]byte(`{"errors":[{"message":"Access denied for orders field.","extensions":{"code":"ACCESS_DENIED"}}],"data":{"orders":null}}`)},
		"THROTTLED":                    {shop[0], []byte(`{"errors":[{"message":"Throttled","extensions":{"code":"THROTTLED"}}]}`)},
		"no orders field":              {[]byte(`{"data":{}}`)},
		"without id, name or total":    {change(shop[0], `"legacyResourceId": "`, `"x": "`), shop[1]},
		"unrecognised amount":          {change(shop[0], `"amount": "`, `"amount": "abc", "y": "`), shop[1]},
		"does not lead on":             {change(shop[0], `"cursor-1"`, `""`), shop[1]},
		"unexpected end of JSON input": {shop[0][:200]},
	} {
		if _, err := recon.FromShopify(pages, nil); err == nil || !strings.Contains(err.Error(), strings.Replace(name, "no pages", "last page is missing", 1)) && name != "unrecognised amount" {
			t.Errorf("shopify, %s: %v", name, err)
		}
	}
	twice, err := recon.FromShopify([][]byte{change(shop[0], `"hasNextPage": true`, `"hasNextPage": true`), change(shop[1], `"nodes": [`, `"nodes": [`+firstNode(t, shop[0])+`,`)}, nil)
	if err != nil || len(twice.List) != 110 {
		t.Errorf("an order that is on two pages: %v", err)
	}
	for want, pages := range map[string][][]byte{
		"of 102 rows were read":       nil,
		"were put together":           {change(ga[0], `"metadata": {`, `"metadata": {"dataLossFromOtherRow": true,`), ga[1]},
		"was cut off":                 {change(ga[0], `"metadata": {`, `"metadata": {"dataTruncationReasons": [{}],`), ga[1]},
		"PERMISSION_DENIED":           {[]byte(`{"error":{"code":403,"status":"PERMISSION_DENIED","message":"User does not have sufficient permissions for this property."}}`)},
		"does not name the time zone": {change(ga[0], `"Asia/Ho_Chi_Minh"`, `""`), ga[1]},
		"has no ecommercePurchases":   {change(ga[0], `"name": "ecommercePurchases"`, `"name": "eventCount"`), ga[1]},
		"changed while":               {ga[0], change(ga[1], `"rowCount": 1`, `"rowCount": 9`)},
	} {
		if pages == nil {
			pages, want = ga[:1], "rows were read"
		}
		if _, err := recon.FromGA4(pages, "2026-12-01", "2026-12-20"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ga4, %s: %v", want, err)
		}
	}
	// Withheld rows: what is missing is not clear, and no reason for an alarm.
	p, err := recon.FromGA4([][]byte{change(ga[0], `"metadata": {`, `"metadata": {"subjectToThresholding": true,`), ga[1]}, "2026-12-01", "2026-12-20")
	if err != nil {
		t.Fatal(err)
	}
	o, _ := fromAPI(t, "orders110", "2026-12-01", "2026-12-20")
	res := recon.Reconcile(o, map[string]*recon.Purchases{"ga4": p}, []string{"ga4"}, recon.DefaultOptions())
	if g := groupOf(t, res.Destinations[0], "missing"); g.Count != 8 || g.Class != recon.Unclear || !strings.Contains(g.Why, "withholds") {
		t.Errorf("withheld rows: %+v", g)
	}
	// No purchase in a report that did answer: every order is missing, and that is told.
	empty, err := recon.FromGA4([][]byte{[]byte(`{"metadata":{"currencyCode":"USD","timeZone":"Asia/Ho_Chi_Minh"}}`)}, "2026-12-01", "2026-12-20")
	if err != nil {
		t.Fatal(err)
	}
	if d := recon.Reconcile(o, map[string]*recon.Purchases{"ga4": empty}, []string{"ga4"}, recon.DefaultOptions()).Destinations[0]; d.Missing != 100 {
		t.Errorf("an empty report: %d missing", d.Missing)
	}
}

func firstNode(t *testing.T, page []byte) string {
	var a struct {
		Data struct {
			Orders struct{ Nodes []json.RawMessage }
		}
	}
	if err := json.Unmarshal(page, &a); err != nil {
		t.Fatal(err)
	}
	return string(a.Data.Orders.Nodes[0])
}
