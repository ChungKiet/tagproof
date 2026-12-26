// Package recon reconciles real orders against the purchases analytics tools received.
//
// A tracking test proves one journey works; reconciliation measures what real customers' data lost:
// which orders never reached GA4 or Meta, which were received twice, which carried the wrong value,
// and which segments (device, browser, channel, day) lose the most.
package recon

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Order is one real order from the shop or order database.
type Order struct {
	ID       string // normalised (see NormID)
	RawID    string
	Created  time.Time
	Revenue  float64 // the order total: what the customer paid
	Goods    float64 // the subtotal: without shipping and tax
	HasGoods bool
	Currency string
	Device   string
	Browser  string
	Channel  string
	Status   string
}

// Hit is one purchase event a destination received.
type Hit struct {
	Destination string
	TxnID       string // normalised
	RawTxnID    string
	Value       float64
	HasValue    bool
	Currency    string
	Time        time.Time
}

// NormID makes order ids comparable across systems: Shopify exports "#1001", GA4 usually gets "1001".
func NormID(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#")
	return strings.ToLower(strings.TrimSpace(s))
}

func normHeader(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "\ufeff")))
	var b strings.Builder
	under := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			under = false
		} else if !under && b.Len() > 0 {
			b.WriteByte('_')
			under = true
		}
	}
	return strings.TrimRight(b.String(), "_")
}

var orderAliases = map[string][]string{
	"id":       {"order_id", "id", "name", "order", "order_number", "order_name", "transaction_id"},
	"created":  {"created_at", "order_date", "date", "created", "timestamp", "processed_at", "paid_at"},
	"revenue":  {"revenue", "total", "grand_total", "order_total", "total_price", "value", "amount"},
	"goods":    {"subtotal", "subtotal_price", "order_subtotal", "items_total"},
	"currency": {"currency", "currency_code"},
	"device":   {"device", "device_category"},
	"browser":  {"browser"},
	"channel":  {"channel", "default_channel_group", "source_medium", "utm_source", "source"},
	"status":   {"status", "financial_status", "order_status"},
}

var hitAliases = map[string][]string{
	"id":       {"transaction_id", "order_id", "id", "txn_id", "event_id"},
	"value":    {"value", "revenue", "purchase_revenue", "amount", "total"},
	"currency": {"currency", "currency_code"},
	"time":     {"timestamp", "event_time", "time", "date", "created_at"},
	// Rows of the GA4 Data API are totals per transaction id, not single events.
	"count": {"ecommerce_purchases", "transactions"},
}

// columns maps logical fields to column indexes using the first alias present in the header.
// Underscores do not count, so API field names work too: "transactionId" is transaction_id.
func columns(header []string, aliases map[string][]string) map[string]int {
	idx := map[string]int{}
	for i, h := range header {
		idx[strings.ReplaceAll(normHeader(h), "_", "")] = i
	}
	out := map[string]int{}
	for field, names := range aliases {
		for _, n := range names {
			if i, ok := idx[strings.ReplaceAll(n, "_", "")]; ok {
				out[field] = i
				break
			}
		}
	}
	return out
}

func cell(rec []string, cols map[string]int, field string) string {
	i, ok := cols[field]
	if !ok || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

var timeLayouts = []string{
	time.RFC3339Nano, "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05",
	"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "20060102",
}

var reWord = regexp.MustCompile(`\pL{4,}`)

// quoted is a value from a file, for an error message. In a file whose columns are mixed up it may be a customer's name or
// address, and the message goes to logs and alerts: words are left out, except months.
func quoted(s string) string {
	if strings.Contains(s, "@") {
		return "(an email address)"
	}
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40]) + "…"
	}
	return strconv.Quote(reWord.ReplaceAllStringFunc(s, func(w string) string {
		if _, err := time.Parse("January", w); err == nil {
			return w
		}
		return "…"
	}))
}

// ParseTime accepts the formats shop exports and analytics exports use; also Unix seconds/ms/µs.
func ParseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		switch {
		case n > 1e15:
			return time.UnixMicro(n).UTC(), nil
		case n > 1e12:
			return time.UnixMilli(n).UTC(), nil
		case n > 1e9:
			return time.Unix(n, 0).UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognised date %s", quoted(s))
}

// ParseMoney reads "1,234.50", "1.234,50", "$29.00", "29 €". Empty means "no value".
func ParseMoney(s string) (float64, bool, error) {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) || r == '.' || r == ',' || r == '-' {
			b.WriteRune(r)
		}
	}
	t := b.String()
	if t == "" {
		return 0, false, nil
	}
	dot, comma := strings.LastIndex(t, "."), strings.LastIndex(t, ",")
	switch {
	case dot >= 0 && comma >= 0 && comma > dot: // 1.234,50
		t = strings.ReplaceAll(t, ".", "")
		t = strings.Replace(t, ",", ".", 1)
	case dot >= 0 && comma >= 0: // 1,234.50
		t = strings.ReplaceAll(t, ",", "")
	case comma >= 0 && len(t)-comma-1 == 2 && strings.Count(t, ",") == 1: // 29,90
		t = strings.Replace(t, ",", ".", 1)
	default: // 1,234 or plain
		t = strings.ReplaceAll(t, ",", "")
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, false, fmt.Errorf("unrecognised amount %s", quoted(s))
	}
	return v, true, nil
}

