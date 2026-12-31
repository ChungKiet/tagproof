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
	Trace *TraceRequest `json:"-"`
	// Orders with these statuses are left out (cancelled, test orders...). Case-insensitive.
	ExcludeStatuses []string
	// From/To limit orders to [From, To) when set.
	From, To time.Time
	// A tracked value differs from the order when |diff| > max(AbsTolerance, RelTolerance*amount).
	AbsTolerance, RelTolerance float64
	// Basis says which amount of the order a destination should report, see the Basis constants. A destination without
	// one gets the amount most of its purchases agree with, so one odd definition is not reported as thousands of
	// wrong orders.
	Basis map[string]string
	// Segments with fewer orders are shown but never flagged.
	MinSegment int
	// Confidence level for segment intervals, as a z value (1.96 = 95%).
	Z float64
	// MaxItems is how many orders or purchases of a group are listed one by one. All are counted.
	MaxItems int
}

func DefaultOptions() Options {
	return Options{ExcludeStatuses: []string{"cancelled", "canceled", "voided", "refunded", "test"},
		AbsTolerance: 0.01, RelTolerance: 0.005, MinSegment: 30, Z: 1.96, MaxItems: 1000}
}

// Destination is what one tool received of the orders.
type Destination struct {
	Trace *OrderTrace `json:"trace,omitempty"`
	Name  string      `json:"name"`

	// Steps lead from the orders in the file to Orders, the denominator of every share.
	Steps []Step `json:"steps"`
	// Locked says why the orders were not compared one by one; empty: they were.
	Locked string `json:"locked,omitempty"`
	// IDColumn is the column of the orders file whose ids the tool received.
	IDColumn string `json:"id_column"`

	Orders       int  `json:"orders"`
	Matched      int  `json:"matched"`
	Match        Rate `json:"match"`
	Missing      int  `json:"missing"`
	Duplicated   int  `json:"duplicated"`    // orders received more than once, which a tool may or may not count again
	ExtraHits    int  `json:"extra_hits"`    // hits beyond the first per order
	Mismatched   int  `json:"mismatched"`    // matched orders whose first hit has another amount, another currency or no value (all three)
	NoValue      int  `json:"no_value"`      // matched orders whose hits carry no value
	CurrencyDiff int  `json:"currency_diff"` // matched orders tracked in another currency
	ValueUnclear int  `json:"value_unclear"` // matched orders whose amount cannot be judged
	Orphans      int  `json:"orphans"`       // purchases with an id that is no order
	NoID         int  `json:"no_id"`         // purchases without an id
	OutsideHits  int  `json:"outside_hits"`  // purchases from days the orders file does not cover
	Excluded     int  `json:"excluded_hits"` // purchases of orders left out (e.g. cancelled)
	Hits         int  `json:"hits"`
	Pending      int  `json:"pending"`      // orders the tool may still be working on
	Undecided    int  `json:"undecided"`    // orders about which the files contradict themselves
	NotCompared  int  `json:"not_compared"` // orders from days the file holds nothing from

	// Basis is the amount of the order its values were compared with.
	Basis string `json:"value_basis"`

	MissingValue Sums `json:"missing_value"` // of the orders it has no purchase for. Not lost: the shop has the money
	RepeatValue  Sums `json:"repeat_value"`  // of the repeats, if the tool counts them
	ValueGap     Sums `json:"value_gap"`     // sum of (tracked - real) over orders with another amount

	Segments []Segment  `json:"segments"`
	Focus    []Focus    `json:"focus,omitempty"` // where most of the missing orders are, the largest first
	Daily    []DayPoint `json:"daily"`
	Groups   []Group    `json:"groups"`
	Since    *Since     `json:"since,omitempty"` // the comparison before

	goodsKnown bool // the orders file has a subtotal
	notes      []Finding
	holes      []hole // times the file holds nothing from
	incomplete string
	loaded     bool     // from the tool, not from a file
	unknownIDs []string // masked
	standings  []standing
	gaps       func(day string) bool // whether the orders of a day were not loaded
}

