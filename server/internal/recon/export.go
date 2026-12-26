package recon

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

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

// LoadGA4Export reads the GA4 BigQuery export as newline-delimited JSON
// (`bq extract --destination_format NEWLINE_DELIMITED_JSON`, or a query result saved as JSONL).
// It returns the purchases and the daily count of every event in the file. The other events tell which time the file
// covers, whatever happened to the purchases.
func LoadGA4Export(r io.Reader) (*Purchases, DailyCounts, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	out := &Purchases{}
	daily := DailyCounts{}
	byDay := map[string]Span{} // the first and last event of each day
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
		if day != "" && !ts.IsZero() {
			s := byDay[day]
			if s.From.IsZero() || ts.Before(s.From) {
				s.From = ts
			}
			if ts.After(s.To) {
				s.To = ts
			}
			byDay[day] = s
		}
		if row.EventName != "purchase" {
			if !ts.IsZero() {
				if out.Covers.From.IsZero() || ts.Before(out.Covers.From) {
					out.Covers.From = ts
				}
				if ts.After(out.Covers.To) {
					out.Covers.To = ts
				}
			}
			continue
		}
		h := Hit{Destination: "ga4", Line: line, Time: ts, Precision: Exact}
		if row.Ecommerce != nil && row.Ecommerce.TransactionID != nil && *row.Ecommerce.TransactionID != "" && *row.Ecommerce.TransactionID != "(not set)" {
			h.RawTxnID = *row.Ecommerce.TransactionID
		} else {
			s, n := row.param("transaction_id")
			h.RawTxnID = cmp.Or(s, intID(n))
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
		out.List = append(out.List, h)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	out.Rows = len(out.List)
	if out.Covers.known() {
		out.Gaps = gapsBetween(byDay)
	}
	return out, daily, nil
}

// gapsBetween finds whole days without a single event between days with some: the export lacks them, or no tag ran.
func gapsBetween(byDay map[string]Span) (gaps []Gap) {
	days := slices.Sorted(maps.Keys(byDay))
	for i := 1; i < len(days); i++ {
		a, _ := time.Parse(time.DateOnly, days[i-1])
		if days[i] > a.AddDate(0, 0, 1).Format(time.DateOnly) {
			gaps = append(gaps, Gap{Span: Span{byDay[days[i-1]].To, byDay[days[i]].From}})
		}
	}
	return gaps
}

// LoadDailyCSV reads daily event counts: date, event, count (e.g. a GA4 Data API or Explore export).
func LoadDailyCSV(r io.Reader) (DailyCounts, error) {
	aliases := map[string][]string{
		"date": {"date", "day", "event_date"}, "event": {"event", "event_name"}, "count": {"count", "event_count", "events", "value"},
	}
	needed := []string{"date", "event", "count"}
	t, err := openTable(r, func(h []string) bool { return has(columns(h, aliases), needed...) })
	if errors.Is(err, errNoHeader) {
		return nil, errors.New("daily counts: the file needs the columns date, event and count")
	}
	if err != nil {
		return nil, fmt.Errorf("daily counts: %w", err)
	}
	cols := columns(t.Header, aliases)
	bad := &Unreadable{File: "daily counts"}
	out := DailyCounts{}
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
		day, _, err := ParseTime(cell(rec, cols, "date"), nil)
		if err != nil {
			bad.add(line, t.Header[cols["date"]], "%v", err)
			continue
		}
		n, _, err := ParseMoney(cell(rec, cols, "count"))
		if err != nil {
			bad.add(line, t.Header[cols["count"]], "%v", err)
			continue
		}
		out.Add(cell(rec, cols, "event"), day.Format(time.DateOnly), n)
	}
	return out, bad.err()
}
