// Package anomaly finds days when an event's volume, or a funnel ratio, breaks from its usual level.
//
// Method: each day is compared with the same weekday of the previous weeks (shops have strong weekly
// cycles); the expected value is their median, which outliers barely move. The spread comes from
// out-of-sample errors: for every day of the recent window, how far it was from what this same method
// predicted for it. Their median corrects the baseline for growth or decline, and their median absolute
// deviation is the spread, so it includes the baseline's own uncertainty. Floors: Poisson noise for
// counts and a share of the level for both. A day beyond Threshold is an anomaly; so is a run of
// SustainedDays beyond SustainedZ. Flagged days are replaced by their expected value before they serve
// as history, and consecutive flagged days in the same direction form one incident.
package anomaly

import (
	"cmp"
	"math"
	"slices"
	"time"
)

type Options struct {
	Weeks      int     // same-weekday history used for the baseline (default 4)
	MinHistory int     // same-weekday days of history required before a day is judged (default 4)
	Threshold  float64 // robust z-score that counts as an anomaly on its own (default 5)
	// A run of SustainedDays consecutive days beyond SustainedZ in the same direction is also an
	// anomaly (default 3 days beyond 2.5): a tag broken for a few days often hides in single-day noise.
	SustainedZ    float64
	SustainedDays int
	MinLevel      float64 // counts below this expected level are not judged (default 10)
	RelFloor      float64 // minimum spread as a share of the expected value (default 0.05)
}

func DefaultOptions() Options {
	return Options{Weeks: 4, MinHistory: 4, Threshold: 5, SustainedZ: 2.5, SustainedDays: 3, MinLevel: 10, RelFloor: 0.05}
}

type Point struct {
	Day      string  `json:"day"`
	Value    float64 `json:"value"`
	Expected float64 `json:"expected,omitempty"`
	Lo       float64 `json:"lo,omitempty"`
	Hi       float64 `json:"hi,omitempty"`
	Z        float64 `json:"z,omitempty"`
	Judged   bool    `json:"judged"`
	Flag     string  `json:"flag,omitempty"` // drop | spike
	Rule     string  `json:"rule,omitempty"` // single (one day beyond Threshold) | sustained (a run)
}

type Series struct {
	Name   string  `json:"name"`
	Kind   string  `json:"kind"` // count | ratio
	Points []Point `json:"points"`
}

type Incident struct {
	Series    string  `json:"series"`
	Kind      string  `json:"kind"`
	Direction string  `json:"direction"`
	Start     string  `json:"start"`
	End       string  `json:"end"`
	Days      int     `json:"days"`
	Actual    float64 `json:"actual"`   // sum (counts) or mean (ratios) over the incident
	Expected  float64 `json:"expected"` // same, for the baseline
	Change    float64 `json:"change"`   // actual/expected - 1
	PeakZ     float64 `json:"peak_z"`
}

type Result struct {
	Series    []Series   `json:"series"`
	Incidents []Incident `json:"incidents"`
}

