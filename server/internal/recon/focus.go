package recon

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// Focus is one place where more orders are missing than elsewhere, with how much it is about and when it happened.
// Places overlap (Safari and phone hold the same orders), so their numbers must not be added up.
type Focus struct {
	Dimension string `json:"dimension,omitempty"` // empty: all orders, in the days of Window
	Value     string `json:"value,omitempty"`
	Orders    int    `json:"orders"`
	Missing   int    `json:"missing"`
	// MissingValue is what the missing orders were worth to the shop. The shop has that money.
	MissingValue Sums `json:"missing_value"`
	// Extra is how many fewer would be missing if the rate were that of the other orders.
	Extra int `json:"extra"`
	// Window is set when the missing orders are packed into some days.
	Window *Window `json:"window,omitempty"`
	// Mostly is where the missing orders of these days are, if one place stands out among all orders of these days.
	Mostly *Share `json:"mostly,omitempty"`
	// Lines are the newest missing orders, by their line in the orders file, to follow one of them.
	Lines []int `json:"lines,omitempty"`
}

// Window is a run of days, first and last included.
type Window struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Open    bool   `json:"open"` // it reaches the last day that was compared
	Orders  int    `json:"orders"`
	Missing int    `json:"missing"`
}

// Share is one value of a dimension among some orders.
type Share struct {
	Dimension string `json:"dimension"`
	Value     string `json:"value"`
	Orders    int    `json:"orders"`
	Missing   int    `json:"missing"`
}

const (
	focusExtra = 5 // fewer orders than this are not worth sending anybody to
	// placeLLR is asked of a device, browser or channel. The 95% interval alone is not enough here: a tool has about a dozen
	// places, so one of them falls below it by chance now and then. This is about one false place in a hundred comparisons.
	placeLLR = 5
	focusLLR = 10 // how much better two rates must explain the days than one; high, because every run of days is tried
)

type placed struct {
	*Order
	missing bool
}

// logLik of k missing among n at their own rate.
func logLik(k, n int) float64 {
	if k == 0 || k == n {
		return 0
	}
	p := float64(k) / float64(n)
	return float64(k)*math.Log(p) + float64(n-k)*math.Log(1-p)
}

func extra(k, n, otherK, otherN int) float64 {
	return float64(k) - float64(n)*ratio(otherK, otherN)
}

// window finds the run of days that stands out most, if any does.
func window(rows []placed) *Window {
	byDay := map[string]*Window{}
	n, k := 0, 0
	for _, r := range rows {
		day := r.Created.Format(time.DateOnly)
		w := byDay[day]
		if w == nil {
			w = &Window{From: day, To: day}
			byDay[day] = w
		}
		w.Orders++
		n++
		if r.missing {
			w.Missing++
			k++
		}
	}
	days := make([]*Window, 0, len(byDay))
	for _, w := range byDay {
		days = append(days, w)
	}
	slices.SortFunc(days, func(a, b *Window) int { return cmp.Compare(a.From, b.From) })
	var best *Window
	top := float64(focusLLR)
	whole := logLik(k, n)
	for i := range days {
		in, ik := 0, 0
		for j := i; j < len(days); j++ {
			in += days[j].Orders
			ik += days[j].Missing
			if in == n || extra(ik, in, k-ik, n-in) < focusExtra {
				continue
			}
			if llr := logLik(ik, in) + logLik(k-ik, n-in) - whole; llr > top {
				top = llr
				best = &Window{From: days[i].From, To: days[j].To, Open: j == len(days)-1, Orders: in, Missing: ik}
			}
		}
	}
	return best
}

// mostly finds the place in which the missing orders of some days are packed. The best explanation wins: when a tag
// broke on phones, Safari is low as well, but phones explain more.
func mostly(rows []placed, dims []string) *Share {
	n, k := len(rows), 0
	by := map[[2]string]*Share{}
	var all []*Share
	for _, r := range rows {
		if r.missing {
			k++
		}
		for _, dm := range dims {
			key := [2]string{dm, r.dim(dm)}
			s := by[key]
			if s == nil {
				s = &Share{Dimension: dm, Value: key[1]}
				by[key] = s
				all = append(all, s)
			}
			s.Orders++
			if r.missing {
				s.Missing++
			}
		}
	}
	var best *Share
	top := float64(focusLLR)
	for _, s := range all {
		if s.Orders == n || extra(s.Missing, s.Orders, k-s.Missing, n-s.Orders) < focusExtra {
			continue
		}
		if llr := logLik(s.Missing, s.Orders) + logLik(k-s.Missing, n-s.Orders) - logLik(k, n); llr > top {
			top, best = llr, s
		}
	}
	return best
}

func (f *Focus) fill(rows []placed) {
	var in []*Order
	for _, r := range rows {
		f.Orders++
		if !r.missing {
			continue
		}
		f.Missing++
		if r.AmountNote == "" {
			f.MissingValue.Add(r.Currency, r.Revenue)
		}
		day := r.Created.Format(time.DateOnly)
		if r.Line > 0 && (f.Window == nil || day >= f.Window.From && day <= f.Window.To) {
			in = append(in, r.Order)
		}
	}
	f.MissingValue = f.MissingValue.tidy()
	slices.SortStableFunc(in, func(a, b *Order) int { return b.Created.Compare(a.Created) })
	for _, o := range in[:min(3, len(in))] {
		f.Lines = append(f.Lines, o.Line)
	}
}

// focus ranks the places by the orders that would not be missing otherwise. A place that is low only because of its
// mix with another one is left to that one.
func (d *Destination) focus(rows []placed, dims []string) {
	if d.incomplete != "" || d.Missing < focusExtra {
		return
	}
	if w := window(rows); w != nil {
		f := Focus{Window: w, Extra: int(math.Round(extra(w.Missing, w.Orders, d.Missing-w.Missing, d.Orders-w.Orders)))}
		inside := slices.DeleteFunc(slices.Clone(rows), func(r placed) bool {
			day := r.Created.Format(time.DateOnly)
			return day < w.From || day > w.To
		})
		f.fill(inside)
		f.Mostly = mostly(inside, dims)
		d.Focus = append(d.Focus, f)
	}
	for _, s := range d.Segments {
		if !slices.Contains(s.Flags, "low_match") || s.ExplainedBy != "" {
			continue
		}
		missing := s.Orders - s.Match.K
		more := extra(missing, s.Orders, d.Missing-missing, d.Orders-s.Orders)
		if more < focusExtra || logLik(missing, s.Orders)+logLik(d.Missing-missing, d.Orders-s.Orders)-logLik(d.Missing, d.Orders) < placeLLR {
			continue
		}
		own := slices.DeleteFunc(slices.Clone(rows), func(r placed) bool { return r.dim(s.Dimension) != s.Value })
		f := Focus{Dimension: s.Dimension, Value: s.Value, Extra: int(math.Round(more)), Window: window(own)}
		f.fill(own)
		d.Focus = append(d.Focus, f)
	}
	slices.SortStableFunc(d.Focus, func(a, b Focus) int { return cmp.Compare(b.Extra, a.Extra) })
}
