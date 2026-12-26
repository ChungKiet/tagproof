package reconreport

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"
	"time"
)

// Series colours are CSS variables (validated reference palette, light + dark): see style in page.go.
var seriesVars = []string{"--series-1", "--series-2", "--series-3"}

type lineSeries struct {
	Name   string
	Color  string // CSS variable name
	Values []float64
	Dashed bool
	Muted  bool // reference line (expected): text-secondary colour, no end label
}

type marker struct {
	Index int
	Label string
	Below bool
}

type lineChart struct {
	ID      string
	Title   string
	Labels  []string // ISO dates
	Series  []lineSeries
	BandLo  []float64
	BandHi  []float64
	Markers []marker
	Shade   [2]int // index range to shade (incident window), -1 for none
	YMin    float64
	YMax    float64
	Format  string // pct | num | ratio
	Width   int
	Height  int
}

func fmtVal(f string, v float64) string {
	if math.IsNaN(v) {
		return "–"
	}
	switch f {
	case "pct":
		return fmt.Sprintf("%.1f%%", v*100)
	case "ratio":
		return fmt.Sprintf("%.3f", v)
	}
	if math.Abs(v) >= 1000 {
		return groupThousands(math.Round(v))
	}
	return fmt.Sprintf("%.0f", v)
}

func groupThousands(v float64) string {
	s := fmt.Sprintf("%.0f", math.Abs(v))
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if v < 0 {
		return "-" + b.String()
	}
	return b.String()
}

// niceTicks returns ~n round tick values covering [lo, hi].
func niceTicks(lo, hi float64, n int) []float64 {
	if hi <= lo {
		hi = lo + 1
	}
	raw := (hi - lo) / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	var out []float64
	for v := math.Ceil(lo/step) * step; v <= hi+step*1e-9; v += step {
		out = append(out, math.Round(v/step)*step)
	}
	return out
}

func shortDate(iso string) string {
	t, err := time.Parse(time.DateOnly, iso)
	if err != nil {
		return iso
	}
	return t.Format("Jan 2")
}