// LoadOrders reads an orders CSV. Column names are matched loosely (Shopify, WooCommerce and
// hand-made exports work as they are). Shopify writes one row per line item with the totals only on
// the first row; repeated ids are merged, keeping the first non-empty value of each field.
func LoadOrders(r io.Reader) ([]Order, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("orders: %w", err)
	}
	cols := columns(header, orderAliases)
	for _, f := range []string{"id", "created", "revenue"} {
		if _, ok := cols[f]; !ok {
			return nil, fmt.Errorf("orders: no %s column (accepted names: %s)", f, strings.Join(orderAliases[f], ", "))
		}
	}
	var out []Order
	byID := map[string]int{}
	line := 1
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line++
		if err != nil {
			return nil, fmt.Errorf("orders line %d: %w", line, err)
		}
		raw := cell(rec, cols, "id")
		id := NormID(raw)
		if id == "" {
			continue
		}
		o := Order{ID: id, RawID: raw, Currency: strings.ToUpper(cell(rec, cols, "currency")), Device: cell(rec, cols, "device"),
			Browser: cell(rec, cols, "browser"), Channel: cell(rec, cols, "channel"), Status: strings.ToLower(cell(rec, cols, "status"))}
		if c := cell(rec, cols, "created"); c != "" {
			if o.Created, err = ParseTime(c); err != nil {
				return nil, fmt.Errorf("orders line %d: %w", line, err)
			}
		}
		v, has, err := ParseMoney(cell(rec, cols, "revenue"))
		if err != nil {
			return nil, fmt.Errorf("orders line %d: %w", line, err)
		}
		if o.Goods, o.HasGoods, err = ParseMoney(cell(rec, cols, "goods")); err != nil {
			return nil, fmt.Errorf("orders line %d: %w", line, err)
		}
		if i, seen := byID[id]; seen {
			prev := &out[i]
			if !prev.HasGoods {
				prev.Goods, prev.HasGoods = o.Goods, o.HasGoods
			}
			if prev.Created.IsZero() {
				prev.Created = o.Created
			}
			if prev.Revenue == 0 && has {
				prev.Revenue = v
			}
			for _, p := range [][2]*string{{&prev.Currency, &o.Currency}, {&prev.Device, &o.Device}, {&prev.Browser, &o.Browser}, {&prev.Channel, &o.Channel}, {&prev.Status, &o.Status}} {
				if *p[0] == "" {
					*p[0] = *p[1]
				}
			}
			continue
		}
		o.Revenue = v
		byID[id] = len(out)
		out = append(out, o)
	}
	for _, o := range out {
		if o.Created.IsZero() {
			return nil, fmt.Errorf("orders: order %s has no date", o.RawID)
		}
	}
	return out, nil
}

// LoadHitsCSV reads purchases a destination received, one row per event (duplicates included):
// transaction_id, value, currency, timestamp. With a purchase count (GA4 Data API: ecommercePurchases
// or transactions) a row is a total: 2 purchases become two hits that share the value, and 0 is
// not a purchase (a refund carries the transaction id too).
func LoadHitsCSV(r io.Reader, destination string) ([]Hit, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", destination, err)
	}
	cols := columns(header, hitAliases)
	if _, ok := cols["id"]; !ok {
		return nil, fmt.Errorf("%s: no transaction id column (accepted names: %s)", destination, strings.Join(hitAliases["id"], ", "))
	}
	var out []Hit
	line := 1
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line++
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %w", destination, line, err)
		}
		h := Hit{Destination: destination, RawTxnID: cell(rec, cols, "id"), Currency: strings.ToUpper(cell(rec, cols, "currency"))}
		if h.RawTxnID == "(not set)" {
			h.RawTxnID = ""
		}
		h.TxnID = NormID(h.RawTxnID)
		if h.Value, h.HasValue, err = ParseMoney(cell(rec, cols, "value")); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", destination, line, err)
		}
		if t := cell(rec, cols, "time"); t != "" {
			if h.Time, err = ParseTime(t); err != nil {
				return nil, fmt.Errorf("%s line %d: %w", destination, line, err)
			}
		}
		n := 1
		if c := cell(rec, cols, "count"); c != "" {
			if n, err = strconv.Atoi(c); err != nil || n < 0 || n > 1_000_000 {
				return nil, fmt.Errorf("%s line %d: unrecognised number of purchases %s", destination, line, quoted(c))
			}
		}
		if n > 1 {
			h.Value /= float64(n)
		}
		for range n {
			out = append(out, h)
		}
	}
	return out, nil
}

// ---- GA4 BigQuery export ----

// flexNum decodes numbers BigQuery's JSON export writes as strings ("12") or numbers (12.5).
type flexNum struct {
	V   float64
	Set bool
}

func (f *flexNum) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	f.V, f.Set = v, true
	return nil
}

