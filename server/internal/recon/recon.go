package recon

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type Options struct {
	// Orders with these statuses are left out (cancelled, test orders...). Case-insensitive.
	ExcludeStatuses []string
	// From/To limit orders to [From, To) when set.
	From, To time.Time
	// A tracked value differs from the order revenue when |diff| > max(AbsTolerance, RelTolerance*revenue).
	AbsTolerance, RelTolerance float64
	// Basis says which amount of the order a destination should report: "total" (what the customer paid) or
	// "goods" (the subtotal, without shipping and tax). A destination without one gets the amount most of its
	// purchases agree with, so one odd definition is not reported as thousands of wrong orders.
	Basis map[string]string
	// Spans is the first and last day (YYYY-MM-DD) a destination's file is known to cover, e.g. from the other
	// events of a GA4 export. Without one it is inferred from the orders the file matches.
	Spans map[string][2]string
	// Segments with fewer orders are shown but never flagged.
	MinSegment int
	// Confidence level for segment intervals, as a z value (1.96 = 95%).
	Z float64
}

func DefaultOptions() Options {
	return Options{ExcludeStatuses: []string{"cancelled", "canceled", "voided", "refunded", "test"},
		AbsTolerance: 0.01, RelTolerance: 0.005, MinSegment: 30, Z: 1.96}
}

// Rate is a proportion with a Wilson score interval.
type Rate struct {
	N, K   int
	P      float64
	Lo, Hi float64
}

func wilson(k, n int, z float64) Rate {
	if n == 0 {
		return Rate{}
	}
	p := float64(k) / float64(n)
	nn := float64(n)
	den := 1 + z*z/nn
	centre := (p + z*z/(2*nn)) / den
	half := z * math.Sqrt(p*(1-p)/nn+z*z/(4*nn*nn)) / den
	return Rate{N: n, K: k, P: p, Lo: math.Max(0, centre-half), Hi: math.Min(1, centre+half)}
}

// Segment is one value of a dimension (e.g. browser = Safari) for one destination.
type Segment struct {
	Dimension string  `json:"dimension"`
	Value     string  `json:"value"`
	Orders    int     `json:"orders"`
	Revenue   float64 `json:"revenue"`
	Match     Rate    `json:"match"`
	Duplicate Rate    `json:"duplicate"` // share of matched orders sent more than once
	Mismatch  Rate    `json:"mismatch"`  // share of matched orders with a different value
	// Flags: low_match, high_duplicates, high_mismatch, set only when the interval clears the overall rate.
	Flags []string `json:"flags,omitempty"`
	// ExplainedBy names another dimension whose mix explains a low match rate: e.g. mobile is low
	// only because most mobile orders come from Safari. Expected is the rate that mix predicts.
	ExplainedBy string  `json:"explained_by,omitempty"`
	Expected    float64 `json:"expected,omitempty"`
}

type DayPoint struct {
	Day     string  `json:"day"`
	Orders  int     `json:"orders"`
	Matched int     `json:"matched"`
	Rate    float64 `json:"rate"`
}

type Example struct {
	OrderID string  `json:"order_id"`
	Revenue float64 `json:"revenue"`
	Tracked float64 `json:"tracked,omitempty"`
	Hits    int     `json:"hits,omitempty"`
	Detail  string  `json:"detail,omitempty"`
}

type Destination struct {
	Name string `json:"name"`

	Orders       int  `json:"orders"`
	Matched      int  `json:"matched"`
	Match        Rate `json:"match"`
	Missing      int  `json:"missing"`
	Duplicated   int  `json:"duplicated"`    // orders received more than once, which a tool may or may not count again
	ExtraHits    int  `json:"extra_hits"`    // hits beyond the first per order
	Mismatched   int  `json:"mismatched"`    // matched orders whose first hit has another amount, another currency or no value (all three)
	NoValue      int  `json:"no_value"`      // matched orders whose hits carry no value
	CurrencyDiff int  `json:"currency_diff"` // matched orders tracked in another currency
	Orphans      int  `json:"orphans"`       // tracked ids not found among the orders
	OutsideHits  int  `json:"outside_hits"`  // purchases from days the orders file does not cover
	Excluded     int  `json:"excluded_hits"` // hits for excluded (e.g. cancelled) orders
	Hits         int  `json:"hits"`

	// Orders before the first or after the last day the file covers. They are in none of the other numbers: nothing
	// says whether the export stops there or the tracking did.
	NotCompared        int     `json:"not_compared"`
	NotComparedRevenue float64 `json:"not_compared_revenue"`
	early, late        []Order

	// Basis is the amount of the order its values were compared with: total or goods.
	Basis string `json:"value_basis"`

	OrderRevenue   float64 `json:"order_revenue"`
	TrackedRevenue float64 `json:"tracked_revenue"` // every purchase it received, repeats included
	MissingRevenue float64 `json:"missing_revenue"` // revenue of orders it never received
	ExtraRevenue   float64 `json:"extra_revenue"`   // value of the repeats, if the tool counts them
	ValueGap       float64 `json:"value_gap"`       // sum of (tracked - real) over mismatched orders

	goodsKnown bool // the orders file has a subtotal

	Segments []Segment  `json:"segments"`
	Daily    []DayPoint `json:"daily"`

	MissingExamples  []Example `json:"missing_examples"`
	DuplicateExample []Example `json:"duplicate_examples"`
	MismatchExamples []Example `json:"mismatch_examples"`
	OrphanExamples   []string  `json:"orphan_examples"`
}