// Step is one line of the way to the denominator: how many orders, or how many fewer.
type Step struct {
	Key  string `json:"key"` // of the group with these orders; "": a sum
	Text string `json:"text"`
	N    int    `json:"n"`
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
	InFile       int           `json:"orders_in_file"`
	Orders       int           `json:"orders"`          // that count and were placed on the website
	Excluded     int           `json:"excluded_orders"` // cancelled, refunded, test
	NoID         int           `json:"rows_without_id"`
	NoIDLines    []int         `json:"rows_without_id_lines,omitempty"`
	Value        Sums          `json:"order_value"`
	Currencies   []string      `json:"currencies"`
	Destinations []Destination `json:"destinations"`
	Findings     []Finding     `json:"findings"`
	Dimensions   []string      `json:"dimensions"`
}

// What of an order a purchase can carry as its value.
const (
	BasisTotal    = "total"
	BasisGoods    = "goods"
	BasisTax      = "goods_tax"
	BasisShipping = "goods_shipping"
)

// BasisText names the amount.
func BasisText(basis string) string {
	switch basis {
	case BasisGoods:
		return "the goods without shipping and tax"
	case BasisTax:
		return "the goods with tax, without shipping"
	case BasisShipping:
		return "the goods with shipping, without tax"
	}
	return "the order total"
}

func (o *Order) amount(basis string) float64 {
	if o.HasGoods {
		switch basis {
		case BasisGoods:
			return o.Goods
		case BasisTax:
			return o.Goods + o.Tax
		case BasisShipping:
			return o.Goods + o.Shipping
		}
	}
	return o.Revenue
}

func (opt Options) differs(tracked, real float64) bool {
	return math.Abs(tracked-real) > math.Max(opt.AbsTolerance, opt.RelTolerance*math.Abs(real))
}

func (opt Options) excludes(status string) bool {
	return slices.ContainsFunc(opt.ExcludeStatuses, func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), status) })
}

// aside says why an order is left out: the group and the words. An empty group: it counts.
func (opt Options) aside(o *Order) (group, why string) {
	switch {
	case o.Cancelled && (opt.excludes("cancelled") || opt.excludes("canceled")):
		return "excluded", "cancelled"
	case o.Test && opt.excludes("test"):
		return "excluded", "paid with the test gateway"
	case o.AltStatus != "" && opt.excludes(o.Status) != opt.excludes(o.AltStatus):
		return "undecided", fmt.Sprintf("its lines say both %s and %s", o.Status, o.AltStatus)
	case opt.excludes(o.Status):
		return "excluded", o.Status
	}
	switch o.Source {
	case "pos", "point of sale":
		return "offsite", "point of sale"
	case "shopify_draft_order", "draft order", "draft_order", "draft orders":
		return "offsite", "made by staff"
	}
	return "", ""
}

// ledger is the orders file, sorted out once for all tools.
type ledger struct {
	*Orders
	kept        []*Order // sorted by time
	place       map[*Order][2]string
	outsideTime int // orders outside From/To
	first, last time.Time
}