func median(xs []float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// days returns every date from the first to the last key, so days with no events count as zero.
func days(m map[string]float64) []string {
	var min, max time.Time
	for k := range m {
		t, err := time.Parse(time.DateOnly, k)
		if err != nil {
			continue
		}
		if min.IsZero() || t.Before(min) {
			min = t
		}
		if t.After(max) {
			max = t
		}
	}
	var out []string
	if min.IsZero() {
		return out
	}
	for t := min; !t.After(max); t = t.AddDate(0, 0, 1) {
		out = append(out, t.Format(time.DateOnly))
	}
	return out
}

func judge(name, kind string, dayList []string, values map[string]float64, valid map[string]bool, opt Options) Series {
	s := Series{Name: name, Kind: kind}
	ok := func(i int) bool { return valid == nil || valid[dayList[i]] }
	// clean holds the values used as history: a flagged day is replaced by its expected value,
	// so a past outage does not drag next week's baseline down (and then look like a "spike").
	clean := make([]float64, len(dayList))
	window := 7 * opt.Weeks
	for i, day := range dayList {
		v := values[day]
		clean[i] = v
		p := Point{Day: day, Value: v}
		if !ok(i) {
			s.Points = append(s.Points, p)
			continue
		}
		var hist []float64
		for w := 1; w <= opt.Weeks; w++ {
			if j := i - 7*w; j >= 0 && ok(j) {
				hist = append(hist, clean[j])
			}
		}
		if len(hist) < opt.MinHistory {
			s.Points = append(s.Points, p)
			continue
		}
		base := median(hist)
		if base <= 0 || (kind == "count" && base < opt.MinLevel) {
			s.Points = append(s.Points, p)
			continue
		}
		// Spread and bias: for every recent day, how far it was from what this method would have
		// predicted for it (the median of its own earlier weekdays). These out-of-sample errors include
		// the baseline's own uncertainty and any growth or decline, pooled over the window.
		var resid []float64
		for j := max(0, i-window); j < i; j++ {
			if !ok(j) {
				continue
			}
			var prior []float64
			for w := 1; w <= opt.Weeks; w++ {
				if k := j - 7*w; k >= 0 && ok(k) {
					prior = append(prior, clean[k])
				}
			}
			if m := median(prior); len(prior) >= 2 && m > 0 {
				resid = append(resid, clean[j]/m-1)
			}
		}
		rel := opt.RelFloor
		if len(resid) >= 7 {
			// The median residual is the recent level shift (a growing shop sits above its
			// earlier weeks); correct the baseline by it, then measure the spread around it.
			mid := median(resid)
			base *= 1 + mid
			dev := make([]float64, len(resid))
			for k, r := range resid {
				dev[k] = math.Abs(r - mid)
			}
			rel = math.Max(rel, 1.4826*median(dev))
		}
		scale := rel * base
		if kind == "count" {
			scale = math.Max(scale, math.Sqrt(base))
		}
		p.Expected, p.Judged = base, true
		// Lo/Hi: the usual range (SustainedZ). A single day must go far past it (Threshold) to be
		// flagged alone; several days in a row just outside it are flagged together.
		p.Lo, p.Hi = math.Max(0, base-opt.SustainedZ*scale), base+opt.SustainedZ*scale
		p.Z = (v - base) / scale
		if p.Z <= -opt.Threshold {
			p.Flag = "drop"
		} else if p.Z >= opt.Threshold {
			p.Flag = "spike"
		}
		if p.Flag != "" {
			p.Rule = "single"
			clean[i] = base
		}
		s.Points = append(s.Points, p)
	}
	sustained(s.Points, opt)
	return s
}

// sustained flags runs of consecutive judged days beyond SustainedZ in the same direction.
func sustained(ps []Point, opt Options) {
	if opt.SustainedDays <= 0 {
		return
	}
	dir := func(p Point) string {
		switch {
		case !p.Judged:
			return ""
		case p.Z <= -opt.SustainedZ:
			return "drop"
		case p.Z >= opt.SustainedZ:
			return "spike"
		}
		return ""
	}
	for i := 0; i < len(ps); {
		d := dir(ps[i])
		j := i
		for j < len(ps) && d != "" && dir(ps[j]) == d {
			j++
		}
		if d != "" && j-i >= opt.SustainedDays {
			for k := i; k < j; k++ {
				if ps[k].Flag == "" {
					ps[k].Flag, ps[k].Rule = d, "sustained"
				}
			}
		}
		i = max(j, i+1)
	}
}

func incidents(s Series) []Incident {
	var out []Incident
	var cur *Incident
	var n int
	flush := func() {
		if cur == nil {
			return
		}
		if s.Kind == "ratio" {
			cur.Actual /= float64(n)
			cur.Expected /= float64(n)
		}
		if cur.Expected != 0 {
			cur.Change = cur.Actual/cur.Expected - 1
		}
		out = append(out, *cur)
		cur, n = nil, 0
	}
	for _, p := range s.Points {
		if p.Flag == "" || (cur != nil && cur.Direction != p.Flag) {
			flush()
		}
		if p.Flag == "" {
			continue
		}
		if cur == nil {
			cur = &Incident{Series: s.Name, Kind: s.Kind, Direction: p.Flag, Start: p.Day}
		}
		cur.End = p.Day
		cur.Days++
		n++
		cur.Actual += p.Value
		cur.Expected += p.Expected
		if math.Abs(p.Z) > math.Abs(cur.PeakZ) {
			cur.PeakZ = p.Z
		}
	}
	flush()
	return out
}

// DefaultRatios are funnel steps worth watching: a broken purchase tag shows up as a falling
// purchase / begin_checkout ratio even when traffic itself moves.
var DefaultRatios = [][2]string{{"purchase", "begin_checkout"}, {"begin_checkout", "add_to_cart"}, {"add_to_cart", "view_item"}}

// Detect judges every event series and every ratio whose two events are present.
// counts is events per day: counts[event]["2006-01-02"].
func Detect(counts map[string]map[string]float64, ratios [][2]string, opt Options) Result {
	all := map[string]float64{}
	for _, m := range counts {
		for d := range m {
			all[d] = 1
		}
	}
	dayList := days(all)
	var res Result
	names := make([]string, 0, len(counts))
	for n := range counts {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		s := judge(n, "count", dayList, counts[n], nil, opt)
		res.Series = append(res.Series, s)
		res.Incidents = append(res.Incidents, incidents(s)...)
	}
	for _, r := range ratios {
		num, den := counts[r[0]], counts[r[1]]
		if num == nil || den == nil {
			continue
		}
		vals, valid := map[string]float64{}, map[string]bool{}
		for _, d := range dayList {
			if den[d] >= opt.MinLevel {
				vals[d], valid[d] = num[d]/den[d], true
			}
		}
		s := judge(r[0]+" / "+r[1], "ratio", dayList, vals, valid, opt)
		res.Series = append(res.Series, s)
		res.Incidents = append(res.Incidents, incidents(s)...)
	}
	slices.SortStableFunc(res.Incidents, func(a, b Incident) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(math.Abs(b.PeakZ), math.Abs(a.PeakZ)))
	})
	return res
}