type Finding struct {
	Severity    string `json:"severity"` // critical | serious | warning
	Destination string `json:"destination"`
	Kind        string `json:"kind"`
	// Subject tells findings of one kind apart (a segment: "browser=Safari"); stable across runs.
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text"`
}

type Result struct {
	From, To     time.Time     `json:"-"`
	Period       [2]string     `json:"period"`
	Orders       int           `json:"orders"`
	Excluded     int           `json:"excluded_orders"`
	Revenue      float64       `json:"revenue"`
	Currencies   []string      `json:"currencies"`
	Destinations []Destination `json:"destinations"`
	Findings     []Finding     `json:"findings"`
	Dimensions   []string      `json:"dimensions"`
}

func (o Order) dim(d string) string {
	v := ""
	switch d {
	case "device":
		v = o.Device
	case "browser":
		v = o.Browser
	case "channel":
		v = o.Channel
	}
	if v == "" {
		return "(unknown)"
	}
	return v
}

const (
	BasisTotal = "total"
	BasisGoods = "goods"
)

func (o Order) amount(basis string) float64 {
	if basis == BasisGoods && o.HasGoods {
		return o.Goods
	}
	return o.Revenue
}

func (opt Options) differs(tracked, real float64) bool {
	return math.Abs(tracked-real) > math.Max(opt.AbsTolerance, opt.RelTolerance*real)
}

