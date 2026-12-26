package recon

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

// valuesOf judges the amounts a tool received.
type valuesOf struct {
	opt    Options
	basis  string
	unlike map[string]string // currency: why the amounts of its orders cannot be compared
}

func comparable(o *Order, hs []Hit) bool {
	return len(hs) > 0 && hs[0].HasValue && o.AmountNote == "" && (hs[0].Currency == "" || o.Currency == "" || hs[0].Currency == o.Currency)
}

// partlyRefunded: the tool shows revenue after refunds, or with the refund booked in part.
func (opt Options) partlyRefunded(o *Order, tracked, real float64) bool {
	return o.Refunded > 0 && tracked < real && !(tracked < real-o.Refunded && opt.differs(tracked, real-o.Refunded))
}

func (opt Options) agrees(o *Order, h Hit, basis string) bool {
	real := o.amount(basis)
	return !opt.differs(h.Value, real) || opt.partlyRefunded(o, h.Value, real)
}

// values picks the amount most purchases agree with, and finds out per currency whether they agree with any. In doubt
// it follows the vendor: GA4 defines value without shipping and tax.
func (d *Destination) values(orders []*Order, got map[*Order][]Hit, opt Options) valuesOf {
	bases := []string{BasisTotal, BasisGoods, BasisTax, BasisShipping}
	if strings.EqualFold(d.Name, "ga4") {
		bases[0], bases[1] = bases[1], bases[0]
	}
	var list []*Order
	for _, o := range orders {
		d.goodsKnown = d.goodsKnown || o.HasGoods
		if comparable(o, got[o]) {
			list = append(list, o)
		}
	}
	if !d.goodsKnown {
		bases = []string{BasisTotal}
	}
	most := -1
	for _, b := range bases {
		n := 0
		for _, o := range list {
			if opt.agrees(o, got[o][0], b) {
				n++
			}
		}
		if n > most {
			d.Basis, most = b, n
		}
	}
	if b := opt.Basis[d.Name]; b != "" {
		d.Basis = b
	}
	v := valuesOf{opt: opt, basis: d.Basis, unlike: map[string]string{}}

	type seen struct {
		n, agree int
		ratios   []float64
	}
	by := map[string]*seen{}
	other := 0 // purchases whose amount is not the goods, where that makes a difference
	for _, o := range list {
		s := by[o.Currency]
		if s == nil {
			s = &seen{}
			by[o.Currency] = s
		}
		h := got[o][0]
		s.n++
		if opt.agrees(o, h, d.Basis) {
			s.agree++
			if o.HasGoods && opt.differs(o.amount(d.Basis), o.Goods) {
				other++
			}
		} else if real := o.amount(d.Basis); real > 0 {
			s.ratios = append(s.ratios, h.Value/real)
		}
	}
	note := func(severity, subject, format string, a ...any) {
		d.notes = append(d.notes, Finding{Severity: severity, Destination: d.Name, Kind: "value_definition", Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	tool := DisplayName(d.Name)
	for cur, s := range by {
		if s.n < 5 || s.agree*2 >= s.n {
			continue
		}
		of := count(s.n, "order")
		if cur != "" {
			of = strings.TrimSuffix(strings.TrimSuffix(of, "s"), " order") + " " + cur + " " + plural(s.n, "order", "orders")
		}
		if r, steady := steadyRatio(s.ratios); steady {
			v.unlike[cur] = fmt.Sprintf("about %s times the order, like the others", number(r))
			note("serious", cur, "The amounts of %s in %s are all about %s times the order: another currency (GA4 reports convert to the currency of the property) or another unit, such as cents. They were not compared one by one.", of, tool, number(r))
			continue
		}
		v.unlike[cur] = "most amounts fit no known definition"
		note("serious", cur, "Only %d of %s in %s carry an amount that fits the order: neither its goods, nor its total, nor either with tax or shipping. The value means something else there, so no single order is called wrong for it.", s.agree, of, tool)
	}
	if other >= 3 && strings.EqualFold(d.Name, "ga4") && d.Basis != BasisGoods {
		note("warning", "", "GA4 receives %s as the value. Google defines it as the goods without shipping and tax, so revenue in GA4 includes what other shops leave out.", BasisText(d.Basis))
	}
	slices.SortStableFunc(d.notes, func(a, b Finding) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Subject, b.Subject)) })
	return v
}

func number(r float64) string {
	if r >= 100 {
		whole, _, _ := strings.Cut(Money(math.Round(r)), ".")
		return whole
	}
	return fmt.Sprintf("%.3g", r)
}

// steadyRatio says whether nearly all are the same factor. Rates of exchange move a little from day to day.
func steadyRatio(ratios []float64) (float64, bool) {
	if len(ratios) == 0 {
		return 0, false
	}
	rs := slices.Clone(ratios)
	slices.Sort(rs)
	mid, near := rs[len(rs)/2], 0
	for _, r := range rs {
		if math.Abs(r-mid) <= 0.05*mid {
			near++
		}
	}
	return mid, mid > 0 && near*10 >= len(rs)*8
}

// judge says what is wrong with the amount of a purchase, by the key of the group it belongs to; "": nothing.
func (v valuesOf) judge(o *Order, h Hit) (kind, why string) {
	switch {
	case !h.HasValue:
		return "no_value", ""
	case h.Currency != "" && o.Currency != "" && h.Currency != o.Currency:
		return "currency", ""
	case o.AmountNote != "":
		return "amount", o.AmountNote
	case v.unlike[o.Currency] != "":
		return "amount", v.unlike[o.Currency]
	}
	real := o.amount(v.basis)
	if !v.opt.differs(h.Value, real) {
		return "", ""
	}
	if v.opt.partlyRefunded(o, h.Value, real) {
		return "refund", "refunded " + Amount{o.Currency, o.Refunded}.String()
	}
	return "value", Amount{o.Currency, h.Value - real}.signed()
}

func (a Amount) signed() string {
	if a.Value > 0 {
		return "+" + a.String()
	}
	return a.String()
}