type ga4Row struct {
	EventDate      string  `json:"event_date"`
	EventTimestamp flexNum `json:"event_timestamp"`
	EventName      string  `json:"event_name"`
	EventParams    []struct {
		Key   string `json:"key"`
		Value struct {
			String *string `json:"string_value"`
			Int    flexNum `json:"int_value"`
			Float  flexNum `json:"float_value"`
			Double flexNum `json:"double_value"`
		} `json:"value"`
	} `json:"event_params"`
	Ecommerce *struct {
		TransactionID   *string `json:"transaction_id"`
		PurchaseRevenue flexNum `json:"purchase_revenue"`
	} `json:"ecommerce"`
}

func (r *ga4Row) param(key string) (string, flexNum) {
	for _, p := range r.EventParams {
		if p.Key != key {
			continue
		}
		v := p.Value
		switch {
		case v.String != nil:
			return *v.String, flexNum{}
		case v.Double.Set:
			return "", v.Double
		case v.Float.Set:
			return "", v.Float
		case v.Int.Set:
			return "", v.Int
		}
	}
	return "", flexNum{}
}

// DailyCounts is events per day: counts[event]["2006-01-02"].
type DailyCounts map[string]map[string]float64

func (d DailyCounts) Add(event, day string, n float64) {
	if d[event] == nil {
		d[event] = map[string]float64{}
	}
	d[event][day] += n
}

// Span is the first and last day with any event other than except: the days a file covers, whatever happened to except.
func (d DailyCounts) Span(except string) (first, last string, ok bool) {
	for event, days := range d {
		if event == except {
			continue
		}
		for day := range days {
			if first == "" || day < first {
				first = day
			}
			last = max(last, day)
		}
	}
	return first, last, first != ""
}

// LoadGA4Export reads the GA4 BigQuery export as newline-delimited JSON
// (`bq extract --destination_format NEWLINE_DELIMITED_JSON`, or a query result saved as JSONL).
// It returns the purchases and the daily count of every event in the file.
func LoadGA4Export(r io.Reader) ([]Hit, DailyCounts, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	var hits []Hit
	daily := DailyCounts{}
	line := 0
	for sc.Scan() {
		line++
		b := strings.TrimSpace(sc.Text())
		if b == "" {
			continue
		}
		var row ga4Row
		if err := json.Unmarshal([]byte(b), &row); err != nil {
			return nil, nil, fmt.Errorf("ga4 export line %d: %w", line, err)
		}
		var ts time.Time
		if row.EventTimestamp.Set {
			ts = time.UnixMicro(int64(row.EventTimestamp.V)).UTC()
		}
		day := ""
		if t, err := time.Parse("20060102", row.EventDate); err == nil {
			day = t.Format(time.DateOnly)
		} else if !ts.IsZero() {
			day = ts.Format(time.DateOnly)
		}
		if day != "" && row.EventName != "" {
			daily.Add(row.EventName, day, 1)
		}
		if row.EventName != "purchase" {
			continue
		}
		h := Hit{Destination: "ga4", Time: ts}
		if row.Ecommerce != nil && row.Ecommerce.TransactionID != nil && *row.Ecommerce.TransactionID != "" && *row.Ecommerce.TransactionID != "(not set)" {
			h.RawTxnID = *row.Ecommerce.TransactionID
		} else {
			h.RawTxnID, _ = row.param("transaction_id")
		}
		h.TxnID = NormID(h.RawTxnID)
		if row.Ecommerce != nil && row.Ecommerce.PurchaseRevenue.Set {
			h.Value, h.HasValue = row.Ecommerce.PurchaseRevenue.V, true
		} else if s, n := row.param("value"); n.Set {
			h.Value, h.HasValue = n.V, true
		} else if s != "" {
			h.Value, h.HasValue, _ = ParseMoney(s)
		}
		h.Currency, _ = row.param("currency")
		h.Currency = strings.ToUpper(h.Currency)
		hits = append(hits, h)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	return hits, daily, nil
}

// LoadDailyCSV reads daily event counts: date, event, count (e.g. a GA4 Data API or Explore export).
func LoadDailyCSV(r io.Reader) (DailyCounts, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("daily counts: %w", err)
	}
	cols := columns(header, map[string][]string{
		"date": {"date", "day", "event_date"}, "event": {"event", "event_name"}, "count": {"count", "event_count", "events", "value"},
	})
	for _, f := range []string{"date", "event", "count"} {
		if _, ok := cols[f]; !ok {
			return nil, fmt.Errorf("daily counts: no %s column", f)
		}
	}
	out := DailyCounts{}
	line := 1
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line++
		if err != nil {
			return nil, err
		}
		t, err := ParseTime(cell(rec, cols, "date"))
		if err != nil {
			return nil, fmt.Errorf("daily counts line %d: %w", line, err)
		}
		n, _, err := ParseMoney(cell(rec, cols, "count"))
		if err != nil {
			return nil, fmt.Errorf("daily counts line %d: %w", line, err)
		}
		out.Add(cell(rec, cols, "event"), t.Format(time.DateOnly), n)
	}
	return out, nil
}