// basisOf picks the amount most purchases of a destination agree with, judged only on orders where the two differ.
// Without a majority it follows the vendor: GA4 defines value without shipping and tax.
func basisOf(name string, orders []Order, byTxn map[string][]Hit, opt Options) string {
	if b := opt.Basis[name]; b == BasisTotal || b == BasisGoods {
		return b
	}
	total, goods, any := 0, 0, false
	for _, o := range orders {
		any = any || o.HasGoods
		hs := byTxn[o.ID]
		if !o.HasGoods || len(hs) == 0 || !hs[0].HasValue || !opt.differs(o.Goods, o.Revenue) {
			continue
		}
		if !opt.differs(hs[0].Value, o.Revenue) {
			total++
		} else if !opt.differs(hs[0].Value, o.Goods) {
			goods++
		}
	}
	if any && (goods > total || goods == total && strings.EqualFold(name, "ga4")) {
		return BasisGoods
	}
	return BasisTotal
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Reconcile matches orders with the hits of each destination (in the order given).
func Reconcile(orders []Order, hits map[string][]Hit, destOrder []string, opt Options) Result {
	excluded := map[string]bool{}
	for _, s := range opt.ExcludeStatuses {
		excluded[strings.ToLower(s)] = true
	}
	known := map[string]bool{}
	excludedIDs := map[string]bool{}
	var kept []Order
	var first, last time.Time // of every order in the file, left out or not
	res := Result{}
	cur := map[string]bool{}
	for _, o := range orders {
		known[o.ID] = true
		if !o.Created.IsZero() && (first.IsZero() || o.Created.Before(first)) {
			first = o.Created
		}
		if o.Created.After(last) {
			last = o.Created
		}
		if excluded[o.Status] {
			excludedIDs[o.ID] = true
			res.Excluded++
			continue
		}
		if (!opt.From.IsZero() && o.Created.Before(opt.From)) || (!opt.To.IsZero() && !o.Created.Before(opt.To)) {
			continue
		}
		kept = append(kept, o)
		res.Revenue += o.Revenue
		if o.Currency != "" {
			cur[o.Currency] = true
		}
	}
	slices.SortFunc(kept, func(a, b Order) int { return a.Created.Compare(b.Created) })
	res.Orders = len(kept)
	res.Revenue = round2(res.Revenue)
	for c := range cur {
		res.Currencies = append(res.Currencies, c)
	}
	slices.Sort(res.Currencies)
	if len(kept) > 0 {
		res.From, res.To = kept[0].Created, kept[len(kept)-1].Created
		res.Period = [2]string{res.From.Format(time.DateOnly), res.To.Format(time.DateOnly)}
	}

	dims := []string{}
	for _, d := range []string{"device", "browser", "channel"} {
		for _, o := range kept {
			if o.dim(d) != "(unknown)" {
				dims = append(dims, d)
				break
			}
		}
	}
	res.Dimensions = dims

	for _, name := range destOrder {
		d := reconcileOne(name, kept, hits[name], known, excludedIDs, [2]time.Time{first, last}, dims, opt)
		res.Destinations = append(res.Destinations, d)
		cur := ""
		if len(res.Currencies) == 1 {
			cur = res.Currencies[0]
		}
		res.Findings = append(res.Findings, findings(d, cur, opt)...)
	}
	sev := map[string]int{"critical": 0, "serious": 1, "warning": 2}
	slices.SortStableFunc(res.Findings, func(a, b Finding) int { return cmp.Compare(sev[a.Severity], sev[b.Severity]) })
	return res
}

// notCovered counts the orders at the start and at the end that lie outside the days a destination's file covers.
// orders are sorted by time. An order the file does hold always ends the run.
func notCovered(orders []Order, hits []Hit, byTxn map[string][]Hit, span [2]string) (early, late int) {
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	n, matched := len(orders), 0
	for _, o := range orders {
		if len(byTxn[o.ID]) > 0 {
			matched++
		}
	}
	run := func(at func(int) Order, outside func(Order) bool) int {
		k := 0
		for k < n && len(byTxn[at(k).ID]) == 0 && outside(at(k)) {
			k++
		}
		return k
	}
	fromStart := func(i int) Order { return orders[i] }
	fromEnd := func(i int) Order { return orders[n-1-i] }
	if span[0] != "" {
		early = run(fromStart, func(o Order) bool { return day(o.Created) < span[0] })
		if early < n {
			late = run(fromEnd, func(o Order) bool { return day(o.Created) > span[1] })
		}
		return early, late
	}
	var lo, hi time.Time // of the purchases in the file, matched or not
	for _, h := range hits {
		if h.Time.IsZero() {
			continue
		}
		if lo.IsZero() || h.Time.Before(lo) {
			lo = h.Time
		}
		if h.Time.After(hi) {
			hi = h.Time
		}
	}
	const slack = 24 * time.Hour // dates without a time, and time zones
	if matched == 0 {
		if n > 0 && !lo.IsZero() && (lo.After(orders[n-1].Created.Add(slack)) || hi.Before(orders[0].Created.Add(-slack))) {
			return n, 0 // no day in common
		}
		return 0, 0
	}
	any := func(Order) bool { return true }
	early, late = run(fromStart, any), run(fromEnd, any)
	// A few lost orders in a row are ordinary loss. The run counts only when the loss in between makes it all but impossible.
	loss := 1 - float64(matched)/float64(n-early-late)
	chance := func(k int) bool { return k < 5 || math.Pow(loss, float64(k)) >= 0.001 }
	// A purchase of another order (a test, a refund) in those days shows that the file does cover them.
	if chance(early) || !lo.IsZero() && lo.Before(orders[early].Created.Add(-slack)) {
		early = 0
	}
	if chance(late) || hi.After(orders[n-1-late].Created.Add(slack)) {
		late = 0
	}
	return early, late
}

func reconcileOne(name string, orders []Order, hits []Hit, known, excludedIDs map[string]bool, period [2]time.Time, dims []string, opt Options) Destination {
	d := Destination{Name: name, Hits: len(hits)}
	byTxn := map[string][]Hit{}
	orphans := map[string]bool{}
	for _, h := range hits {
		switch {
		case !known[h.TxnID] && !h.Time.IsZero() && !period[0].IsZero() &&
			(h.Time.Format(time.DateOnly) < period[0].Format(time.DateOnly) || h.Time.Format(time.DateOnly) > period[1].Format(time.DateOnly)):
			d.OutsideHits++
			continue
		case h.TxnID == "" || !known[h.TxnID]:
			if !orphans[h.RawTxnID] {
				orphans[h.RawTxnID] = true
				if len(d.OrphanExamples) < 10 {
					d.OrphanExamples = append(d.OrphanExamples, cmp.Or(h.RawTxnID, "(empty)"))
				}
			}
			d.Orphans++
		case excludedIDs[h.TxnID]:
			d.Excluded++
		default:
			byTxn[h.TxnID] = append(byTxn[h.TxnID], h)
		}
		if h.HasValue {
			d.TrackedRevenue += h.Value
		}
	}

	early, late := notCovered(orders, hits, byTxn, opt.Spans[name])
	d.early, d.late = orders[:early], orders[len(orders)-late:]
	orders = orders[early : len(orders)-late]
	d.Orders, d.NotCompared = len(orders), early+late
	for _, part := range [][]Order{d.early, d.late} {
		for _, o := range part {
			d.NotComparedRevenue += o.Revenue
		}
	}
	d.Basis = basisOf(name, orders, byTxn, opt)
	type acc struct {
		n, matched, dup, mism int
		rev                   float64
	}
	seg := map[string]map[string]*acc{}
	for _, dm := range dims {
		seg[dm] = map[string]*acc{}
	}
	days := map[string]*DayPoint{}
	var dayOrder []string
	type row struct {
		o       *Order
		matched bool
	}
	rows := make([]row, 0, len(orders))

	for oi := range orders {
		o := orders[oi]
		d.goodsKnown = d.goodsKnown || o.HasGoods
		d.OrderRevenue += o.Revenue
		hs := byTxn[o.ID]
		real := o.amount(d.Basis)
		matched, dup, mism := len(hs) > 0, len(hs) > 1, false
		if matched {
			d.Matched++
			if dup {
				d.Duplicated++
				d.ExtraHits += len(hs) - 1
				for _, h := range hs[1:] {
					d.ExtraRevenue += h.Value
				}
				if len(d.DuplicateExample) < 10 {
					d.DuplicateExample = append(d.DuplicateExample, Example{OrderID: o.RawID, Revenue: o.Revenue, Hits: len(hs)})
				}
			}
			first := hs[0]
			switch {
			case !first.HasValue:
				d.NoValue++
				mism = true
			case first.Currency != "" && o.Currency != "" && first.Currency != o.Currency:
				d.CurrencyDiff++
				mism = true
			case opt.differs(first.Value, real):
				d.ValueGap += first.Value - real
				mism = true
				if len(d.MismatchExamples) < 10 {
					d.MismatchExamples = append(d.MismatchExamples, Example{OrderID: o.RawID, Revenue: real, Tracked: first.Value,
						Detail: fmt.Sprintf("%+.2f", first.Value-real)})
				}
			}
			if mism {
				d.Mismatched++
			}
		} else {
			d.Missing++
			d.MissingRevenue += o.Revenue
			if len(d.MissingExamples) < 10 {
				d.MissingExamples = append(d.MissingExamples, Example{OrderID: o.RawID, Revenue: o.Revenue,
					Detail: strings.Trim(strings.Join([]string{o.Device, o.Browser, o.Channel}, " · "), " ·")})
			}
		}
		for _, dm := range dims {
			a := seg[dm][o.dim(dm)]
			if a == nil {
				a = &acc{}
				seg[dm][o.dim(dm)] = a
			}
			a.n++
			a.rev += o.Revenue
			if matched {
				a.matched++
			}
			if dup {
				a.dup++
			}
			if mism {
				a.mism++
			}
		}
		rows = append(rows, row{&orders[oi], matched})
		day := o.Created.Format(time.DateOnly)
		p := days[day]
		if p == nil {
			p = &DayPoint{Day: day}
			days[day] = p
			dayOrder = append(dayOrder, day)
		}
		p.Orders++
		if matched {
			p.Matched++
		}
	}
	d.Match = wilson(d.Matched, d.Orders, opt.Z)
	for _, day := range dayOrder {
		p := days[day]
		p.Rate = float64(p.Matched) / float64(p.Orders)
		d.Daily = append(d.Daily, *p)
	}

	overallDup := ratio(d.Duplicated, d.Matched)
	overallMism := ratio(d.Mismatched, d.Matched)
	for _, dm := range dims {
		var list []Segment
		for v, a := range seg[dm] {
			s := Segment{Dimension: dm, Value: v, Orders: a.n, Revenue: round2(a.rev),
				Match: wilson(a.matched, a.n, opt.Z), Duplicate: wilson(a.dup, a.matched, opt.Z), Mismatch: wilson(a.mism, a.matched, opt.Z)}
			if a.n >= opt.MinSegment {
				if s.Match.Hi < d.Match.P {
					s.Flags = append(s.Flags, "low_match")
				}
				if a.dup >= 5 && s.Duplicate.Lo > overallDup {
					s.Flags = append(s.Flags, "high_duplicates")
				}
				if a.mism >= 5 && s.Mismatch.Lo > overallMism {
					s.Flags = append(s.Flags, "high_mismatch")
				}
			}
			list = append(list, s)
		}
		slices.SortFunc(list, func(a, b Segment) int { return cmp.Or(cmp.Compare(b.Orders, a.Orders), cmp.Compare(a.Value, b.Value)) })
		d.Segments = append(d.Segments, list...)
	}

	// Standardisation: is a low segment low in its own right, or only because of its mix on another
	// dimension? Expected rate = average, over the segment's orders, of the match rate of their value
	// on the other dimension. If that lies inside the segment's interval, the mix explains it.
	rateOf := map[string]map[string]float64{}
	for _, s := range d.Segments {
		if rateOf[s.Dimension] == nil {
			rateOf[s.Dimension] = map[string]float64{}
		}
		rateOf[s.Dimension][s.Value] = s.Match.P
	}
	for i := range d.Segments {
		s := &d.Segments[i]
		if !slices.Contains(s.Flags, "low_match") {
			continue
		}
		best, bestGap := "", math.Inf(1)
		for _, other := range dims {
			if other == s.Dimension {
				continue
			}
			sum, n := 0.0, 0
			for _, r := range rows {
				if r.o.dim(s.Dimension) == s.Value {
					sum += rateOf[other][r.o.dim(other)]
					n++
				}
			}
			if n == 0 {
				continue
			}
			exp := sum / float64(n)
			if exp >= s.Match.Lo && exp <= s.Match.Hi && math.Abs(exp-s.Match.P) < bestGap {
				best, bestGap, s.Expected = other, math.Abs(exp-s.Match.P), exp
			}
		}
		s.ExplainedBy = best
	}
	for _, p := range []*float64{&d.OrderRevenue, &d.TrackedRevenue, &d.MissingRevenue, &d.ExtraRevenue, &d.ValueGap, &d.NotComparedRevenue} {
		*p = round2(*p)
	}
	return d
}

func ratio(k, n int) float64 {
	if n == 0 {
		return 0
	}
	return float64(k) / float64(n)
}

func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func pct(v float64) string { return fmt.Sprintf("%.1f%%", v*100) }

var dimLabel = map[string]string{"device": "device", "browser": "browser", "channel": "channel"}

// DisplayName is how a destination is written in findings.
func DisplayName(n string) string {
	switch strings.ToLower(n) {
	case "ga4":
		return "GA4"
	case "meta":
		return "Meta"
	case "tiktok":
		return "TikTok"
	}
	return n
}

func findings(d Destination, cur string, opt Options) []Finding {
	var out []Finding
	money := func(v float64) string { return strings.TrimSpace(money(v) + " " + cur) }
	signedMoney := func(v float64) string { return strings.TrimSpace(signedMoney(v) + " " + cur) }
	name := DisplayName(d.Name)
	subject := ""
	add := func(sev, kind, format string, a ...any) {
		out = append(out, Finding{Severity: sev, Destination: d.Name, Kind: kind, Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	if d.NotCompared > 0 {
		if d.Orders == 0 {
			add("critical", "not_compared", "The %s file and the orders have no day in common, so nothing was compared. Export both for the same dates.", name)
			return out
		}
		var parts []string
		for i, side := range [][]Order{d.early, d.late} {
			if len(side) > 0 {
				parts = append(parts, fmt.Sprintf("%s %s", []string{"up to", "from"}[i], []Order{side[len(side)-1], side[0]}[i].Created.Format(time.DateOnly)))
			}
		}
		_, known := opt.Spans[d.Name]
		if known {
			add("warning", "not_compared", "%s (%s, worth %s) were not compared: the %s file does not cover those days. Export both for the same dates.",
				count(d.NotCompared, "order"), strings.Join(parts, " and "), money(d.NotComparedRevenue), name)
		} else {
			add("serious", "not_compared", "The %s file holds none of the %s %s, worth %s. Either the export does not cover those days, or %s recorded no purchases then. They are not counted as missing: export both for the same dates to find out.",
				name, count(d.NotCompared, "order"), strings.Join(parts, " and "), money(d.NotComparedRevenue), name)
		}
	}
	if d.OutsideHits > 0 {
		add("warning", "outside_hits", "%s in the %s file are from days the orders file does not cover, and were not compared.", count(d.OutsideHits, "purchase"), name)
	}
	if d.Orders == 0 {
		return out
	}
	miss := 1 - d.Match.P
	sev := "warning"
	if miss >= 0.2 {
		sev = "critical"
	} else if miss >= 0.1 {
		sev = "serious"
	}
	if d.Missing > 0 {
		add(sev, "missing", "%s never received %d of %d orders (%s), worth %s in revenue.", name, d.Missing, d.Orders, pct(miss), money(d.MissingRevenue))
	}
	for _, s := range d.Segments {
		subject = s.Dimension + "=" + s.Value
		for _, f := range s.Flags {
			switch f {
			case "low_match":
				if s.ExplainedBy != "" {
					continue // reported through the dimension that explains it
				}
				add("serious", "segment_low_match", "%s receives only %s of orders with %s = %s (%d orders, 95%% CI %s–%s), against %s overall.",
					name, pct(s.Match.P), dimLabel[s.Dimension], s.Value, s.Orders, pct(s.Match.Lo), pct(s.Match.Hi), pct(d.Match.P))
			case "high_duplicates":
				add("warning", "segment_duplicates", "%s received %s of %s = %s orders more than once, against %s overall.",
					name, pct(s.Duplicate.P), dimLabel[s.Dimension], s.Value, pct(ratio(d.Duplicated, d.Matched)))
			case "high_mismatch":
				add("serious", "segment_mismatch", "%s records a different value for %s of %s = %s orders, against %s overall.",
					name, pct(s.Mismatch.P), dimLabel[s.Dimension], s.Value, pct(ratio(d.Mismatched, d.Matched)))
			}
		}
	}
	subject = ""
	if d.Duplicated > 0 {
		s := "warning"
		if ratio(d.Duplicated, d.Matched) >= 0.02 {
			s = "serious"
		}
		add(s, "duplicates", "%s received %s more than once (%s, worth %s if the tool counts them again).", name, count(d.Duplicated, "order"), count(d.ExtraHits, "extra purchase"), money(d.ExtraRevenue))
	}
	if n := d.Mismatched - d.NoValue - d.CurrencyDiff; n > 0 {
		against, sev, hint := "the order total", "serious", ""
		if d.Basis == BasisGoods {
			against = "the goods without shipping and tax"
		} else if !d.goodsKnown && strings.EqualFold(d.Name, "ga4") {
			// GA4 leaves shipping and tax out by definition, so this is no proof without the subtotal.
			sev, hint = "warning", " GA4 leaves shipping and tax out of the value by definition: add the Subtotal column to the orders file to tell that from a real error."
		}
		add(sev, "value_mismatch", "%s recorded a different value for %s, compared with %s; net difference %s.%s", name, count(n, "order"), against, signedMoney(d.ValueGap), hint)
	}
	if d.NoValue > 0 {
		add("serious", "no_value", "%s received %s without a value.", name, count(d.NoValue, "purchase"))
	}
	if d.CurrencyDiff > 0 {
		add("serious", "currency", "%s received %s in a different currency than the order.", name, count(d.CurrencyDiff, "purchase"))
	}
	if d.Orphans > 0 {
		add("warning", "orphans", "%s received %s whose transaction id matches no order (e.g. %s): test orders, or an id that is not the order number.",
			name, count(d.Orphans, "purchase"), strings.Join(d.OrphanExamples[:min(3, len(d.OrphanExamples))], ", "))
	}
	if d.Excluded > 0 {
		add("warning", "excluded", "%s received %s for orders that were later excluded (cancelled, refunded or test).", name, count(d.Excluded, "purchase"))
	}
	return out
}

func money(v float64) string {
	s := fmt.Sprintf("%.2f", math.Abs(v))
	intPart, dec, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	sign := ""
	if v < 0 {
		sign = "-"
	}
	return sign + b.String() + "." + dec
}

func signedMoney(v float64) string {
	if v > 0 {
		return "+" + money(v)
	}
	return money(v)
}

// Money formats an amount with thousands separators (exported for reports).
func Money(v float64) string { return money(v) }
