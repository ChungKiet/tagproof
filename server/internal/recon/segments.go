package recon

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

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
	Dimension  string `json:"dimension"`
	Value      string `json:"value"`
	Orders     int    `json:"orders"`
	OrderValue Sums   `json:"order_value"`
	Match      Rate   `json:"match"`
	Duplicate  Rate   `json:"duplicate"` // share of matched orders sent more than once
	Mismatch   Rate   `json:"mismatch"`  // share of matched orders with a different value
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

type counts struct {
	n, matched, dup, mism int
	value                 Sums
}

// tally counts orders per value of each dimension, and per day.
type tally struct {
	dims []string
	seg  map[string]map[string]*counts
	days map[string]*DayPoint
	rows []*Order
}

func newTally(dims []string) *tally {
	t := &tally{dims: dims, seg: map[string]map[string]*counts{}, days: map[string]*DayPoint{}}
	for _, dm := range dims {
		t.seg[dm] = map[string]*counts{}
	}
	return t
}

func (t *tally) add(o *Order, matched, dup, mism bool) {
	one := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	for _, dm := range t.dims {
		a := t.seg[dm][o.dim(dm)]
		if a == nil {
			a = &counts{}
			t.seg[dm][o.dim(dm)] = a
		}
		a.n++
		a.matched += one(matched)
		a.dup += one(dup)
		a.mism += one(mism)
		if o.AmountNote == "" {
			a.value.Add(o.Currency, o.Revenue)
		}
	}
	t.rows = append(t.rows, o)
	day := o.Created.Format(time.DateOnly)
	p := t.days[day]
	if p == nil {
		p = &DayPoint{Day: day}
		t.days[day] = p
	}
	p.Orders++
	p.Matched += one(matched)
}

func (t *tally) finish(d *Destination, opt Options) {
	for _, p := range t.days {
		p.Rate = float64(p.Matched) / float64(p.Orders)
		d.Daily = append(d.Daily, *p)
	}
	slices.SortFunc(d.Daily, func(a, b DayPoint) int { return cmp.Compare(a.Day, b.Day) })
	overallDup := ratio(d.Duplicated, d.Matched)
	overallMism := ratio(d.Mismatched, d.Matched)
	for _, dm := range t.dims {
		var list []Segment
		for v, a := range t.seg[dm] {
			s := Segment{Dimension: dm, Value: v, Orders: a.n, OrderValue: a.value.tidy(),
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
		for _, other := range t.dims {
			if other == s.Dimension {
				continue
			}
			sum, n := 0.0, 0
			for _, r := range t.rows {
				if r.dim(s.Dimension) == s.Value {
					sum += rateOf[other][r.dim(other)]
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
