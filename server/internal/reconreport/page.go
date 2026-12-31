// Package reconreport renders the reconciliation and anomaly results as one self-contained HTML
// report (inline SVG charts with hover, table views, light and dark mode) plus JSON.
package reconreport

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/anomaly"
	"tagproof/server/internal/recon"
)

//go:embed libre-franklin-latin.woff2
var fontFile []byte

type Report struct {
	Title     string          `json:"title"`
	Generated time.Time       `json:"generated"`
	Recon     *recon.Result   `json:"reconciliation,omitempty"`
	Anomaly   *anomaly.Result `json:"anomalies,omitempty"`
	Notes     []string        `json:"notes,omitempty"`
}

type class struct{ Key, Title string }

// Classes are the kinds of exceptions, in the order they are shown.
var Classes = []class{{recon.Check, "needs a look"}, {recon.Unclear, "not clear from the files"}, {recon.Explained, "explained"}}

var destLabel = map[string]string{"ga4": "GA4", "meta": "Meta", "tiktok": "TikTok", "ads": "Google Ads"}

func label(d string) string {
	if l, ok := destLabel[strings.ToLower(d)]; ok {
		return l
	}
	return d
}

// safeVar keeps only CSS custom property names of our own palette.
func safeVar(v string) string {
	for _, ok := range append(seriesVars, "--text-secondary", "--band", "--critical") {
		if v == ok {
			return v
		}
	}
	return "--text-secondary"
}

func pct(v float64) string { return fmt.Sprintf("%.1f%%", v*100) }

var flagText = map[string]string{"low_match": "low coverage", "high_duplicates": "more duplicates", "high_mismatch": "wrong values"}

// dailyChart: match rate per day, one line per destination.
func dailyChart(r *recon.Result) string {
	labels := []string{} // files may cover different days
	for _, d := range r.Destinations {
		for _, p := range d.Daily {
			labels = append(labels, p.Day)
		}
	}
	slices.Sort(labels)
	labels = slices.Compact(labels)
	if len(labels) < 2 {
		return ""
	}
	c := lineChart{ID: "daily-match", Title: "Share of orders each tool received, per day", Labels: labels, Format: "pct", YMax: 1, Shade: [2]int{-1, -1}}
	lo := 1.0
	for i, d := range r.Destinations {
		if i >= len(seriesVars) {
			break
		}
		byDay := map[string]float64{}
		for _, p := range d.Daily {
			byDay[p.Day] = p.Rate
		}
		s := lineSeries{Name: label(d.Name), Color: seriesVars[i]}
		for _, l := range labels {
			v, ok := byDay[l]
			if !ok {
				v = math.NaN()
			}
			s.Values = append(s.Values, v)
			if ok {
				lo = math.Min(lo, v)
			}
		}
		c.Series = append(c.Series, s)
	}
	c.YMin = math.Max(0, math.Floor(lo*10-0.5)/10)
	return c.render()
}

// incidentChart: the series around one incident, with the expected band.
func incidentChart(i int, inc anomaly.Incident, res *anomaly.Result) string {
	var s *anomaly.Series
	for k := range res.Series {
		if res.Series[k].Name == inc.Series {
			s = &res.Series[k]
		}
	}
	if s == nil {
		return ""
	}
	start, end := -1, -1
	for k, p := range s.Points {
		if p.Day == inc.Start {
			start = k
		}
		if p.Day == inc.End {
			end = k
		}
	}
	from, to := max(0, start-21), min(len(s.Points), end+8)
	pts := s.Points[from:to]
	c := lineChart{ID: fmt.Sprintf("incident-%d", i), Labels: nil, Format: "num", Width: 760, Height: 220, Shade: [2]int{start - from, end - from + 1}}
	if s.Kind == "ratio" {
		c.Format = "ratio"
	}
	actual := lineSeries{Name: "Actual", Color: "--series-1"}
	expected := lineSeries{Name: "Expected", Muted: true, Dashed: true}
	lo, hi := math.Inf(1), math.Inf(-1)
	for k, p := range pts {
		c.Labels = append(c.Labels, p.Day)
		actual.Values = append(actual.Values, p.Value)
		lo, hi = math.Min(lo, p.Value), math.Max(hi, p.Value)
		if p.Judged {
			expected.Values = append(expected.Values, p.Expected)
			c.BandLo = append(c.BandLo, p.Lo)
			c.BandHi = append(c.BandHi, p.Hi)
			lo, hi = math.Min(lo, p.Lo), math.Max(hi, p.Hi)
		} else {
			expected.Values = append(expected.Values, math.NaN())
			c.BandLo = append(c.BandLo, math.NaN())
			c.BandHi = append(c.BandHi, math.NaN())
		}
		if p.Flag != "" {
			lbl := ""
			if p.Day == inc.Start {
				lbl = fmt.Sprintf("%+.0f%%", inc.Change*100)
			}
			c.Markers = append(c.Markers, marker{Index: k, Label: lbl, Below: p.Flag == "drop"})
		}
	}
	pad := (hi - lo) * 0.15
	c.YMin, c.YMax = math.Max(0, lo-pad), hi+pad
	c.Series = []lineSeries{actual, expected}
	c.Title = fmt.Sprintf("%s: %s, %s", inc.Series, directionText(inc), period(inc.Start, inc.End))
	return c.render()
}

