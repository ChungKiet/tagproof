package recon

import (
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Order is one real order from the shop or order database.
type Order struct {
	ID        string // normalised (see NormID)
	RawID     string
	OtherIDs  []string // of the other id columns, as written; aligned with Orders.IDColumns[1:]
	Line      int      // where the order starts in its file
	Created   time.Time
	Precision Precision // of Created
	Revenue   float64   // the order total: what the customer paid
	Goods     float64   // the subtotal: without shipping and tax
	HasGoods  bool
	Tax       float64
	Shipping  float64
	Refunded  float64
	Currency  string
	Device    string
	Browser   string
	Channel   string
	Source    string // where it was placed: web, pos, ...
	Status    string

	Cancelled  bool   // the file has the time of a cancellation, whatever the status says
	Test       bool   // paid with the test gateway of the shop
	AmountNote string // why the file leaves the amount open; empty: it does not
	AltStatus  string // what another line of the order says
}

// Orders is an orders file.
type Orders struct {
	List      []Order
	Lines     int            // rows below the header
	NoID      []int          // lines of rows without an order id
	IDColumns []string       // columns that hold an order id; Order.ID is from the first
	Columns   map[string]int // which column each field was read from
	Header    []string
	NoZone    bool  // times are written without a time zone
	Covers    Span  // what was loaded from the shop itself; zero: a file, which says nothing about its period
	Gaps      []Gap // times inside that period which were not loaded
	idCols    []int
}

var orderAliases = map[string][]string{
	"id":        {"order_id", "id", "name", "order", "order_number", "order_name", "transaction_id"},
	"created":   {"created_at", "order_date", "date", "created", "timestamp", "processed_at", "paid_at"},
	"revenue":   {"revenue", "total", "grand_total", "order_total", "total_price", "value", "amount"},
	"goods":     {"subtotal", "subtotal_price", "order_subtotal", "items_total"},
	"tax":       {"taxes", "tax", "total_tax", "order_tax"},
	"shipping":  {"shipping", "shipping_total", "order_shipping", "shipping_amount"},
	"refunded":  {"refunded_amount", "refund_amount", "total_refunded", "order_refund"},
	"currency":  {"currency", "currency_code"},
	"device":    {"device", "device_category"},
	"browser":   {"browser"},
	"channel":   {"channel", "default_channel_group", "source_medium", "utm_source", "source"},
	"source":    {"source", "source_name", "sales_channel"},
	"status":    {"status", "financial_status", "order_status"},
	"cancelled": {"cancelled_at", "canceled_at"},
	"payment":   {"payment_method", "gateway"},
}

// OrderFields are the fields an orders file needs, then the ones that make the answer better.
var OrderFields = []string{"id", "created", "revenue", "goods", "tax", "shipping", "refunded", "currency", "status", "cancelled", "source", "channel", "device", "browser", "payment"}

var (
	reCode      = regexp.MustCompile(`^#?[\pL\d][\pL\d._/#-]*$`)
	reShortened = regexp.MustCompile(`^\d([.,]\d+)?E\+\d+$`)
)

// orderNumber says whether s looks like an order number rather than, say, the name of a customer.
func orderNumber(s string) bool { return reCode.MatchString(s) && strings.ContainsAny(s, "0123456789") }

func missingColumn(file, field string, aliases map[string][]string) error {
	return fmt.Errorf("%s: no %s column (accepted names: %s)", file, field, strings.Join(aliases[field], ", "))
}

// ReadOrders reads an orders file. Column names are matched loosely (Shopify, WooCommerce and hand-made exports work as
// they are). Lines with one id are one order: Shopify writes a line per product and the totals on the first one only.
func ReadOrders(r io.Reader, how Reading) (*Orders, error) {
	needed := []string{"id", "created", "revenue"}
	first := map[string]int{}
	t, err := openTable(r, func(h []string) bool {
		cols := columnsOf(h, orderAliases, how.Columns)
		if len(cols) > len(first) {
			first = cols
		}
		return has(cols, needed...)
	})
	if errors.Is(err, errNoHeader) {
		for _, f := range needed {
			if _, ok := first[f]; !ok {
				if name := how.Columns[f]; name != "" {
					return nil, fmt.Errorf("orders: the column %q is not in the file", name)
				}
				return nil, missingColumn("orders", f, orderAliases)
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("orders: %w", err)
	}
	if err := chosenThere("orders", t.Header, how.Columns); err != nil {
		return nil, err
	}
	cols := columnsOf(t.Header, orderAliases, how.Columns)
	out := &Orders{Header: t.Header, Columns: cols}

	// Rows are kept until it is clear which columns hold order numbers: "Name" is one in Shopify, elsewhere a customer.
	ids := idColumns(t.Header, how.Columns["id"], cols["id"])
	bad := &Unreadable{File: "orders"}
	type row struct {
		rec  []string
		line int
	}
	var ahead []row
	var end error
	for len(ahead) < 500 && end == nil {
		rec, line, err := t.next()
		if err != nil {
			end = err
			if line > 0 {
				bad.add(line, "", "%v", err)
			}
			break
		}
		ahead = append(ahead, row{rec, line})
	}
	ids = slices.DeleteFunc(ids, func(c int) bool {
		if normHeader(t.Header[c]) != "name" || how.Columns["id"] != "" {
			return false
		}
		return slices.ContainsFunc(ahead, func(x row) bool {
			v := at(x.rec, c)
			return v != "" && !orderNumber(v) && !reShortened.MatchString(v) && !isTotal(x.rec)
		})
	})
	if len(ids) == 0 {
		if len(ahead) == 0 && bad.Count == 0 {
			ids = []int{cols["id"]}
		} else if bad.Count == 0 {
			return nil, fmt.Errorf("orders: the column %s does not hold order numbers", quoted(t.Header[cols["id"]]))
		} else {
			return nil, bad
		}
	}
	// The number of an order is taken from the column that is filled in most often.
	filled := map[int]int{}
	for _, x := range ahead {
		for _, c := range ids {
			if at(x.rec, c) != "" {
				filled[c]++
			}
		}
	}
	slices.SortStableFunc(ids, func(a, b int) int { return filled[b] - filled[a] })
	cols["id"], out.idCols = ids[0], ids
	for _, c := range ids {
		out.IDColumns = append(out.IDColumns, cleanHeader(t.Header[c]))
	}

	byID := map[string]int{} // column + id
	key := func(col int, id string) string { return fmt.Sprintf("%d\x00%s", col, id) }
	for n := 0; ; n++ {
		var rec []string
		var line int
		if n < len(ahead) {
			rec, line = ahead[n].rec, ahead[n].line
		} else if end != nil {
			break
		} else if rec, line, err = t.next(); err != nil {
			if line > 0 {
				bad.add(line, "", "%v", err)
			}
			break
		}
		if blank(rec) {
			continue
		}
		o := Order{Line: line, Currency: strings.ToUpper(cell(rec, cols, "currency")), Device: cell(rec, cols, "device"), Browser: cell(rec, cols, "browser"),
			Channel: cell(rec, cols, "channel"), Source: strings.ToLower(cell(rec, cols, "source")), Status: strings.ToLower(cell(rec, cols, "status")),
			Cancelled: cell(rec, cols, "cancelled") != "", Test: strings.Contains(strings.ToLower(cell(rec, cols, "payment")), "bogus")}
		found, hasID := -1, false
		for i, c := range ids {
			v := at(rec, c)
			if reShortened.MatchString(v) {
				bad.add(line, t.Header[c], "a spreadsheet program shortened the id to %s; export the file again and do not save it from there", v)
			}
			if i == 0 {
				o.RawID, o.ID = v, NormID(v)
			} else {
				o.OtherIDs = append(o.OtherIDs, v)
			}
			if v != "" {
				hasID = true
				if k, ok := byID[key(c, v)]; ok && found < 0 {
					found = k
				}
			}
		}
		if !hasID && isTotal(rec) {
			continue
		}
		out.Lines++
		if !hasID {
			out.NoID = append(out.NoID, line)
			continue
		}
		if c := cell(rec, cols, "created"); c != "" {
			var p Precision
			if o.Created, p, err = ParseTime(c, how.Zone); err != nil {
				bad.add(line, t.Header[cols["created"]], "%v", err)
			}
			o.Precision, out.NoZone = p, out.NoZone || p != Exact
		}
		money := func(field string) (float64, bool) {
			v, has, err := ParseMoney(cell(rec, cols, field))
			if err != nil {
				bad.add(line, t.Header[cols[field]], "%v", err)
			}
			return v, has
		}
		total, hasTotal := money("revenue")
		o.Revenue = total
		o.Goods, o.HasGoods = money("goods")
		o.Tax, _ = money("tax")
		o.Shipping, _ = money("shipping")
		o.Refunded, _ = money("refunded")
		if found < 0 {
			if !hasTotal {
				o.AmountNote = noTotal
			}
			found = len(out.List)
			out.List = append(out.List, o)
		} else {
			out.List[found].merge(o, hasTotal)
		}
		for _, c := range ids {
			if v := at(rec, c); v != "" {
				if _, ok := byID[key(c, v)]; !ok {
					byID[key(c, v)] = found
				}
			}
		}
	}
	for _, o := range out.List {
		if o.Created.IsZero() && bad.Count == 0 {
			bad.add(o.Line, t.Header[cols["created"]], "the order has no date")
		}
	}
	if err := bad.err(); err != nil {
		return nil, err
	}
	return out, nil
}

const noTotal = "the file gives no total for it"

// merge adds what another line says about the order. The first line wins; what contradicts it is noted.
func (o *Order) merge(x Order, hasTotal bool) {
	differ := func(a, b float64) bool { return math.Abs(a-b) > 0.005 }
	if hasTotal {
		if o.AmountNote == noTotal {
			o.Revenue, o.AmountNote = x.Revenue, ""
		} else if differ(o.Revenue, x.Revenue) {
			o.AmountNote = "its lines give different totals"
		}
	}
	if x.HasGoods {
		if !o.HasGoods {
			o.Goods, o.HasGoods = x.Goods, true
		} else if differ(o.Goods, x.Goods) && o.AmountNote == "" {
			o.AmountNote = "its lines give different subtotals"
		}
	}
	if o.Currency != "" && x.Currency != "" && o.Currency != x.Currency {
		o.AmountNote = "its lines give different currencies"
	}
	if x.Status != "" && o.Status != "" && x.Status != o.Status {
		o.AltStatus = x.Status
	}
	if o.Created.IsZero() {
		o.Created, o.Precision = x.Created, x.Precision
	}
	for _, p := range [][2]*float64{{&o.Tax, &x.Tax}, {&o.Shipping, &x.Shipping}, {&o.Refunded, &x.Refunded}} {
		if *p[0] == 0 {
			*p[0] = *p[1]
		}
	}
	for _, p := range [][2]*string{{&o.Currency, &x.Currency}, {&o.Device, &x.Device}, {&o.Browser, &x.Browser}, {&o.Channel, &x.Channel}, {&o.Source, &x.Source}, {&o.Status, &x.Status}} {
		if *p[0] == "" {
			*p[0] = *p[1]
		}
	}
	if o.RawID == "" {
		o.RawID, o.ID = x.RawID, x.ID
	}
	for i := range o.OtherIDs {
		if o.OtherIDs[i] == "" {
			o.OtherIDs[i] = x.OtherIDs[i]
		}
	}
	o.Cancelled, o.Test = o.Cancelled || x.Cancelled, o.Test || x.Test
}

// idColumns lists the columns that may hold the order id, the chosen or best named one first.
func idColumns(header []string, chosen string, main int) []int {
	out := []int{main}
	if chosen != "" {
		return out
	}
	for _, a := range orderAliases["id"] {
		for i, h := range header {
			if !slices.Contains(out, i) && strings.ReplaceAll(normHeader(h), "_", "") == strings.ReplaceAll(a, "_", "") {
				out = append(out, i)
			}
		}
	}
	return out
}

func at(rec []string, i int) string {
	if i < 0 || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}
