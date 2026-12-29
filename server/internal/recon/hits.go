package recon

import (
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Hit is one purchase event a destination received.
type Hit struct {
	Destination string
	TxnID       string // normalised
	RawTxnID    string
	Line        int
	Value       float64
	HasValue    bool
	Currency    string
	Time        time.Time
	Precision   Precision // of Time
}

// Purchases is a file with the purchases a tool recorded.
type Purchases struct {
	List    []Hit
	Rows    int
	Columns map[string]int
	Header  []string
	NoIDs   bool  // the file has no column for the order id
	NoZone  bool  // times are written without a time zone
	Covers  Span  // what the file says about its period; zero: nothing
	Gaps    []Gap // times inside that period from which it holds nothing at all
	// Incomplete says why rows may be missing although the tool answered, such as "GA4 withholds small numbers".
	Incomplete string
	// MadeAt is when the file was exported, and Delay how long the tool may work on a purchase before it shows. Orders
	// from that time are not judged. A zero MadeAt: not known, all are.
	MadeAt time.Time
	Delay  time.Duration
	// Waiting are times whose purchases the tool may still have been working on when they were loaded from it.
	Waiting []Span
	Loaded  bool // from the tool itself, day by day, and not from a file
}

func (p *Purchases) tooRecent(o *Order) bool {
	return !p.MadeAt.IsZero() && o.Created.After(p.MadeAt.Add(-p.Delay)) || slices.ContainsFunc(p.Waiting, func(s Span) bool { return s.has(o.Created) })
}

// How long tools may take, see docs/reconciliation-data.md.
const (
	ReportDelay = 48 * time.Hour
	ExportDelay = 72 * time.Hour // GA4 BigQuery export
)

// reportRows is the most rows GA4 writes into the CSV of a report, see docs/reconciliation-data.md.
const reportRows = 100_000

// Span is the time a file covers.
type Span struct{ From, To time.Time }

// Gap is a time without any data.
type Gap struct {
	Span
	Why string // it was not loaded; empty: nobody knows whether the tool or the export stopped
}

func (s Span) known() bool { return !s.From.IsZero() && !s.To.IsZero() }

// has includes the first moment and not the last.
func (s Span) has(t time.Time) bool { return !t.Before(s.From) && t.Before(s.To) }

var hitAliases = map[string][]string{
	// GA4 writes its reports in the language of the person who downloads them; the last names are the Vietnamese ones.
	"id":       {"transaction_id", "order_id", "id", "txn_id", "event_id", "id_giao_dịch"},
	"value":    {"value", "revenue", "purchase_revenue", "gross_purchase_revenue", "amount", "total", "doanh_thu_từ_giao_dịch_mua_hàng"},
	"currency": {"currency", "currency_code"},
	"time":     {"timestamp", "event_time", "time", "date", "created_at"},
	// Rows of the GA4 Data API are totals per transaction id, not single events.
	"count": {"ecommerce_purchases", "transactions", "giao_dịch_mua_hàng_thương_mại_điện_tử"},
}

// HitFields are the fields of a file with purchases, the needed one first.
var HitFields = []string{"id", "value", "currency", "time", "count"}

var (
	reHeadingDate = regexp.MustCompile(`(?i)^#\s*(start|end) date:\s*(\d{8})`)
	reLabelled    = regexp.MustCompile(`^#[^:]*:\s*(\d{8})$`)
)

// headingDates are the first and last day the heading of a GA4 report names, as 20261231; empty: it does not. In a
// language other than English they are two days in order on two lines below each other.
func headingDates(heading []string) (from, to string) {
	last := ""
	for _, h := range heading {
		if m := reHeadingDate.FindStringSubmatch(h); m != nil {
			if strings.EqualFold(m[1], "start") {
				from = m[2]
			} else {
				to = m[2]
			}
			last = ""
			continue
		}
		day := ""
		if m := reLabelled.FindStringSubmatch(h); m != nil {
			if _, err := time.Parse("20060102", m[1]); err == nil {
				day = m[1]
			}
		}
		if last != "" && day >= last {
			from, to, day = last, day, ""
		}
		last = day
	}
	return from, to
}

// ReadPurchases reads the purchases a destination received, one row per event (duplicates included): transaction_id,
// value, currency, timestamp. With a purchase count (GA4 reports and Data API: ecommercePurchases or transactions) a row
// is a total: 2 purchases become two hits that share the value, and 0 is not a purchase (a refund carries the
// transaction id too). A file without ids is read as well: it cannot be compared per order, and that is said.
func ReadPurchases(r io.Reader, destination string, how Reading) (*Purchases, error) {
	cols := func(h []string) map[string]int { return columnsOf(h, hitAliases, how.Columns) }
	t, err := openTable(r,
		func(h []string) bool { return has(cols(h), "id") && (len(h) == 1 || len(cols(h)) > 1) },
		func(h []string) bool { return has(cols(h), "id") },
		func(h []string) bool { c := cols(h); return has(c, "time") && (has(c, "value") || has(c, "count")) })
	if errors.Is(err, errNoHeader) {
		if name := how.Columns["id"]; name != "" {
			return nil, fmt.Errorf("%s: the column %q is not in the file", destination, name)
		}
		return nil, missingColumn(destination, "transaction id", map[string][]string{"transaction id": hitAliases["id"]})
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", destination, err)
	}
	if err := chosenThere(destination, t.Header, how.Columns); err != nil {
		return nil, err
	}
	c := cols(t.Header)
	out := &Purchases{Header: t.Header, Columns: c, NoIDs: !has(c, "id")}
	zone := how.Zone
	if zone == nil {
		zone = time.UTC
	}
	from, to := headingDates(t.Heading)
	if d, err := time.ParseInLocation("20060102", from, zone); err == nil {
		out.Covers.From = d
	}
	if d, err := time.ParseInLocation("20060102", to, zone); err == nil {
		out.Covers.To = d.AddDate(0, 0, 1).Add(-time.Nanosecond)
	}
	bad := &Unreadable{File: destination}
	for {
		rec, line, err := t.next()
		if err != nil {
			if line > 0 {
				bad.add(line, "", "%v", err)
			}
			break
		}
		if blank(rec) {
			continue
		}
		h := Hit{Destination: destination, RawTxnID: cell(rec, c, "id"), Line: line, Currency: strings.ToUpper(cell(rec, c, "currency"))}
		if strings.EqualFold(h.RawTxnID, "(not set)") {
			h.RawTxnID = ""
		} else if (h.RawTxnID == "" || out.NoIDs) && isTotal(rec) {
			continue
		}
		if strings.EqualFold(h.RawTxnID, "(other)") {
			bad.add(line, t.Header[c["id"]], "GA4 put purchases together under (other), so their ids are missing; export a shorter period")
		}
		if reShortened.MatchString(h.RawTxnID) {
			bad.add(line, t.Header[c["id"]], "a spreadsheet program shortened the id to %s; export the file again and do not save it from there", h.RawTxnID)
		}
		out.Rows++
		h.TxnID = NormID(h.RawTxnID)
		if h.Value, h.HasValue, err = ParseMoney(cell(rec, c, "value")); err != nil {
			bad.add(line, t.Header[c["value"]], "%v", err)
		}
		if v := cell(rec, c, "time"); v != "" {
			if h.Time, h.Precision, err = ParseTime(v, how.Zone); err != nil {
				bad.add(line, t.Header[c["time"]], "%v", err)
			}
			out.NoZone = out.NoZone || h.Precision != Exact
		}
		n := 1
		if v := cell(rec, c, "count"); v != "" {
			f, has, err := ParseMoney(v)
			if err != nil || !has || f < 0 || f > 1_000_000 || f != math.Trunc(f) {
				bad.add(line, t.Header[c["count"]], "unrecognised number of purchases %s", quoted(v))
				continue
			}
			n = int(f)
		}
		if n > 1 {
			h.Value /= float64(n)
		}
		for range n {
			out.List = append(out.List, h)
		}
	}
	if _, totals := c["count"]; totals && out.Rows == reportRows {
		return nil, fmt.Errorf("%s: the file has exactly %d rows, the most GA4 puts into one; the rest is cut off, export a shorter period", destination, reportRows)
	}
	out.dropTotalRow()
	if err := bad.err(); err != nil {
		return nil, err
	}
	return out, nil
}

// dropTotalRow leaves out a first row without an id that holds the sum of all others: GA4 writes the total of a report
// there, without a word that it is one.
func (p *Purchases) dropTotalRow() {
	if p.NoIDs || len(p.List) < 4 || p.List[0].RawTxnID != "" {
		return
	}
	line, own, rest := p.List[0].Line, 0, 0
	var ownValue, restValue float64
	for _, h := range p.List {
		if h.Line == line {
			own++
			ownValue += h.Value
		} else {
			rest++
			restValue += h.Value
		}
	}
	if own == rest && math.Abs(ownValue-restValue) < 0.01*math.Max(1, math.Abs(restValue)) {
		p.List = p.List[own:]
		p.Rows--
	}
}

func intID(n flexNum) string {
	if !n.Set || n.V != math.Trunc(n.V) {
		return ""
	}
	return strconv.FormatInt(int64(n.V), 10)
}
