package recon

import (
	"fmt"
	"time"
)

// TraceRequest is input only. Never serialize the selected ID or the browser capture.
type TraceRequest struct {
	ID      string
	Browser *Purchases
}

type TraceStep struct {
	ValueCheck string `json:"value_check,omitempty"`
	Source     string `json:"source"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	Count      int    `json:"count"`
	Time       string `json:"time,omitempty"`
	Value      string `json:"value,omitempty"`
}
type OrderTrace struct {
	Freshness string      `json:"freshness,omitempty"`
	Order     string      `json:"order"`
	State     string      `json:"state"`
	Steps     []TraceStep `json:"steps,omitempty"`
	Basis     string      `json:"basis,omitempty"`
	Next      string      `json:"next"`
}

func traceTime(t time.Time, precision Precision) string {
	if t.IsZero() {
		return ""
	}
	if precision == Day {
		return t.Format(time.DateOnly)
	}
	return t.UTC().Format(time.RFC3339)
}

// Strict selection across all shop keys. A key shared by different orders is never guessed.
func (l *ledger) selectOrder(key string) (*Order, bool) {
	var selected *Order
	for j := range l.List {
		o := &l.List[j]
		for col := 0; col <= len(o.OtherIDs); col++ {
			if key != "" && NormID(o.id(col)) == key {
				if selected != nil && selected != o {
					return nil, true
				}
				selected = o
			}
		}
	}
	return selected, false
}

// Currency is user-controlled. A malformed column must not become free text in the trace.
func traceCurrency(code string) string {
	if len(code) != 3 {
		return ""
	}
	for _, c := range code {
		if c < 'A' || c > 'Z' {
			return ""
		}
	}
	return code
}

func traceHits(source string, hs []Hit, order *Order, v valuesOf) TraceStep {
	s := TraceStep{Source: source, Count: len(hs)}
	if len(hs) == 0 {
		s.Status = "No matching record"
		return s
	}
	h := hs[0]
	h.Currency = traceCurrency(h.Currency)
	s.Time = traceTime(h.Time, h.Precision)
	s.Status = "One record"
	if h.HasValue {
		s.Value = Amount{h.Currency, h.Value}.String()
	}
	if len(hs) > 1 {
		s.Status = fmt.Sprintf("%d records", len(hs))
		s.Detail = "Showing the first record. Check repeated events and the reporting scope."
		return s
	}
	kind, _ := v.judge(order, h)
	s.ValueCheck = kind
	switch {
	case kind == "currency":
		s.Detail = "Currency differs."
	case kind == "no_value":
		s.Detail = "Value not supplied."
	case kind == "value":
		s.Detail = "Value differs from the shop."
	case kind != "":
		s.Detail = "Check the amount definition and refunds."
	case h.Currency == "" || traceCurrency(order.Currency) == "":
		s.ValueCheck = "unknown_currency"
		s.Detail = "Currency not confirmed."
	default:
		s.ValueCheck = "match"
		s.Detail = "Value and currency match."
	}
	return s
}

// Run after the normal comparison, using its actual assignments (including ambiguous
// matches, missing days and reporting delays). This never affects the denominator.
func (l *ledger) trace(req *TraceRequest, d *Destination, p *Purchases, x *index, got map[*Order][]Hit, maybe map[*Order]string, v valuesOf) *OrderTrace {
	tr := &OrderTrace{Order: Mask(req.ID), State: "unavailable", Next: "Check the exact order ID, shop and selected period."}
	o, ambiguous := l.selectOrder(NormID(req.ID))
	if ambiguous {
		tr.State = "ambiguous"
		tr.Next = "Several shop orders share this ID. Resolve the IDs before comparing."
		return tr
	}
	if o == nil {
		return tr
	}
	key := NormID(o.id(x.col))
	mapped, conflict := l.selectOrder(key)
	if conflict || mapped != o || key == "" || len(x.by[key]) != 1 || maybe[o] != "" {
		tr.State = "ambiguous"
		tr.Next = "Resolve the transaction ID mapping before comparing."
		return tr
	}
	state := ""
	for _, s := range d.standings {
		if s.order == o {
			state = s.state
			break
		}
	}
	if d.Locked != "" {
		tr.State = "locked"
		tr.Next = "Check GA4 transaction IDs and the selected export."
		return tr
	}
	if state == "" {
		return tr
	}
	if state == "excluded" || state == "offsite" {
		tr.State = state
		tr.Next = "This order is outside the comparison rules. Review its status and sales channel."
		return tr
	}
	tr.Freshness = "GA4 export time unknown."
	if !p.MadeAt.IsZero() {
		tr.Freshness = fmt.Sprintf("GA4 as of %s · %.0f h reporting window.", traceTime(p.MadeAt, Exact), p.Delay.Hours())
	}
	tr.Basis = BasisText(d.Basis)
	shop := TraceStep{Source: "Store order", Status: "Order found", Count: 1, Time: traceTime(o.Created, o.Precision), Value: Amount{traceCurrency(o.Currency), o.amount(d.Basis)}.String(), Detail: "Compared against " + tr.Basis + "."}
	browser := TraceStep{Source: "Browser · GA4", Status: "No capture", Detail: "No browser evidence was supplied."}
	if req.Browser != nil {
		var hits []Hit
		for _, h := range req.Browser.List {
			if h.TxnID == key {
				hits = append(hits, h)
			}
		}
		browser = traceHits("Browser · GA4", hits, o, v)
		if len(hits) == 0 {
			browser.Detail = "No matching purchase in this capture. Sending is unverified."
		}
	}
	ga := traceHits("GA4 report", got[o], o, v)
	tr.State = state
	switch {
	case state == "pending":
		ga.Status = "Pending"
		ga.Detail = "GA4 may still process this order."
		tr.Next = "Wait for the reporting window to close and reload the same period."
		if p.Delay > 0 && o.Precision != Day && !o.Created.IsZero() && !p.MadeAt.IsZero() && o.Created.Add(p.Delay).After(p.MadeAt) {
			tr.Next = "Export the same period again after " + traceTime(o.Created.Add(p.Delay), Exact) + "."
		}
	case state == "period" || state == "period_open" || p.Incomplete != "" || state == "undecided":
		tr.State = "incomplete"
		ga.Status = "Not settled"
		ga.Detail = "Coverage is incomplete or uncertain."
		tr.Next = "Check export dates, filters and missing days before drawing a conclusion."
	case state == "missing":
		tr.Next = "Check the GA4 property, order ID and reporting period. A gap in this report is not a lost sale."
	case browser.Count > 1 || ga.Count > 1:
		tr.State = "repeat"
		tr.Next = "Compare the repeated purchase records and check for multiple senders. Counts do not establish double billing."
	case ga.ValueCheck == "value" || ga.ValueCheck == "currency" || browser.ValueCheck == "value" || browser.ValueCheck == "currency":
		tr.State = "mismatch"
		tr.Next = "Compare currency, tax, discounts and shipping on this transaction."
	case browser.Count == 0:
		tr.State = "unverified"
		tr.Next = "GA4 has a record. Capture a permitted test order to verify the browser step."
	case browser.ValueCheck != "match" || ga.ValueCheck != "match":
		tr.State = "check"
		tr.Next = "Confirm missing values, currency and the shop amount definition."
	default:
		tr.State = "matched"
		tr.Next = "One record per source with matching values. Matching IDs do not prove which sender GA4 counted."
	}
	tr.Steps = []TraceStep{shop, browser, ga}
	return tr
}