func directionText(i anomaly.Incident) string {
	if i.Direction == "drop" {
		return fmt.Sprintf("%.0f%% below expected", -i.Change*100)
	}
	return fmt.Sprintf("%.0f%% above expected", i.Change*100)
}

func period(a, b string) string {
	if a == b {
		return shortDate(a)
	}
	return shortDate(a) + " – " + shortDate(b)
}

type segRow struct {
	Value    string
	Orders   int
	Cells    []segCell
	Explains string
}

type segCell struct {
	Rate     float64
	Overall  float64
	Lo, Hi   float64
	Color    string
	Flags    []string
	Explain  string
	Dup, Mis float64
}

type segTable struct {
	Dimension string
	Dests     []string
	Rows      []segRow
}

func segmentTables(r *recon.Result) []segTable {
	var out []segTable
	for _, dim := range r.Dimensions {
		t := segTable{Dimension: dim}
		order := []string{}
		rows := map[string]*segRow{}
		for di, d := range r.Destinations {
			t.Dests = append(t.Dests, label(d.Name))
			for _, s := range d.Segments {
				if s.Dimension != dim {
					continue
				}
				row := rows[s.Value]
				if row == nil {
					row = &segRow{Value: s.Value, Orders: s.Orders, Cells: make([]segCell, len(r.Destinations))}
					rows[s.Value] = row
					order = append(order, s.Value)
				}
				row.Orders = max(row.Orders, s.Orders)
				cell := segCell{Rate: s.Match.P, Overall: d.Match.P, Lo: s.Match.Lo, Hi: s.Match.Hi, Color: seriesVars[min(di, len(seriesVars)-1)],
					Dup: s.Duplicate.P, Mis: s.Mismatch.P}
				for _, f := range s.Flags {
					if f == "low_match" && s.ExplainedBy != "" {
						cell.Explain = "explained by " + s.ExplainedBy + " mix"
						continue
					}
					cell.Flags = append(cell.Flags, flagText[f])
				}
				row.Cells[di] = cell
			}
		}
		for _, v := range order {
			t.Rows = append(t.Rows, *rows[v])
		}
		out = append(out, t)
	}
	return out
}

func sevIcon(s string) template.HTML {
	switch s {
	case "critical":
		return `<span class="sev critical">✖ Critical</span>`
	case "serious":
		return `<span class="sev serious">▲ Serious</span>`
	}
	return `<span class="sev warning">● Warning</span>`
}

// Render writes the HTML report.
func Render(w io.Writer, r Report) error {
	data := map[string]any{"R": r, "Generated": r.Generated.Format("2006-01-02 15:04")}
	if r.Recon != nil {
		data["Daily"] = template.HTML(dailyChart(r.Recon))
		data["Segments"] = segmentTables(r.Recon)
	}
	if r.Anomaly != nil {
		var charts []template.HTML
		for i, inc := range r.Anomaly.Incidents {
			if i >= 8 {
				break
			}
			charts = append(charts, template.HTML(incidentChart(i, inc, r.Anomaly)))
		}
		data["IncidentCharts"] = charts
		judged, series := 0, 0
		for _, s := range r.Anomaly.Series {
			series++
			for _, p := range s.Points {
				if p.Judged {
					judged++
				}
			}
		}
		data["Judged"], data["SeriesCount"] = judged, series
	}
	return page.Execute(w, data)
}

var page = template.Must(template.New("report").Funcs(template.FuncMap{
	"pct":   pct,
	"inc":   func(i int) int { return i + 1 },
	"label": label,
	"sev":   sevIcon,
	"width": func(v float64) string { return fmt.Sprintf("%.1f%%", math.Max(0, math.Min(1, v))*100) },
	// Styles are built from numbers and fixed variable names only, so marking them safe is sound.
	"barstyle": func(v float64, colorVar string) template.CSS {
		return template.CSS(fmt.Sprintf("width:%.1f%%;background:var(%s)", math.Max(0, math.Min(1, v))*100, safeVar(colorVar)))
	},
	"leftstyle": func(v float64) template.CSS {
		return template.CSS(fmt.Sprintf("left:%.1f%%", math.Max(0, math.Min(1, v))*100))
	},
	"swatch":  func(i int) template.CSS { return template.CSS(fmt.Sprintf("background:var(--series-%d)", i+1)) },
	"neg":     func(n int) int { return -n },
	"lower":   func(s string) string { return strings.ToLower(s[:1]) + s[1:] },
	"classes": func() []class { return Classes },
	"first":   func(items []recon.Item) []recon.Item { return items[:min(len(items), 100)] },
	"num":     func(v int) string { return groupThousands(float64(v)) },
	"period":  period,
	"day": func(s string) string {
		t, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return s
		}
		return t.Format("2 Jan 2006")
	},
	"dir": directionText,
	"fmtv": func(kind string, v float64) string {
		if kind == "ratio" {
			return fmt.Sprintf("%.3f", v)
		}
		return groupThousands(math.Round(v))
	},
	"title":  func(s string) string { return strings.ToUpper(s[:1]) + s[1:] },
	"has":    func(xs []string, x string) bool { return slices.Contains(xs, x) },
	"script": func() template.JS { return template.JS(hoverScript) },
	"font": func() template.CSS { // a report is one file, so it carries its font
		return template.CSS(`@font-face{font-family:"Libre Franklin";src:url("data:font/woff2;base64,` + base64.StdEncoding.EncodeToString(fontFile) + `") format("woff2");font-weight:100 900}`)
	},
}).Parse(pageHTML))
