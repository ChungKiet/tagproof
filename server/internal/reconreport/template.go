package reconreport

const pageHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.R.Title}}</title>
<style>
{{font}}
.viz-root{color-scheme:light;--surface-0:#fff;--surface-1:#fff;--text-primary:#000;--text-secondary:#4A4A4A;--line:#CFCFCF;--grid:#E4E4E4;
 --series-1:#8A6D00;--series-2:#0079A8;--series-3:#C40E69;--band:rgba(102,102,102,.13);--shade:rgba(211,32,11,.07);
 --critical:#D3200B;--text-critical:#D3200B;--text-serious:#D3200B;--text-warning:#000}
@media (prefers-color-scheme: dark){:root:where(:not([data-theme="light"])) .viz-root{color-scheme:dark;--surface-0:#171717;--surface-1:#171717;--text-primary:#fff;--text-secondary:#C9C9C9;--line:#414141;--grid:#303030;
 --series-1:#B89800;--series-2:#009AD4;--series-3:#F0308F;--band:rgba(156,156,156,.16);--shade:rgba(255,117,97,.12);--critical:#FF7561;--text-critical:#FF7561;--text-serious:#FF7561;--text-warning:#fff}}
:root[data-theme="dark"] .viz-root{color-scheme:dark;--surface-0:#171717;--surface-1:#171717;--text-primary:#fff;--text-secondary:#C9C9C9;--line:#414141;--grid:#303030;
 --series-1:#B89800;--series-2:#009AD4;--series-3:#F0308F;--band:rgba(156,156,156,.16);--shade:rgba(255,117,97,.12);--critical:#FF7561;--text-critical:#FF7561;--text-serious:#FF7561;--text-warning:#fff}
*{box-sizing:border-box}body{margin:0}
.viz-root{background:var(--surface-0);color:var(--text-primary);font:16px/1.5 "Libre Franklin","Franklin Gothic Medium",Arial,sans-serif;min-height:100vh}
main,.sign div{max-width:1200px;margin:0 auto;padding:0 24px}main{padding-bottom:56px}.sign{padding:44px 0 0}.sign h1{margin:0}.sign p.lead{margin:16px 0 0}
h1{font-size:clamp(38px,5vw,66px);line-height:.98;font-weight:900;letter-spacing:-.028em;text-wrap:balance}h2{font-size:27px;line-height:1.1;font-weight:800;letter-spacing:-.017em;margin:52px 0 10px;padding-top:16px;border-top:2px solid var(--text-primary)}h3{font-size:17px;margin:20px 0 8px}
.mute{color:var(--text-secondary)}p.lead{margin:0 0 8px;color:var(--text-secondary)}
.dest{margin:20px 0 0}.dest h3{margin:0 0 8px;display:flex;align-items:center;gap:8px}.dest h3 i{width:10px;height:10px;border-radius:0;display:inline-block}
.tiles{display:flex;flex-wrap:wrap;gap:10px 36px;align-items:baseline}
.tile{max-width:240px}
.tile b{display:block;font-size:22px;line-height:30px;font-variant-numeric:tabular-nums}.tile span{color:var(--text-secondary);font-size:15px}
.tile.hero b{font-size:44px;line-height:1.1;font-weight:900;letter-spacing:-.02em}a.tile{color:inherit;text-decoration:none}a.tile span{text-decoration:underline;text-underline-offset:2px}
.steps{color:var(--text-secondary);margin:10px 0 0}.steps b{color:var(--text-primary)}a{color:inherit}
details.group{border-top:1px solid var(--line)}details.group summary{cursor:pointer;padding:12px 0;font-weight:600}details.group summary .mute{font-weight:400}details.group p{margin:0 0 10px}details.group .card{margin:0 0 10px;border-radius:0}
ul.findings{list-style:none;padding:0;margin:8px 0 0}ul.findings span{min-width:0;overflow-wrap:anywhere}
ul.findings li{padding:11px 0;border-top:1px solid var(--line);display:grid;grid-template-columns:110px 90px 1fr;gap:8px;align-items:baseline}ul.findings li:last-child{border-bottom:1px solid var(--line)}
.sev{font-size:15px;font-weight:650;white-space:nowrap}.sev.critical{color:var(--text-critical)}.sev.serious{color:var(--text-serious)}.sev.warning{color:var(--text-warning)}
.chip{font-size:15px;color:var(--text-secondary)}
figure.chart{margin:12px 0 0}
figure.chart figcaption{font-weight:600;margin-bottom:4px}
.plot{position:relative}svg{width:100%;height:auto;display:block;overflow:visible}
svg .grid{stroke:var(--grid);stroke-width:1}svg .tick{fill:var(--text-secondary);font-size:12px}
svg .line{fill:none;stroke-width:2;stroke-linejoin:round;stroke-linecap:round}svg .line.muted{stroke:var(--text-secondary);stroke-width:1.5}svg .dashed{stroke-dasharray:4 4}
svg .band{fill:var(--band)}svg .shade{fill:var(--shade)}
svg .swatch{stroke-width:2}svg .endlabel{fill:var(--text-primary);font-size:12px}
svg .flag{fill:var(--critical);stroke:var(--surface-1);stroke-width:2}svg .flaglabel{fill:var(--text-critical);font-size:11px;font-weight:650}
svg .cross{stroke:var(--text-secondary);stroke-width:1}svg .hit{fill:transparent;cursor:crosshair}
.tip{position:absolute;pointer-events:none;background:var(--surface-1);border:1px solid var(--line);border-radius:0;padding:8px 10px;font-size:15px;min-width:150px}
.tip div{display:flex;align-items:center;gap:6px}.tip i{width:8px;height:8px;border-radius:0}.tip span{margin-left:auto;padding-left:12px;font-variant-numeric:tabular-nums}
details.tableview{margin-top:4px}details summary{cursor:pointer;color:var(--text-secondary);font-size:15px}
table{width:100%;border-collapse:collapse;font-variant-numeric:tabular-nums}
th,td{text-align:left;padding:7px 10px;border-bottom:1px solid var(--line);vertical-align:middle}th{font-size:15px;color:var(--text-secondary);font-weight:600}
.num{text-align:right}.card{margin-top:8px;overflow-x:auto}
.legend{display:flex;gap:16px;font-size:15px;color:var(--text-secondary);margin:6px 0 0}.legend i{display:inline-block;width:10px;height:10px;border-radius:0;margin-right:6px;vertical-align:-1px}
.rate{display:grid;grid-template-columns:1fr 52px;gap:8px;align-items:center;min-width:180px}
.track{position:relative;height:8px}.bar{position:absolute;left:0;top:0;height:8px;border-radius:0}
.ref{position:absolute;top:-4px;width:2px;height:16px;background:var(--text-primary);opacity:.55}
.flagtxt{display:block;font-size:15px;color:var(--text-serious);font-weight:600}.explain{display:block;font-size:15px;color:var(--text-secondary)}
.method{font-size:15px;color:var(--text-secondary)}.method li{margin:4px 0}
code{font-size:15px}
.sw-actual{background:var(--series-1)}.sw-band{background:var(--band)}.sw-expected{height:0!important;border-top:2px dashed var(--text-secondary);border-radius:0!important;vertical-align:3px!important}.sw-flag{background:var(--critical)}
.trace{margin:28px 0;padding:20px 0;border-block:3px solid var(--text-primary);break-inside:avoid;overflow-wrap:anywhere}
.trace h2{margin:0 0 12px;border:0;padding:0}.trace small{color:var(--text-secondary)}
.trace ol{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));list-style:none;gap:18px;padding:0}
.trace li{display:flex;flex-direction:column;gap:6px;border-top:6px solid #ffd400;padding-top:12px}.trace li:nth-child(2){border-color:#00aeef}.trace li:nth-child(3){border-color:#ec1380}
.trace strong{font-size:21px}.trace p{margin:12px 0}.trace .decision{padding:12px 16px;border:1px solid var(--line)}
@media(max-width:700px){.trace ol{grid-template-columns:1fr}}
</style></head>
<body><div class="viz-root"><header class="sign"><div>
<h1>{{.R.Title}}</h1>
{{with .R.Recon}}<p class="lead">{{num .Orders}} orders, {{.Value}}, {{index .Period 0}} to {{index .Period 1}}, generated {{$.Generated}}</p>
{{else}}<p class="lead">Generated {{$.Generated}}</p>{{end}}
</div></header><main>

{{with .R.Recon}}
{{range .Destinations}}{{with .Trace}}
<section class="trace" id="order-trace" aria-label="Order trace">
<small>ORDER TRACE &nbsp; / &nbsp; {{.Order}}</small>
<h2>What happened to this purchase?</h2>
{{if .Steps}}<ol>{{range .Steps}}
<li><b>{{.Source}}</b><strong>{{.Status}}</strong>{{if .Value}}<span>{{.Value}}</span>{{end}}
{{if .Time}}<small>{{.Time}}</small>{{end}}<span>{{.Detail}}</span></li>
{{end}}</ol>{{end}}
<p class="decision"><b>{{.State}}</b> · {{.Next}}</p>
<small>{{if .Freshness}}{{.Freshness}}<br>{{end}}Times in UTC where available. Captured requests are attempts. Only the GA4 source shows recorded purchases.</small>
</section>
{{end}}{{end}}
<h2>What the tools received</h2>
<p class="lead">Every order of the shop, looked up by its id in what each tool recorded. An order without a purchase there is a gap in tracking, not lost money. Each number leads to its orders.</p>
{{range $i, $d := .Destinations}}<div class="dest"><h3><i style="{{swatch $i}}"></i>{{label $d.Name}}</h3>
{{with $d.Locked}}<p class="lead"><b>Not compared order by order.</b> {{.}}</p>{{end}}
<div class="tiles">
{{if $d.Orders}}<div class="tile hero"><b>{{pct $d.Match.P}}</b><span>of orders received ({{num $d.Matched}} of {{num $d.Orders}})</span></div>
{{end}}{{range $d.Groups}}{{if eq .Class "check"}}<a class="tile" href="#{{$d.Name}}-{{.Key}}"><b>{{num .Count}}</b><span>{{lower .Title}}{{if .Value}}{{if eq .Key "missing"}}, order value {{.Value}}{{end}}{{end}}</span></a>
{{end}}{{end}}</div>
<p class="steps">{{range $n, $s := $d.Steps}}{{if not $n}}{{num $s.N}} {{$s.Text}}{{else if eq $s.Text "compared"}} = <b>{{num $s.N}} compared</b>{{else}} − {{if $s.Key}}<a href="#{{$d.Name}}-{{$s.Key}}">{{num (neg $s.N)}} {{$s.Text}}</a>{{else}}{{num (neg $s.N)}} {{$s.Text}}{{end}}{{end}}{{end}}</p>
</div>{{end}}

<h2>Findings</h2>
<ul class="findings">{{range .Findings}}<li>{{sev .Severity}}<span class="chip">{{label .Destination}}</span><span>{{.Text}}</span></li>{{else}}<li>No problems found.</li>{{end}}</ul>

{{range $d := .Destinations}}{{if $d.Focus}}
<h2>Where to look first: {{label $d.Name}}</h2>
<p class="lead">Places and days where more orders are missing than elsewhere, the largest first. They overlap, so do not add them up. The shop has this money: the orders were not measured.</p>
<div class="card" role="region" aria-label="Where to look first in {{label $d.Name}}" tabindex="0"><table><thead><tr><th>Where</th><th class="num">Missing</th><th class="num">Order value</th><th>Compared with the rest</th><th>When</th><th>Follow one of these</th></tr></thead><tbody>
{{range $f := $d.Focus}}<tr><td><b>{{if .Dimension}}{{title .Dimension}}: {{.Value}}{{else}}All orders of these days{{end}}</b>{{with .Mostly}}<br><span class="mute">mostly {{.Dimension}} {{.Value}}: {{num .Missing}} of {{num .Orders}} missing</span>{{end}}</td><td class="num">{{num .Missing}} of {{num .Orders}}</td><td class="num">{{.MissingValue}}</td><td>about {{num .Extra}} more than usual</td>
<td>{{with .Window}}{{if .Open}}since {{day .From}}{{else if eq .From .To}}on {{day .From}}{{else}}{{day .From}} to {{day .To}}{{end}}{{if $f.Dimension}}<br><span class="mute">{{num .Missing}} of {{num .Orders}} missing then</span>{{end}}{{else}}no run of days stands out{{end}}</td>
<td>{{if .Lines}}line {{range $i, $l := .Lines}}{{if $i}}, {{end}}{{$l}}{{end}} of the orders file{{else}}see the missing orders below{{end}}</td></tr>{{end}}
</tbody></table></div>
<p class="mute">A run that began on one day points to what was changed then: a release, a theme, a tag or the cookie banner. A gap on all days in one browser or device points to its template, or to consent and tracking protection there. This says where, not why: place a test order there, or follow one of the lines with <i>Trace one order</i>.</p>
{{end}}{{end}}
<h2>Day by day</h2>
<p class="lead">A sudden dip that recovers points to a release; a gap that stays points to a browser or consent change.</p>
{{$.Daily}}

{{range $.Segments}}<h2>By {{.Dimension}}</h2>
<p class="lead">Bars show the share of orders received; the dark tick is the tool's overall rate. A segment is flagged only when its 95% interval sits entirely below (or above) the overall rate.</p>
<div class="legend">{{range $i, $d := .Dests}}<span><i style="{{swatch $i}}"></i>{{$d}}</span>{{end}}</div>
<div class="card" role="region" aria-label="Share received by {{.Dimension}}" tabindex="0"><table><thead><tr><th>{{title .Dimension}}</th><th class="num">Orders</th>{{range .Dests}}<th>{{.}} received</th>{{end}}</tr></thead><tbody>
{{range .Rows}}<tr><td>{{.Value}}</td><td class="num">{{num .Orders}}</td>{{range .Cells}}<td><div class="rate"><div class="track"><div class="bar" style="{{barstyle .Rate .Color}}"></div><div class="ref" style="{{leftstyle .Overall}}" title="overall {{pct .Overall}}"></div></div><span class="num">{{pct .Rate}}</span></div>
{{range .Flags}}<span class="flagtxt">▲ {{.}}</span>{{end}}{{with .Explain}}<span class="explain">{{.}}</span>{{end}}</td>{{end}}</tr>{{end}}
</tbody></table></div>{{end}}

<h2>Every order that is not a plain match</h2>
<p class="lead">Ids are shortened, because reports get passed on. The line leads to the order in your own file; orders that came through a connection have none, and their time leads to them in the shop.</p>
{{range $d := .Destinations}}{{range $c := classes}}{{$first := true}}{{range $d.Groups}}{{if eq .Class $c.Key}}{{if $first}}{{$first = false}}<h3>{{label $d.Name}}: {{$c.Title}}</h3>{{end}}
<details class="group" id="{{$d.Name}}-{{.Key}}"><summary><b>{{num .Count}}</b> {{.Title}}{{if .Value}} <span class="mute">{{.Value}}</span>{{end}}</summary>
<p>{{.Why}}{{with .Do}} <b>{{.}}</b>{{end}}</p>
<div class="card" role="region" aria-label="{{.Title}}" tabindex="0"><table><thead><tr><th>Id</th><th class="num">Line</th><th>Day</th><th class="num">Order</th><th class="num">Tool</th><th>Note</th></tr></thead><tbody>
{{range first .Items}}<tr><td>{{.ID}}</td><td class="num">{{if .Line}}{{.Line}}{{else}}{{or .ToolLine "–"}}{{end}}</td><td>{{.Day}}</td><td class="num">{{.Order}}</td><td class="num">{{.Tool}}</td><td>{{.Why}}</td></tr>{{end}}
</tbody></table></div>
<p class="mute">{{if eq .Of "purchase"}}Lines are those of the {{label $d.Name}} file.{{else}}Lines are those of the orders file.{{end}}{{if gt .Count (len (first .Items))}} The first {{len (first .Items)}} of {{num .Count}}; report.json holds more.{{end}}</p></details>{{end}}{{end}}{{end}}{{end}}
{{end}}

{{with .R.Anomaly}}
<h2>Unusual days</h2>
<p class="lead">{{$.SeriesCount}} event volumes and funnel ratios, {{num $.Judged}} days judged against the same weekday of previous weeks. {{if .Incidents}}{{len .Incidents}} incident(s):{{else}}Nothing unusual.{{end}}</p>
{{if .Incidents}}<div class="card" role="region" aria-label="Unusual periods" tabindex="0"><table><thead><tr><th>When</th><th>Series</th><th>What</th><th class="num">Actual</th><th class="num">Expected</th></tr></thead><tbody>
{{range .Incidents}}<tr><td>{{period .Start .End}}</td><td><code>{{.Series}}</code></td><td><span class="sev {{if eq .Direction "drop"}}critical{{else}}serious{{end}}">{{if eq .Direction "drop"}}▼{{else}}▲{{end}} {{dir .}}</span></td><td class="num">{{fmtv .Kind .Actual}}</td><td class="num">{{fmtv .Kind .Expected}}</td></tr>{{end}}
</tbody></table></div>
<div class="legend"><span><i class="sw-actual"></i>Actual</span><span><i class="sw-band"></i>Usual range (±2.5σ)</span><span><i class="sw-expected"></i>Expected</span><span><i class="sw-flag"></i>Flagged day</span></div>
{{range $.IncidentCharts}}{{.}}{{end}}{{end}}
{{end}}

<h2>How this was measured</h2>
<ul class="method">
<li>Orders and purchases are joined on the order id only, never on the amount or the time. A leading "#" and letter case are ignored; ids that differ in leading zeros are shown, not joined.</li>
<li>Not in the share: cancelled, refunded and test orders, orders not placed on the website, days that were not exported or loaded, and orders so recent that the tool may still be working on them.</li>
<li>A value differs when it is off by more than 0.5% (at least 0.01). It is compared with the goods or the total of the order, whichever most purchases of that tool carry. Only the first purchase of an order is compared; repeats count as repeats.</li>
<li>Amounts in different currencies are never added up.</li>
<li>Segment intervals are Wilson 95% intervals. A low segment is "explained" when the match rates of its mix on another dimension predict its rate within that interval (direct standardisation): mobile can be low only because most mobile orders come from Safari.</li>
<li>Unusual days: expected value = median of the same weekday over the previous 4 weeks, corrected by the recent level; spread = median absolute deviation of out-of-sample errors over 28 days. The shaded band is the usual range (±2.5 robust standard deviations). A single day is flagged beyond 5; three days in a row outside the usual range, in the same direction, are flagged together.</li>
{{range .R.Notes}}<li>{{.}}</li>{{end}}
</ul>
</main></div>
<script>{{script}}</script>
</body></html>`
