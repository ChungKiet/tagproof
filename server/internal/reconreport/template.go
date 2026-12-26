package reconreport

const pageHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.R.Title}}</title>
<style>
.viz-root{color-scheme:light;--surface-0:#f6f6f4;--surface-1:#ffffff;--text-primary:#191919;--text-secondary:#666666;--line:#e4e4e0;--grid:#ececea;
 --series-1:#257de0;--series-2:#f47230;--series-3:#00b894;--band:rgba(102,102,102,.13);--shade:rgba(220,60,61,.07);
 --good:#0aac23;--warning:#fbb315;--serious:#f18a59;--critical:#dc3c3d;--text-critical:#b3261e;--text-serious:#a8461a;--text-warning:#7a5600}
@media (prefers-color-scheme: dark){:root:where(:not([data-theme="light"])) .viz-root{color-scheme:dark;--surface-0:#111111;--surface-1:#191919;--text-primary:#efefef;--text-secondary:#9c9c9c;--line:#2c2c2c;--grid:#262626;
 --series-1:#338ced;--series-2:#e76624;--series-3:#00a888;--band:rgba(156,156,156,.16);--shade:rgba(220,60,61,.12);--text-critical:#ff8a80;--text-serious:#f6a77f;--text-warning:#fbc54a}}
:root[data-theme="dark"] .viz-root{color-scheme:dark;--surface-0:#111111;--surface-1:#191919;--text-primary:#efefef;--text-secondary:#9c9c9c;--line:#2c2c2c;--grid:#262626;
 --series-1:#338ced;--series-2:#e76624;--series-3:#00a888;--band:rgba(156,156,156,.16);--shade:rgba(220,60,61,.12);--text-critical:#ff8a80;--text-serious:#f6a77f;--text-warning:#fbc54a}
*{box-sizing:border-box}body{margin:0}
.viz-root{background:var(--surface-0);color:var(--text-primary);font:14px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;min-height:100vh}
main{max-width:1080px;margin:0 auto;padding:32px 24px 64px}
h1{font-size:24px;margin:0 0 4px}h2{font-size:17px;margin:40px 0 4px}h3{font-size:14px;margin:20px 0 8px}
.mute{color:var(--text-secondary)}p.lead{margin:0 0 8px;color:var(--text-secondary)}
.dest{margin:20px 0 0}.dest h3{margin:0 0 8px;display:flex;align-items:center;gap:8px}.dest h3 i{width:10px;height:10px;border-radius:2px;display:inline-block}
.tiles{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:12px}
.tile{background:var(--surface-1);border:1px solid var(--line);border-radius:10px;padding:14px 16px}
.tile b{display:block;font-size:24px;font-weight:650;font-variant-numeric:tabular-nums;letter-spacing:-.01em}.tile span{color:var(--text-secondary);font-size:13px}
.tile.hero b{font-size:32px}
ul.findings{list-style:none;padding:0;margin:12px 0 0;background:var(--surface-1);border:1px solid var(--line);border-radius:10px}
ul.findings li{padding:10px 16px;border-bottom:1px solid var(--line);display:grid;grid-template-columns:110px 60px 1fr;gap:8px;align-items:baseline}ul.findings li:last-child{border:0}
.sev{font-size:12px;font-weight:650;white-space:nowrap}.sev.critical{color:var(--text-critical)}.sev.serious{color:var(--text-serious)}.sev.warning{color:var(--text-warning)}
.chip{font-size:12px;color:var(--text-secondary)}
figure.chart{margin:12px 0 0;background:var(--surface-1);border:1px solid var(--line);border-radius:10px;padding:14px 16px 8px}
figure.chart figcaption{font-weight:600;margin-bottom:4px}
.plot{position:relative}svg{width:100%;height:auto;display:block;overflow:visible}
svg .grid{stroke:var(--grid);stroke-width:1}svg .tick{fill:var(--text-secondary);font-size:11px}
svg .line{fill:none;stroke-width:2;stroke-linejoin:round;stroke-linecap:round}svg .line.muted{stroke:var(--text-secondary);stroke-width:1.5}svg .dashed{stroke-dasharray:4 4}
svg .band{fill:var(--band)}svg .shade{fill:var(--shade)}
svg .swatch{stroke-width:2}svg .endlabel{fill:var(--text-primary);font-size:12px}
svg .flag{fill:var(--critical);stroke:var(--surface-1);stroke-width:2}svg .flaglabel{fill:var(--text-critical);font-size:11px;font-weight:650}
svg .cross{stroke:var(--text-secondary);stroke-width:1}svg .hit{fill:transparent;cursor:crosshair}
.tip{position:absolute;pointer-events:none;background:var(--surface-1);border:1px solid var(--line);border-radius:8px;padding:8px 10px;font-size:12px;box-shadow:0 4px 16px rgba(0,0,0,.12);min-width:150px}
.tip div{display:flex;align-items:center;gap:6px}.tip i{width:8px;height:8px;border-radius:2px}.tip span{margin-left:auto;padding-left:12px;font-variant-numeric:tabular-nums}
details.tableview{margin-top:4px}details summary{cursor:pointer;color:var(--text-secondary);font-size:12px}
table{width:100%;border-collapse:collapse;font-variant-numeric:tabular-nums}
th,td{text-align:left;padding:7px 10px;border-bottom:1px solid var(--line);vertical-align:middle}th{font-size:12px;color:var(--text-secondary);font-weight:600}
.num{text-align:right}.card{background:var(--surface-1);border:1px solid var(--line);border-radius:10px;padding:4px 6px;margin-top:8px;overflow-x:auto}
.legend{display:flex;gap:16px;font-size:12px;color:var(--text-secondary);margin:6px 0 0}.legend i{display:inline-block;width:10px;height:10px;border-radius:2px;margin-right:6px;vertical-align:-1px}
.rate{display:grid;grid-template-columns:1fr 52px;gap:8px;align-items:center;min-width:180px}
.track{position:relative;height:8px}.bar{position:absolute;left:0;top:0;height:8px;border-radius:0 4px 4px 0}
.ref{position:absolute;top:-4px;width:2px;height:16px;background:var(--text-primary);opacity:.55}
.flagtxt{display:block;font-size:12px;color:var(--text-serious);font-weight:600}.explain{display:block;font-size:12px;color:var(--text-secondary)}
.method{font-size:13px;color:var(--text-secondary)}.method li{margin:4px 0}
code{font-size:12px}
.sw-actual{background:var(--series-1)}.sw-band{background:var(--band)}.sw-expected{height:0!important;border-top:2px dashed var(--text-secondary);border-radius:0!important;vertical-align:3px!important}.sw-flag{background:var(--critical)}
</style></head>
<body><div class="viz-root"><main>
<h1>{{.R.Title}}</h1>
{{with .R.Recon}}<p class="lead">{{num .Orders}} orders, {{money .Revenue}}{{range .Currencies}} {{.}}{{end}}, {{index .Period 0}} to {{index .Period 1}}{{if .Excluded}} · {{num .Excluded}} cancelled/test orders left out{{end}} · generated {{$.Generated}}</p>
{{else}}<p class="lead">Generated {{$.Generated}}</p>{{end}}

{{with .R.Recon}}
<h2>What the tools received</h2>
<p class="lead">Every real order checked against the purchases GA4 and Meta recorded.</p>
{{range $i, $d := .Destinations}}<div class="dest"><h3><i style="{{swatch $i}}"></i>{{label $d.Name}}</h3>
<div class="tiles">
{{if $d.Orders}}<div class="tile hero"><b>{{pct $d.Match.P}}</b><span>of orders received ({{num $d.Matched}} of {{num $d.Orders}})</span></div>
<div class="tile"><b>{{money $d.MissingRevenue}}</b><span>revenue it never saw ({{num $d.Missing}} orders)</span></div>
<div class="tile"><b>{{num $d.Duplicated}}</b><span>orders received twice or more (+{{money $d.ExtraRevenue}} if counted again)</span></div>
<div class="tile"><b>{{num $d.Mismatched}}</b><span>orders without the right value: {{if eq $d.Basis "goods"}}the goods without shipping and tax{{else}}the order total{{end}}, in the currency of the order</span></div>
<div class="tile"><b>{{num $d.Orphans}}</b><span>purchases matching no order</span></div>
{{end}}{{if $d.NotCompared}}<div class="tile"><b>{{num $d.NotCompared}}</b><span>orders not compared: the file holds nothing from their days</span></div>
{{end}}</div></div>{{end}}

<h2>Findings</h2>
<ul class="findings">{{range .Findings}}<li>{{sev .Severity}}<span class="chip">{{label .Destination}}</span><span>{{.Text}}</span></li>{{else}}<li>No problems found.</li>{{end}}</ul>

<h2>Day by day</h2>
<p class="lead">A sudden dip that recovers points to a release; a gap that stays points to a browser or consent change.</p>
{{$.Daily}}

{{range $.Segments}}<h2>By {{.Dimension}}</h2>
<p class="lead">Bars show the share of orders received; the dark tick is the tool's overall rate. A segment is flagged only when its 95% interval sits entirely below (or above) the overall rate.</p>
<div class="legend">{{range $i, $d := .Dests}}<span><i style="{{swatch $i}}"></i>{{$d}}</span>{{end}}</div>
<div class="card"><table><thead><tr><th>{{title .Dimension}}</th><th class="num">Orders</th>{{range .Dests}}<th>{{.}} received</th>{{end}}</tr></thead><tbody>
{{range .Rows}}<tr><td>{{.Value}}</td><td class="num">{{num .Orders}}</td>{{range .Cells}}<td><div class="rate"><div class="track"><div class="bar" style="{{barstyle .Rate .Color}}"></div><div class="ref" style="{{leftstyle .Overall}}" title="overall {{pct .Overall}}"></div></div><span class="num">{{pct .Rate}}</span></div>
{{range .Flags}}<span class="flagtxt">▲ {{.}}</span>{{end}}{{with .Explain}}<span class="explain">{{.}}</span>{{end}}</td>{{end}}</tr>{{end}}
</tbody></table></div>{{end}}

<h2>Examples</h2>
{{range .Destinations}}<details class="tableview"><summary>{{label .Name}}: orders it never received, received twice, or with a different value</summary>
<div class="card"><table><thead><tr><th>Problem</th><th>Order</th><th class="num">Order amount</th><th class="num">Tracked</th><th>Detail</th></tr></thead><tbody>
{{range .MissingExamples}}<tr><td>never received</td><td>{{.OrderID}}</td><td class="num">{{money .Revenue}}</td><td class="num">–</td><td>{{.Detail}}</td></tr>{{end}}
{{range .DuplicateExample}}<tr><td>received {{.Hits}}×</td><td>{{.OrderID}}</td><td class="num">{{money .Revenue}}</td><td class="num"></td><td></td></tr>{{end}}
{{range .MismatchExamples}}<tr><td>different value</td><td>{{.OrderID}}</td><td class="num">{{money .Revenue}}</td><td class="num">{{money .Tracked}}</td><td>{{.Detail}}</td></tr>{{end}}
</tbody></table></div></details>{{end}}
{{end}}

{{with .R.Anomaly}}
<h2>Unusual days</h2>
<p class="lead">{{$.SeriesCount}} event volumes and funnel ratios, {{num $.Judged}} days judged against the same weekday of previous weeks. {{if .Incidents}}{{len .Incidents}} incident(s):{{else}}Nothing unusual.{{end}}</p>
{{if .Incidents}}<div class="card"><table><thead><tr><th>When</th><th>Series</th><th>What</th><th class="num">Actual</th><th class="num">Expected</th></tr></thead><tbody>
{{range .Incidents}}<tr><td>{{period .Start .End}}</td><td><code>{{.Series}}</code></td><td><span class="sev {{if eq .Direction "drop"}}critical{{else}}serious{{end}}">{{if eq .Direction "drop"}}▼{{else}}▲{{end}} {{dir .}}</span></td><td class="num">{{fmtv .Kind .Actual}}</td><td class="num">{{fmtv .Kind .Expected}}</td></tr>{{end}}
</tbody></table></div>
<div class="legend"><span><i class="sw-actual"></i>Actual</span><span><i class="sw-band"></i>Usual range (±2.5σ)</span><span><i class="sw-expected"></i>Expected</span><span><i class="sw-flag"></i>Flagged day</span></div>
{{range $.IncidentCharts}}{{.}}{{end}}{{end}}
{{end}}

<h2>How this was measured</h2>
<ul class="method">
<li>Orders and tracked purchases are joined on the order number (a leading "#" and letter case are ignored). Cancelled, voided, refunded and test orders are left out.</li>
<li>Both files must cover the same dates. Orders before the first or after the last day of a tool's file are shown as not compared, never as missing.</li>
<li>A value differs when it is off by more than 0.5% (at least 0.01). Only the first purchase of an order is compared; repeats count as duplicates.</li>
<li>Segment intervals are Wilson 95% intervals. A low segment is "explained" when the match rates of its mix on another dimension predict its rate within that interval (direct standardisation): mobile can be low only because most mobile orders come from Safari.</li>
<li>Unusual days: expected value = median of the same weekday over the previous 4 weeks, corrected by the recent level; spread = median absolute deviation of out-of-sample errors over 28 days. The shaded band is the usual range (±2.5 robust standard deviations). A single day is flagged beyond 5; three days in a row outside the usual range, in the same direction, are flagged together.</li>
{{range .R.Notes}}<li>{{.}}</li>{{end}}
</ul>
</main></div>
<script>{{script}}</script>
</body></html>`