// Reconcile matches orders with the purchases of each tool (in the order given).
func Reconcile(file *Orders, tools map[string]*Purchases, names []string, opt Options) Result {
	l := &ledger{Orders: file, place: map[*Order][2]string{}}
	res := Result{InFile: len(file.List), NoID: len(file.NoID), NoIDLines: file.NoID[:min(len(file.NoID), max(opt.MaxItems, 0))], Findings: []Finding{}}
	cur := map[string]bool{}
	for i := range file.List {
		o := &file.List[i]
		if l.first.IsZero() || o.Created.Before(l.first) {
			l.first = o.Created
		}
		if o.Created.After(l.last) {
			l.last = o.Created
		}
		if (!opt.From.IsZero() && o.Created.Before(opt.From)) || (!opt.To.IsZero() && !o.Created.Before(opt.To)) {
			l.outsideTime++
			l.place[o] = [2]string{"window", ""}
			continue
		}
		if group, why := opt.aside(o); group != "" {
			l.place[o] = [2]string{group, why}
			if group == "excluded" {
				res.Excluded++
			}
			continue
		}
		l.kept = append(l.kept, o)
		if o.AmountNote == "" {
			res.Value.Add(o.Currency, o.Revenue)
		}
		if o.Currency != "" {
			cur[o.Currency] = true
		}
	}
	slices.SortStableFunc(l.kept, func(a, b *Order) int { return a.Created.Compare(b.Created) })
	res.Orders, res.Value = len(l.kept), res.Value.tidy()
	for c := range cur {
		res.Currencies = append(res.Currencies, c)
	}
	slices.Sort(res.Currencies)
	if n := len(l.kept); n > 0 {
		res.From, res.To = l.kept[0].Created, l.kept[n-1].Created
		res.Period = [2]string{res.From.Format(time.DateOnly), res.To.Format(time.DateOnly)}
	}
	res.Dimensions = []string{}
	for _, d := range []string{"device", "browser", "channel"} {
		if slices.ContainsFunc(l.kept, func(o *Order) bool { return o.dim(d) != "(unknown)" }) {
			res.Dimensions = append(res.Dimensions, d)
		}
	}
	for _, name := range names {
		d := l.compare(name, tools[name], res.Dimensions, opt)
		res.Destinations = append(res.Destinations, d)
		res.Findings = append(res.Findings, d.findings(opt)...)
	}
	if n := len(file.NoID); n > 0 {
		res.Findings = append(res.Findings, Finding{Severity: "warning", Kind: "rows_without_id",
			Text: fmt.Sprintf("%s of the orders file (line %s) %s no order id and %s left out.", count(n, "row"), lines(file.NoID), plural(n, "has", "have"), plural(n, "was", "were"))})
	}
	sev := map[string]int{"critical": 0, "serious": 1, "warning": 2}
	slices.SortStableFunc(res.Findings, func(a, b Finding) int { return cmp.Compare(sev[a.Severity], sev[b.Severity]) })
	return res
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func lines(ns []int) string {
	var out []string
	for _, n := range ns[:min(5, len(ns))] {
		out = append(out, fmt.Sprint(n))
	}
	if len(ns) > 5 {
		out = append(out, "...")
	}
	return strings.Join(out, ", ")
}

func (o *Order) id(col int) string {
	if col == 0 {
		return o.RawID
	}
	return o.OtherIDs[col-1]
}

// index finds orders by the ids of one column.
type index struct {
	col   int
	by    map[string][]*Order // normalised id
	zeros map[string][]*Order // without leading zeros
}

func (l *ledger) index(col int) *index {
	x := &index{col: col, by: map[string][]*Order{}, zeros: map[string][]*Order{}}
	for i := range l.List {
		o := &l.List[i]
		id := NormID(o.id(col))
		if id == "" {
			continue
		}
		x.by[id] = append(x.by[id], o)
		if z, ok := noZeros(id); ok {
			x.zeros[z] = append(x.zeros[z], o)
		}
	}
	return x
}

func noZeros(id string) (string, bool) {
	z := strings.TrimLeft(id, "0")
	return z, z != "" && strings.Trim(id, "0123456789") == ""
}

// find returns the one order of a purchase, or the orders it may belong to and why that is open.
func (x *index) find(h Hit) (o *Order, maybe []*Order, why string) {
	list := x.by[h.TxnID]
	if len(list) == 1 {
		return list[0], nil, ""
	}
	if len(list) > 1 {
		raw := strings.TrimSpace(h.RawTxnID)
		var same []*Order
		for _, o := range list {
			if o.id(x.col) == raw {
				same = append(same, o)
			}
		}
		if len(same) == 1 {
			return same[0], nil, ""
		}
		return nil, list, "two orders differ only in # or letter case"
	}
	if z, ok := noZeros(h.TxnID); ok {
		if list = x.zeros[z]; len(list) > 0 {
			return nil, list, "same number apart from leading zeros"
		}
	}
	return nil, nil, ""
}

// bestIndex takes the column whose ids the tool received: Shopify has "Name" and "Id", and either may be sent.
func (l *ledger) bestIndex(hits []Hit) *index {
	best, most := l.index(0), -1
	for col := range l.IDColumns {
		x := best
		if col > 0 {
			x = l.index(col)
		}
		found := map[string]bool{}
		for _, h := range hits {
			if h.TxnID != "" && len(x.by[h.TxnID]) > 0 {
				found[h.TxnID] = true
			}
		}
		if len(found) > most {
			best, most = x, len(found)
		}
	}
	return best
}

func (l *ledger) compare(name string, p *Purchases, dims []string, opt Options) (d Destination) {
	if p == nil {
		p = &Purchases{}
	}
	tool := DisplayName(name)
	d = Destination{Name: name, Hits: len(p.List), Segments: []Segment{}, Daily: []DayPoint{}}
	g := newGroups(tool, opt.MaxItems)
	g.loaded = p.Loaded
	d.loaded = p.Loaded
	defer func() { d.Groups = g.list() }()
	if !l.first.IsZero() {
		g.zone = l.first.Location()
	}
	d.gaps = l.notLoaded
	x := l.bestIndex(p.List)
	if x.col < len(l.IDColumns) {
		d.IDColumn = l.IDColumns[x.col]
	}

	// 1. By id, and by nothing else.
	got := map[*Order][]Hit{}
	maybe := map[*Order]string{}
	var v valuesOf
	if opt.Trace != nil && strings.EqualFold(name, "ga4") {
		defer func() { d.Trace = l.trace(opt.Trace, &d, p, x, got, maybe, v) }()
	}
	var alone []Hit // no single order
	for _, h := range p.List {
		if h.TxnID == "" {
			alone = append(alone, h)
		} else if o, close, why := x.find(h); o != nil {
			got[o] = append(got[o], h)
		} else {
			alone = append(alone, h)
			for _, o := range close {
				maybe[o] = why
			}
		}
	}
	shift := d.clock(l.kept, got, p, tool)

	// 2. The purchases that belong to no order that counts.
	unknown := map[string]bool{}
	var times []time.Time // of the purchases, matched or not
	for _, h := range p.List {
		if !h.Time.IsZero() {
			times = append(times, h.Time.Add(-shift))
		}
	}
	for _, h := range alone {
		_, close, why := x.find(h)
		switch {
		case l.otherDay(h, shift):
			d.OutsideHits++
			g.hit("outside", h, "")
		case h.TxnID == "":
			d.NoID++
			g.hit("no_id", h, "")
		case len(close) > 0:
			g.hit("undecided_hits", h, why)
		default:
			d.Orphans++
			if m := Mask(h.RawTxnID); !unknown[h.TxnID] {
				unknown[h.TxnID] = true
				d.unknownIDs = append(d.unknownIDs, m)
			}
			why := ""
			if strings.Contains(h.TxnID, "test") {
				why = "the id says it is a test"
			}
			g.hit("unknown", h, why)
		}
	}
	for i := range l.List {
		o := &l.List[i]
		at := l.place[o]
		switch at[0] {
		case "":
			continue
		case "window":
			for _, h := range got[o] {
				d.OutsideHits++
				g.hit("outside", h, "")
			}
			continue
		}
		d.standings = append(d.standings, standing{o, o.id(x.col), at[0]})
		g.order(at[0], o, o.id(x.col), "", at[1])
		for _, h := range got[o] {
			d.Excluded++
			g.hit("excluded_hits", h, at[1])
		}
	}

	slices.Sort(d.unknownIDs) // the same data gives the same words, in whatever order it came

	// 3. Without ids, or with ids of another kind, nothing can be said about single orders.
	inTime := len(p.List) - d.OutsideHits
	switch {
	case p.NoIDs:
		d.Locked = fmt.Sprintf("The %s file has no column with an order id.", tool)
	case inTime > 0 && d.NoID*2 > inTime:
		d.Locked = fmt.Sprintf("%d of %s in the %s file carry no order id.", d.NoID, count(inTime, "purchase"), tool)
	case len(got) == 0 && len(unknown) > 0 && len(unknown)*5 >= len(l.kept) && len(l.kept) > 0:
		d.Locked = fmt.Sprintf("None of the %s in the %s file is an order in the orders file. It may be another kind of number, or only tests.", count(len(unknown), "id"), tool)
	}
	d.steps("", "orders in the file", len(l.List))
	d.steps("", "outside the chosen days", -l.outsideTime)
	d.steps("excluded", "cancelled, refunded or test", -g.count("excluded"))
	d.steps("offsite", "not placed on the website", -g.count("offsite"))
	if d.Locked != "" {
		return d
	}

	// 4. The orders this file can be held to.
	var rest []*Order
	for _, o := range l.kept {
		if why := maybe[o]; why != "" && len(got[o]) == 0 {
			d.standings = append(d.standings, standing{o, o.id(x.col), "undecided"})
			g.order("undecided", o, o.id(x.col), "", why)
			continue
		}
		if p.tooRecent(o) {
			d.Pending++
			d.standings = append(d.standings, standing{o, o.id(x.col), "pending"})
			g.order("pending", o, o.id(x.col), "", map[bool]string{true: "already received", false: "not received yet"}[len(got[o]) > 0])
			continue
		}
		rest = append(rest, o)
	}
	d.Undecided = g.count("undecided")
	d.incomplete = p.Incomplete
	g.incomplete(p.Incomplete)
	rest, d.holes = notCovered(rest, func(o *Order) bool { return len(got[o]) > 0 }, times, p)
	for _, h := range d.holes {
		d.NotCompared += len(h.orders)
		for _, o := range h.orders {
			d.standings = append(d.standings, standing{o, o.id(x.col), h.group()})
			g.order(h.group(), o, o.id(x.col), "", h.why)
		}
	}
	d.Orders = len(rest)
	d.steps("undecided", "contradictory in the files", -d.Undecided)
	d.steps("pending", "too recent to judge", -d.Pending)
	d.steps("period", map[bool]string{true: "on days that were not loaded", false: "on days the file does not cover"}[p.Loaded], -g.count("period"))
	d.steps("period_open", "on days the file holds nothing from", -g.count("period_open"))
	d.steps("", "compared", d.Orders)

	// 5. Order by order.
	v = d.values(rest, got, opt)
	t := newTally(dims)
	rows := make([]placed, 0, len(rest))
	for _, o := range rest {
		hs := got[o]
		rows = append(rows, placed{o, len(hs) == 0})
		if len(hs) == 0 {
			d.Missing++
			d.standings = append(d.standings, standing{o, o.id(x.col), "missing"})
			g.order("missing", o, o.id(x.col), "", strings.Trim(strings.Join([]string{o.Device, o.Browser, o.Channel}, " · "), " ·"))
			t.add(o, false, false, false)
			continue
		}
		d.Matched++
		d.standings = append(d.standings, standing{o, o.id(x.col), received})
		if len(hs) > 1 {
			d.Duplicated++
			d.ExtraHits += len(hs) - 1
			for _, h := range hs[1:] {
				if h.HasValue {
					d.RepeatValue.Add(cmp.Or(h.Currency, o.Currency), h.Value)
				}
			}
			g.order("repeat", o, o.id(x.col), "", fmt.Sprintf("%d times", len(hs)))
		}
		h := hs[0]
		tracked := Amount{cmp.Or(h.Currency, o.Currency), h.Value}.String()
		wrong := true
		switch kind, why := v.judge(o, h); kind {
		case "no_value":
			d.NoValue++
			g.order("no_value", o, o.id(x.col), "", "")
		case "currency":
			d.CurrencyDiff++
			g.order("currency", o, o.id(x.col), tracked, "")
		case "value":
			d.ValueGap.Add(o.Currency, h.Value-o.amount(d.Basis))
			g.order("value", o, o.id(x.col), tracked, why)
		case "amount":
			d.ValueUnclear++
			wrong = false
			g.order("amount", o, o.id(x.col), tracked, why)
		case "refund":
			wrong = false
			g.order("refund", o, o.id(x.col), tracked, why)
		default:
			wrong = false
		}
		if wrong {
			d.Mismatched++
		}
		t.add(o, true, len(hs) > 1, wrong)
	}
	if m := g.by["missing"]; m != nil {
		d.MissingValue = slices.Clone(m.Value).tidy()
	}
	if m := g.by["value"]; m != nil {
		m.Why = strings.ReplaceAll(m.Why, "{basis}", BasisText(d.Basis))
	}
	d.RepeatValue, d.ValueGap = d.RepeatValue.tidy(), d.ValueGap.tidy()
	d.Match = wilson(d.Matched, d.Orders, opt.Z)
	t.finish(&d, opt)
	d.focus(rows, dims)
	return d
}

func (d *Destination) steps(key, text string, n int) {
	if n != 0 || key == "" && len(d.Steps) == 0 || text == "compared" {
		d.Steps = append(d.Steps, Step{key, text, n})
	}
}

// notLoaded says whether a day lies in a gap of the orders, or after the last day that was loaded.
func (l *ledger) notLoaded(day string) bool {
	if !l.Covers.known() || l.first.IsZero() {
		return false
	}
	t, err := time.ParseInLocation(time.DateOnly, day, l.first.Location())
	if err != nil {
		return false
	}
	noon := t.Add(12 * time.Hour)
	return noon.Before(l.Covers.From) || noon.After(l.Covers.To) || slices.ContainsFunc(l.Gaps, func(g Gap) bool { return g.has(noon) })
}

// otherDay says whether a purchase is from a day the orders file does not cover.
func (l *ledger) otherDay(h Hit, shift time.Duration) bool {
	if h.Time.IsZero() {
		return false
	}
	if l.Covers.known() && h.Precision != Day {
		at := h.Time.Add(-shift)
		return at.Before(l.Covers.From) || at.After(l.Covers.To) || slices.ContainsFunc(l.Gaps, func(g Gap) bool { return g.has(at) })
	}
	if l.first.IsZero() {
		return false
	}
	day := h.Time.Format(time.DateOnly)
	if h.Precision != Day {
		day = h.Time.Add(-shift).In(l.first.Location()).Format(time.DateOnly)
	}
	return day < l.first.Format(time.DateOnly) || day > l.last.Format(time.DateOnly)
}

// clock compares the times of orders with those of their purchases. A purchase is sent seconds after the order, so a
// steady difference of hours is a difference of time zones. It is returned, to compare days in one zone.
func (d *Destination) clock(orders []*Order, got map[*Order][]Hit, p *Purchases, tool string) time.Duration {
	var diffs []time.Duration
	days, other := 0, 0
	for _, o := range orders {
		hs := got[o]
		if len(hs) == 0 || hs[0].Time.IsZero() || o.Precision == Day {
			continue
		}
		if hs[0].Precision == Day {
			days++
			if hs[0].Time.Format(time.DateOnly) != o.Created.Format(time.DateOnly) {
				other++
			}
			continue
		}
		diffs = append(diffs, hs[0].Time.Sub(o.Created))
	}
	note := func(format string, a ...any) {
		d.notes = append(d.notes, Finding{Severity: "warning", Destination: d.Name, Kind: "clock", Text: fmt.Sprintf(format, a...)})
	}
	if days >= 20 && other*10 > days {
		note("%d of %s in %s are on another day than their order: its days begin at another hour than the shop's. Compare whole periods, not single days.", other, count(days, "purchase"), tool)
	}
	if len(diffs) < 5 {
		return 0
	}
	slices.Sort(diffs)
	mid := diffs[len(diffs)/2].Round(15 * time.Minute)
	near := 0
	for _, x := range diffs {
		if (x - mid).Abs() <= 30*time.Minute {
			near++
		}
	}
	if mid.Abs() < 45*time.Minute || mid.Abs() > 15*time.Hour || near*10 < len(diffs)*8 {
		return 0
	}
	h, way := mid.Hours(), "ahead of"
	if h < 0 {
		h, way = -h, "behind"
	}
	note("The times in the %s file are %g hours %s those of the orders: the two files are in different time zones. Days were compared with that difference taken out.", tool, h, way)
	return mid
}