// render draws the chart as inline SVG plus the data the hover script reads.
func (c lineChart) render() string {
	W, H := c.Width, c.Height
	if W == 0 {
		W = 760
	}
	if H == 0 {
		H = 240
	}
	const L, R, T, B = 52, 96, 14, 30
	n := len(c.Labels)
	if n < 2 {
		return ""
	}
	pw, ph := float64(W-L-R), float64(H-T-B)
	x := func(i int) float64 { return float64(L) + float64(i)*pw/float64(n-1) }
	y := func(v float64) float64 { return float64(T) + (c.YMax-v)/(c.YMax-c.YMin)*ph }

	var b strings.Builder
	fmt.Fprintf(&b, `<figure class="chart" id="%s"><figcaption>%s</figcaption><div class="plot"><svg viewBox="0 0 %d %d" role="img" aria-label="%s">`,
		c.ID, html.EscapeString(c.Title), W, H, html.EscapeString(c.Title))

	if c.Shade[1] > c.Shade[0] {
		x0, x1 := x(c.Shade[0])-pw/float64(n-1)/2, x(c.Shade[1]-1)+pw/float64(n-1)/2
		fmt.Fprintf(&b, `<rect class="shade" x="%.1f" y="%d" width="%.1f" height="%.1f"/>`, math.Max(float64(L), x0), T, math.Min(float64(W-R), x1)-math.Max(float64(L), x0), ph)
	}
	for _, t := range niceTicks(c.YMin, c.YMax, 4) {
		if t < c.YMin-1e-9 || t > c.YMax+1e-9 {
			continue
		}
		fmt.Fprintf(&b, `<line class="grid" x1="%d" x2="%d" y1="%.1f" y2="%.1f"/><text class="tick" x="%d" y="%.1f" text-anchor="end" dy="0.32em">%s</text>`,
			L, W-R, y(t), y(t), L-8, y(t), fmtTick(c.Format, t))
	}
	// x labels: weekly (Mondays) for long ranges, otherwise every few days
	every := 7
	if n <= 21 {
		every = 3
	}
	for i, l := range c.Labels {
		t, _ := time.Parse(time.DateOnly, l)
		if (n > 21 && t.Weekday() == time.Monday) || (n <= 21 && i%every == 0) {
			fmt.Fprintf(&b, `<text class="tick" x="%.1f" y="%d" text-anchor="middle">%s</text>`, x(i), H-8, shortDate(l))
		}
	}
	if c.BandLo != nil {
		var top, bot []string
		for i := range c.Labels {
			if !math.IsNaN(c.BandLo[i]) && !math.IsNaN(c.BandHi[i]) {
				top = append(top, fmt.Sprintf("%.1f,%.1f", x(i), y(math.Min(c.BandHi[i], c.YMax))))
				bot = append([]string{fmt.Sprintf("%.1f,%.1f", x(i), y(math.Max(c.BandLo[i], c.YMin)))}, bot...)
			}
		}
		if len(top) > 1 {
			fmt.Fprintf(&b, `<polygon class="band" points="%s %s"/>`, strings.Join(top, " "), strings.Join(bot, " "))
		}
	}
	type endLabel struct {
		y     float64
		text  string
		color string
	}
	var ends []endLabel
	for _, s := range c.Series {
		var d strings.Builder
		pen := false
		last := -1
		for i, v := range s.Values {
			if math.IsNaN(v) {
				pen = false
				continue
			}
			cmd := "L"
			if !pen {
				cmd = "M"
			}
			fmt.Fprintf(&d, "%s%.1f,%.1f", cmd, x(i), y(v))
			pen, last = true, i
		}
		cls := "line"
		style := fmt.Sprintf("stroke:var(%s)", s.Color)
		if s.Muted {
			cls, style = "line muted", ""
		}
		if s.Dashed {
			cls += " dashed"
		}
		fmt.Fprintf(&b, `<path class="%s" style="%s" d="%s"/>`, cls, style, d.String())
		if last >= 0 && !s.Muted {
			ends = append(ends, endLabel{y(s.Values[last]), s.Name, s.Color})
		}
	}
	// direct labels at line ends, nudged apart
	for i := range ends {
		for j := 0; j < i; j++ {
			if math.Abs(ends[i].y-ends[j].y) < 14 {
				if ends[i].y >= ends[j].y {
					ends[i].y = ends[j].y + 14
				} else {
					ends[i].y = ends[j].y - 14
				}
			}
		}
		fmt.Fprintf(&b, `<line class="swatch" style="stroke:var(%s)" x1="%d" x2="%d" y1="%.1f" y2="%.1f"/><text class="endlabel" x="%d" y="%.1f" dy="0.32em">%s</text>`,
			ends[i].color, W-R+6, W-R+16, ends[i].y, ends[i].y, W-R+20, ends[i].y, html.EscapeString(ends[i].text))
	}
	for _, m := range c.Markers {
		if m.Index < 0 || m.Index >= n {
			continue
		}
		v := c.Series[0].Values[m.Index]
		if math.IsNaN(v) {
			continue
		}
		fmt.Fprintf(&b, `<circle class="flag" cx="%.1f" cy="%.1f" r="5"/>`, x(m.Index), y(v))
		if m.Label != "" {
			ly := math.Max(float64(T)+10, y(v)-12) // spikes: label above the point
			if m.Below {
				ly = math.Min(float64(H-B)-4, y(v)+20) // drops: below, away from the line
			}
			fmt.Fprintf(&b, `<text class="flaglabel" x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, x(m.Index), ly, html.EscapeString(m.Label))
		}
	}
	fmt.Fprintf(&b, `<line class="cross" x1="0" x2="0" y1="%d" y2="%d" visibility="hidden"/>`, T, H-B)
	fmt.Fprintf(&b, `<rect class="hit" x="%d" y="%d" width="%.1f" height="%.1f"/>`, L, T, pw, ph)
	b.WriteString(`</svg><div class="tip" hidden></div></div>`)

	// hover data and table view
	type sJSON struct {
		Name   string     `json:"name"`
		Color  string     `json:"color"`
		Values []*float64 `json:"values"`
	}
	data := struct {
		Labels []string `json:"labels"`
		Series []sJSON  `json:"series"`
		Format string   `json:"format"`
		Left   int      `json:"left"`
		Width  float64  `json:"width"`
		Total  int      `json:"total"`
	}{Labels: c.Labels, Format: c.Format, Left: L, Width: pw, Total: W}
	for _, s := range c.Series {
		js := sJSON{Name: s.Name, Color: s.Color}
		if s.Muted {
			js.Color = "--text-secondary"
		}
		for _, v := range s.Values {
			if math.IsNaN(v) {
				js.Values = append(js.Values, nil)
			} else {
				vv := v
				js.Values = append(js.Values, &vv)
			}
		}
		data.Series = append(data.Series, js)
	}
	j, _ := json.Marshal(data)
	fmt.Fprintf(&b, `<script type="application/json" class="chart-data">%s</script>`, strings.ReplaceAll(string(j), "</", `<\/`))

	b.WriteString(`<details class="tableview"><summary>Show data table</summary><table><thead><tr><th>Day</th>`)
	for _, s := range c.Series {
		fmt.Fprintf(&b, `<th class="num">%s</th>`, html.EscapeString(s.Name))
	}
	b.WriteString(`</tr></thead><tbody>`)
	for i, l := range c.Labels {
		fmt.Fprintf(&b, `<tr><td>%s</td>`, l)
		for _, s := range c.Series {
			fmt.Fprintf(&b, `<td class="num">%s</td>`, fmtVal(c.Format, s.Values[i]))
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</tbody></table></details></figure>`)
	return b.String()
}

func fmtTick(f string, v float64) string {
	switch f {
	case "pct":
		return fmt.Sprintf("%.0f%%", v*100)
	case "ratio":
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
	}
	if v >= 1000 {
		return fmt.Sprintf("%.0fk", v/1000)
	}
	return fmt.Sprintf("%.0f", v)
}

// hoverScript drives crosshair + tooltip for every chart on the page.
const hoverScript = `
function openGroup() { var d = location.hash.length > 1 && document.getElementById(decodeURIComponent(location.hash.slice(1))); if (d && d.tagName === 'DETAILS') { d.open = true; d.scrollIntoView(); } }
addEventListener('hashchange', openGroup); openGroup();
document.querySelectorAll('figure.chart').forEach(function (fig) {
  var data = JSON.parse(fig.querySelector('.chart-data').textContent);
  var svg = fig.querySelector('svg'), hit = svg.querySelector('.hit'), cross = svg.querySelector('.cross'), tip = fig.querySelector('.tip');
  var n = data.labels.length;
  function fmt(v) {
    if (v === null) return '–';
    if (data.format === 'pct') return (v * 100).toFixed(1) + '%';
    if (data.format === 'ratio') return v.toFixed(3);
    return Math.round(v).toLocaleString('en-US');
  }
  function show(ev) {
    var box = svg.getBoundingClientRect(), scale = box.width / data.total;
    var px = (ev.clientX - box.left) / scale;
    var i = Math.max(0, Math.min(n - 1, Math.round((px - data.left) / data.width * (n - 1))));
    var x = data.left + i * data.width / (n - 1);
    cross.setAttribute('x1', x); cross.setAttribute('x2', x); cross.setAttribute('visibility', 'visible');
    var html = '<b>' + data.labels[i] + '</b>';
    data.series.forEach(function (s) {
      html += '<div><i style="background:var(' + s.color + ')"></i>' + s.name + '<span>' + fmt(s.values[i]) + '</span></div>';
    });
    tip.innerHTML = html; tip.hidden = false;
    var left = x * scale + 12;
    if (left + tip.offsetWidth > box.width) left = x * scale - tip.offsetWidth - 12;
    tip.style.left = left + 'px'; tip.style.top = '8px';
  }
  hit.addEventListener('mousemove', show);
  hit.addEventListener('mouseleave', function () { cross.setAttribute('visibility', 'hidden'); tip.hidden = true; });
});`
