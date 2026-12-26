package recon

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// An order can only be missing from a tool's file if the file covers its day. Files end early, begin late, and lack
// days in the middle when an export or a download broke off.

// hole is a run of orders from a time the file holds nothing from.
type hole struct {
	orders []*Order
	known  bool // the file does not cover it; otherwise either that, or the tool recorded nothing
	why    string
	at     int // -1 at the start, 1 at the end, 0 in between
}

func (h hole) group() string {
	if h.known {
		return "period"
	}
	return "period_open"
}

func (h hole) when() string {
	first, last := h.orders[0].Created.Format(time.DateOnly), h.orders[len(h.orders)-1].Created.Format(time.DateOnly)
	switch {
	case h.at < 0:
		return "up to " + last
	case h.at > 0:
		return "from " + first
	case first == last:
		return "on " + first
	}
	return "between " + first + " and " + last
}

func (d *Destination) holesOf(group string) (n int, when string) {
	var parts []string
	for _, h := range d.holes {
		if h.group() == group {
			n += len(h.orders)
			parts = append(parts, h.when())
		}
	}
	if len(parts) > 4 {
		parts = append(parts[:3], fmt.Sprintf("%d more times", len(parts)-3))
	}
	return n, strings.Join(parts, ", ")
}

const slack = 24 * time.Hour // dates without a time, and time zones

// notCovered takes out the orders of times that a file holds nothing from. orders are sorted by time; an order the file
// does hold is never taken out. times are those of all its purchases.
func notCovered(orders []*Order, received func(*Order) bool, times []time.Time, p *Purchases) (rest []*Order, holes []hole) {
	n, matched := len(orders), 0
	for _, o := range orders {
		if received(o) {
			matched++
		}
	}
	early, late := ends(orders, received, matched, times, p.Covers)
	if early > 0 {
		holes = append(holes, hole{orders: orders[:early], known: p.Covers.known(), at: -1})
	}
	rest = slices.Clone(orders[early : n-late])
	var inner []hole
	switch {
	case len(p.Gaps) > 0:
		rest, inner = inGaps(rest, received, p.Gaps)
	case !p.Covers.known() && matched > 0:
		rest, inner = silent(rest, received, times)
	}
	holes = append(holes, inner...)
	if late > 0 {
		holes = append(holes, hole{orders: orders[n-late:], known: p.Covers.known(), at: 1})
	}
	return rest, holes
}

func inGaps(orders []*Order, received func(*Order) bool, gaps []Gap) (rest []*Order, holes []hole) {
	in := make([][]*Order, len(gaps))
	for _, o := range orders {
		i := -1
		if !received(o) {
			i = slices.IndexFunc(gaps, func(g Gap) bool { return !o.Created.Before(g.From) && o.Created.Before(g.To) })
		}
		if i < 0 {
			rest = append(rest, o)
		} else {
			in[i] = append(in[i], o)
		}
	}
	for i, os := range in {
		if len(os) > 0 {
			holes = append(holes, hole{orders: os, known: gaps[i].Why != "", why: gaps[i].Why})
		}
	}
	return rest, holes
}

// silent finds whole days without a single purchase in a file that does not say which days it covers. A few lost orders
// in a row are ordinary loss: a run counts only when the loss around it makes it all but impossible.
func silent(orders []*Order, received func(*Order) bool, times []time.Time) (rest []*Order, holes []hole) {
	type run struct{ from, to int } // [from, to)
	day := func(i int) string { return orders[i].Created.Format(time.DateOnly) }
	var runs []run
	inRuns := 0
	for i := 0; i < len(orders); i++ {
		if received(orders[i]) {
			continue
		}
		r := run{i, i}
		for r.to < len(orders) && !received(orders[r.to]) {
			r.to++
		}
		i = r.to
		// Does it hold every order of at least one day?
		whole := false
		for k := r.from; k < r.to && !whole; k++ {
			if k == 0 || day(k-1) != day(k) {
				e := k
				for e < len(orders) && day(e) == day(k) {
					e++
				}
				whole = e <= r.to
			}
		}
		first, last := orders[r.from].Created, orders[r.to-1].Created
		// Another purchase of that time, such as a test, shows that the file covers it.
		if r.to-r.from >= 5 && whole && !slices.ContainsFunc(times, func(t time.Time) bool { return t.After(first) && t.Before(last) }) {
			runs = append(runs, r)
			inRuns += r.to - r.from
		}
	}
	if len(runs) == 0 {
		return orders, nil
	}
	lost := 0
	for _, o := range orders {
		if !received(o) {
			lost++
		}
	}
	loss := float64(lost-inRuns) / float64(len(orders)-inRuns)
	at := 0
	for _, r := range runs {
		if math.Pow(loss, float64(r.to-r.from))*float64(len(orders)) >= 0.001 {
			continue
		}
		rest = append(rest, orders[at:r.from]...)
		holes = append(holes, hole{orders: orders[r.from:r.to]})
		at = r.to
	}
	return append(rest, orders[at:]...), holes
}

// ends counts the orders at the start and at the end that lie outside the time a file covers. An order the file does
// hold always ends the run.
func ends(orders []*Order, received func(*Order) bool, matched int, times []time.Time, span Span) (early, late int) {
	n := len(orders)
	run := func(at func(int) *Order, outside func(*Order) bool) int {
		k := 0
		for k < n && !received(at(k)) && outside(at(k)) {
			k++
		}
		return k
	}
	fromStart := func(i int) *Order { return orders[i] }
	fromEnd := func(i int) *Order { return orders[n-1-i] }
	if span.known() {
		early = run(fromStart, func(o *Order) bool { return o.Created.Before(span.From) })
		if early < n {
			late = run(fromEnd, func(o *Order) bool { return o.Created.After(span.To) })
		}
		return early, late
	}
	var lo, hi time.Time
	for _, t := range times {
		if lo.IsZero() || t.Before(lo) {
			lo = t
		}
		if t.After(hi) {
			hi = t
		}
	}
	if matched == 0 {
		if n > 0 && !lo.IsZero() && (lo.After(orders[n-1].Created.Add(slack)) || hi.Before(orders[0].Created.Add(-slack))) {
			return n, 0 // no day in common
		}
		return 0, 0
	}
	any := func(*Order) bool { return true }
	early, late = run(fromStart, any), run(fromEnd, any)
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
