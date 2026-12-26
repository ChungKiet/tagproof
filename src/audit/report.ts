/** The audit as something to hand over: one self-contained HTML file (also printed to PDF) and a short Markdown text. */
import { EVENTS, STAGES } from './events.js';
import { trackerName } from './trackers.js';
import { AREAS, type AreaResult, type AuditFinding, type AuditReport, type Compared, type ComparedFinding } from './types.js';
import { VENDOR_NAME } from '../vendors.js';

export interface Branding {
  /** Shown instead of TagProof at the top. */
  name?: string;
  /** Data URI of the logo. */
  logo?: string;
  /** Images of the steps, by the path in the report, as data URIs. */
  screenshots?: Map<string, string>;
  /** audit.pdf is written next to the page: link to it. */
  pdf?: boolean;
}

export const esc = (v: unknown) =>
  String(v ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;
export const hostOf = (r: AuditReport) => new URL(r.url).hostname.replace(/^www\./, '');
const toolName = (key: string) => (VENDOR_NAME as Record<string, string>)[key] ?? trackerName(key);

export function verdict(r: AuditReport): { tone: 'bad' | 'warn' | 'good'; title: string; text: string } {
  const { errors, checks } = r.summary;
  const warnings = r.summary.warnings - checks;
  const look = checks ? `${plural(checks, 'point')} ${checks > 1 ? 'need' : 'needs'} a look from you.` : '';
  if (errors) return { tone: 'bad', title: `${plural(errors, 'problem')} to fix`, text: `${warnings ? `And ${plural(warnings, 'thing')} to improve. ` : ''}${look ? `${look} ` : ''}Start with number 1: the list is in order of importance.` };
  if (warnings || checks) return { tone: 'warn', title: 'No proven problem to fix', text: [warnings ? `${plural(warnings, 'thing')} could be better.` : '', look, r.summary.complete ? '' : 'Not everything could be checked: see "What was not checked".'].filter(Boolean).join(' ') };
  if (!r.summary.complete) return { tone: 'warn', title: 'Not fully checked', text: 'No problem in the part that was checked, but the site did not let the audit do everything. What is missing is listed under "What was not checked".' };
  return { tone: 'good', title: 'No problem found', text: 'Everything that was checked works as it should.' };
}

export const STATUS: Record<AreaResult['status'], [string, string]> = { pass: ['OK', 'good'], warning: ['Improve', 'warn'], fail: ['Fix', 'bad'], skipped: ['Not checked', 'none'], partial: ['Not fully checked', 'warn'] };

export const list = (xs: string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`);
export const clock = (iso: string) => `${iso.slice(11, 19)} UTC`;
const pageOf = (url: string) => { try { const u = new URL(url); return u.pathname + u.search; } catch { return url; } };

function seen(f: AuditFinding): string {
  if (!f.seen?.length) return '';
  return `<div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table class="seen"><thead><tr><th>Step</th><th>Device</th><th>Cookies</th><th>Page</th><th>Time</th></tr></thead><tbody>${f.seen.map((s) => `<tr><td>${s.n ? `${s.n}. ` : ''}${esc(s.step)}<div class="muted">${esc(s.visit)}</div></td><td>${esc(s.device)}</td><td>${esc(s.consent)}</td><td class="mono">${esc(pageOf(s.url))}</td><td class="mono">${s.at ? esc(clock(s.at)) : ''}</td></tr>`).join('')}</tbody></table></div>`;
}

function finding(f: AuditFinding, n: number): string {
  const check = f.certainty === 'check';
  const [tone, word] = f.severity === 'error' ? ['bad', 'Fix'] : check ? ['none', 'Check'] : ['warn', 'Improve'];
  return `<article id="finding-${n}" class="finding ${check ? 'check' : f.severity}">
    <div class="n">${n}</div>
    <div>
      <div class="kicker"><span class="tag ${tone}">${word}</span> ${esc(AREAS[f.area].name)}</div>
      <h3>${esc(f.title)}</h3>
      <p>${esc(f.what)}</p>
      <dl><dt>Why it matters</dt><dd>${esc(f.impact)}</dd>${check ? `<dt>Check first</dt><dd><strong>${esc(f.verify)}</strong></dd><dt>If it is true</dt>` : '<dt>How to fix it</dt>'}<dd>${esc(f.fix)}</dd></dl>
      ${f.evidence.length ? `<details><summary>Evidence (${f.evidence.length})${check ? '' : ' and how to see it yourself'}</summary><ul>${f.evidence.map((e) => `<li>${esc(e)}</li>`).join('')}</ul>${seen(f)}${check ? '' : `<p class="see">${esc(f.verify)}</p>`}<p class="see muted">Rule: <span class="mono">${esc(f.id)}</span></p></details>` : ''}
      ${f.ticket ? `<details class="ticket"><summary>Text for a ticket</summary><pre>${esc(f.ticket)}</pre></details>` : ''}
    </div>
  </article>`;
}

const RESULT = { measured: ['✓ measured', 'good'], not_measured: ['✗ not measured', 'bad'], not_tested: ['not tested', 'none'] } as const;
function leads(r: AuditReport): string {
  if (!r.leads.length) return '';
  return `<section><h2>From visitor to enquiry</h2><p class="muted">The ways to get in touch that the audit found, and whether a tool learns when somebody uses them.</p>
    <div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr><th>Way</th><th>Result</th><th>What happened</th></tr></thead><tbody>${r.leads.map((l) => `<tr><td><strong>${esc(l.name)}</strong></td><td class="${RESULT[l.result][1]}">${RESULT[l.result][0]}</td><td>${esc(l.note)}</td></tr>`).join('')}</tbody></table></div></section>`;
}

function matrix(r: AuditReport): string {
  const vendors = [...new Set(r.matrix.map((c) => c.vendor))];
  if (!r.isShop || !vendors.length || !r.matrix.some((c) => c.stage !== 'page' && c.count !== null)) return '';
  const cell = (v: string, s: string, d: string) => {
    const c = r.matrix.find((x) => x.vendor === v && x.stage === s && x.device === d);
    if (!c || c.count === null) return '<td class="none">not checked</td>';
    return c.count ? '<td class="good">✓ sent</td>' : '<td class="bad">✗ not sent</td>';
  };
  return `<section><h2>From product to checkout</h2>
    <p class="muted">What each tool was told while the audit put a product in the cart and opened the checkout.</p>
    <div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr><th>Step</th>${vendors.map((v) => `<th colspan="${r.devices.length}">${esc(VENDOR_NAME[v])}</th>`).join('')}</tr>
    <tr><th></th>${vendors.map(() => r.devices.map((d) => `<th class="sub">${esc(d)}</th>`).join('')).join('')}</tr></thead>
    <tbody>${STAGES.map((s) => `<tr><td><strong>${esc(s.label)}</strong><div class="muted mono">${vendors.map((v) => esc(EVENTS[v][s.stage])).filter((x, i, a) => a.indexOf(x) === i).join(' · ')}</div></td>${vendors.map((v) => r.devices.map((d) => cell(v, s.stage, d)).join('')).join('')}</tr>`).join('')}</tbody></table></div></section>`;
}

function visits(r: AuditReport, shots?: Map<string, string>): string {
  return `<section class="visits"><h2>What the audit did</h2>${r.visits.map((v) => `<details class="visit"><summary><strong>${esc(v.name)}</strong> <span class="muted">· ${esc(v.device)} · ${plural(v.steps.length, 'step')}</span></summary>
    <ol>${v.steps.map((s) => {
      const counts = new Map<string, number>();
      for (const h of s.hits) counts.set(`${toolName(h.destination)}: ${h.event}`, (counts.get(`${toolName(h.destination)}: ${h.event}`) ?? 0) + 1);
      for (const t of s.trackers) counts.set(toolName(t), 1);
      const img = s.screenshot ? shots?.get(s.screenshot) : undefined;
      return `<li><div class="step">${img ? `<img src="${img}" alt="" loading="lazy">` : ''}<div><strong>${esc(s.name)}</strong>${s.ok ? '' : ` <span class="tag warn">did not work</span>`}
        <div class="mono muted url">${esc(s.url)}</div>
        <div class="sent">${counts.size ? [...counts].map(([k, n]) => `<span>${esc(k)}${n > 1 ? ` ×${n}` : ''}</span>`).join('') : '<em>nothing sent</em>'}</div></div></div></li>`;
    }).join('')}</ol>${v.stopped ? `<p class="muted">Stopped here: ${esc(v.stopped)}.</p>` : ''}</details>`).join('')}</section>`;
}

export const COMPARED: { key: 'fixed' | 'open' | 'fresh' | 'unsure'; label: string; tone: string; text: string }[] = [
  { key: 'fixed', label: 'Fixed', tone: 'good', text: 'The audit did the same step again and the problem is gone. Its ticket can be closed.' },
  { key: 'open', label: 'Still there', tone: 'bad', text: '' },
  { key: 'fresh', label: 'New', tone: 'warn', text: '' },
  { key: 'unsure', label: 'Cannot be compared', tone: 'none', text: 'Not seen this time, but the audit did not look at the same place. Keep the ticket open.' },
];
const day = (iso: string) => new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' });
export const comparedLine = (c: Compared) => `Since ${day(c.at)}: ${c.fixed.length} fixed, ${c.open.length} still there, ${c.fresh.length} new, ${c.unsure.length} cannot be compared.`;

function compared(c?: Compared): string {
  if (!c) return '';
  const row = (f: ComparedFinding) => `<li>${esc(f.title)}${f.why ? `<div class="muted">${esc(f.why.replace(/^./, (x) => x.toUpperCase()))}.</div>` : ''}</li>`;
  return `<section id="compared"><h2>Since the audit of ${esc(day(c.at))}</h2>${COMPARED.map((g) => `<div class="cmp"><p><span class="tag ${g.tone}">${g.label}</span> <b>${c[g.key].length}</b>${g.text && c[g.key].length ? ` <span class="muted">${g.text}</span>` : ''}</p>${c[g.key].length ? `<ul>${c[g.key].map(row).join('')}</ul>` : ''}</div>`).join('')}${c.notes.map((n) => `<p class="muted">${esc(n)}</p>`).join('')}</section>`;
}

export function renderAuditHtml(r: AuditReport, b: Branding = {}): string {
  const v = verdict(r);
  const proven = r.findings.filter((f) => f.certainty === 'confirmed'), open = r.findings.filter((f) => f.certainty === 'check');
  const first = proven[0] ?? open[0];
  const priority = first?.certainty === 'check' ? 'Verify first' : first?.severity === 'error' ? 'Fix first' : 'Improve first';
  const date = new Date(r.startedAt).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' });
  return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>Tracking audit of ${esc(hostOf(r))}</title>
<style>
  :root { --bg:#f4f3ee; --card:#fff; --ink:#0c0c0d; --muted:#5d5d63; --line:#d9d6cc; --bad:#c92f16; --bad-bg:#fdece7; --warn:#8f5600; --warn-bg:#fcf2e1; --good:#0f7441; --good-bg:#e4f3ea; }
  @media screen {
    :root { color-scheme:light dark; }
    :root[data-theme="light"] { color-scheme:light; }
    :root[data-theme="dark"] { color-scheme:dark; }
    @supports (color:light-dark(black,white)) {
      :root { --bg:light-dark(#f4f3ee,#0b0b0e); --card:light-dark(#fff,#17171b); --ink:light-dark(#0c0c0d,#f0f0eb);
        --muted:light-dark(#5d5d63,#b0b0b9); --line:light-dark(#d9d6cc,#373740);
        --bad:light-dark(#c92f16,#ff886d); --bad-bg:light-dark(#fdece7,#411e19);
        --warn:light-dark(#8f5600,#ffc567); --warn-bg:light-dark(#fcf2e1,#392b16);
        --good:light-dark(#0f7441,#57de99); --good-bg:light-dark(#e4f3ea,#123320); }
      article.finding .n { color:light-dark(white,#0c0c0d); }
    }
  }
  * { box-sizing:border-box; } body { margin:0; background:var(--bg); color:var(--ink); font:15px/1.55 Inter,system-ui,-apple-system,"Segoe UI",Roboto,sans-serif; overflow-wrap:break-word; -webkit-print-color-adjust:exact; print-color-adjust:exact; }
  main { max-width:900px; margin:0 auto; padding:32px 20px 64px; } h1,h2,h3,p,dl,dd,ul,ol { margin:0; }
  .muted { color:var(--muted); } .mono { font:12px/1.5 "JetBrains Mono",ui-monospace,Consolas,monospace; }
  .brand { display:flex; align-items:center; gap:10px; font-weight:600; } .brand img { max-height:36px; max-width:200px; } .pdf { margin-left:auto; font-weight:400; font-size:14px; }
  header { margin-bottom:28px; } h1 { font-size:32px; line-height:1.15; letter-spacing:-.03em; margin:28px 0 6px; overflow-wrap:anywhere; }
  h2 { font-size:20px; letter-spacing:-.02em; margin:40px 0 12px; } h3 { font-size:17px; line-height:1.35; margin:4px 0 6px; overflow-wrap:anywhere; }
  .verdict { background:var(--card); border:1px solid var(--ink); border-left-width:8px; padding:20px 24px; } .verdict.bad { border-left-color:var(--bad); } .verdict.warn { border-left-color:var(--warn); } .verdict.good { border-left-color:var(--good); }
  .verdict strong { display:block; font-size:24px; letter-spacing:-.02em; }
  .areas { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:1px; background:var(--line); border:1px solid var(--line); margin-top:16px; }
  .areas > div { background:var(--card); padding:14px 16px; } .areas h3 { font-size:14px; margin:8px 0 2px; } .areas p { font-size:13px; line-height:1.4; }
  .tag { display:inline-block; font-size:12px; line-height:18px; font-weight:600; padding:1px 8px; } .tag.bad { background:var(--bad-bg); color:var(--bad); } .tag.warn { background:var(--warn-bg); color:var(--warn); } .tag.good { background:var(--good-bg); color:var(--good); } .tag.none { background:var(--bg); color:var(--muted); }
  .finding { display:grid; grid-template-columns:36px minmax(0,1fr); gap:12px; background:var(--card); border:1px solid var(--line); padding:20px 24px 20px 16px; margin-bottom:10px; break-inside:avoid; }
  .finding .n { width:30px; height:30px; display:grid; place-items:center; font-weight:700; color:#fff; background:var(--bad); } .finding.warning .n { background:var(--warn); } .finding.check .n { background:var(--muted); } .finding .see { font-size:13px; margin-top:8px; }
  .kicker { font-size:13px; color:var(--muted); } dl { display:grid; grid-template-columns:120px minmax(0,1fr); gap:6px 16px; margin:12px 0 10px; } dt { font-weight:600; font-size:13px; padding-top:1px; }
  details summary { cursor:pointer; font-size:13px; font-weight:600; } .finding ul { padding-left:18px; margin-top:6px; font:12px/1.6 "JetBrains Mono",ui-monospace,Consolas,monospace; color:var(--muted); overflow-wrap:anywhere; }
  .scroll { overflow-x:auto; margin-top:12px; } table { width:100%; border-collapse:collapse; background:var(--card); border:1px solid var(--line); font-size:14px; } th,td { text-align:left; padding:10px 12px; border-bottom:1px solid var(--line); vertical-align:top; } th { font-size:13px; } th.sub { font-weight:400; color:var(--muted); } td.good { color:var(--good); } td.bad { color:var(--bad); font-weight:600; background:var(--bad-bg); } td.none { color:var(--muted); font-size:13px; }
  .limits { padding-left:20px; } .limits li { margin-bottom:6px; }
  .visit { background:var(--card); border:1px solid var(--line); padding:12px 16px; margin-bottom:8px; } .visit summary { font-size:15px; font-weight:400; } .visit ol { list-style:none; padding:0; margin-top:12px; } .visit li { padding:10px 0; border-top:1px solid var(--line); break-inside:avoid; }
  .step { display:flex; gap:14px; } .step > div { min-width:0; } .step img { width:120px; max-height:150px; object-fit:cover; object-position:top; border:1px solid var(--line); flex:none; } .url { overflow-wrap:anywhere; }
  .sent { display:flex; flex-wrap:wrap; gap:4px; margin-top:6px; } .sent span { font:12px/18px "JetBrains Mono",ui-monospace,Consolas,monospace; background:var(--bg); padding:1px 6px; } .sent em { color:var(--muted); font-size:13px; }
  footer { margin-top:48px; padding-top:16px; border-top:1px solid var(--line); font-size:13px; color:var(--muted); } a { color:inherit; }
  table.seen { font-size:13px; } table.seen td, table.seen th { padding:6px 10px; } table.seen .mono { overflow-wrap:anywhere; }
  .ticket { margin-top:8px; } .ticket pre { white-space:pre-wrap; overflow-wrap:anywhere; margin:8px 0 0; padding:12px; border:1px solid var(--line); background:var(--bg); font:12px/1.6 "JetBrains Mono",ui-monospace,Consolas,monospace; }
  .cmp { background:var(--card); border:1px solid var(--line); border-top:0; padding:12px 16px; } #compared h2 + .cmp { border-top:1px solid var(--line); } .cmp ul { margin-top:6px; padding-left:18px; font-size:14px; }
  .sample { display:flex; flex-wrap:wrap; gap:6px 16px; padding-bottom:12px; border-bottom:1px solid var(--line); margin-bottom:16px; font-size:13px; }
  .sample strong { margin-right:auto; }
  .scope { margin-top:12px; padding-top:12px; border-top:1px solid var(--line); font-size:14px; }
  .priority { display:grid; grid-template-columns:1fr auto; align-items:center; gap:4px 20px; margin-top:14px; border:1px solid var(--line); background:#121215; color:white; padding:18px 24px; text-decoration:none; }
  .priority span { color:#d4ff3a; font:600 12px/18px ui-monospace,monospace; text-transform:uppercase; letter-spacing:.08em; }
  .priority b { grid-column:1; line-height:1.4; }
  .priority em { grid-column:2; grid-row:1 / 3; font-style:normal; text-decoration:underline; text-underline-offset:4px; }
  .finding { scroll-margin-top:16px; }
  .finding:target { outline:2px solid var(--ink); }
  @media (max-width:760px) { .areas { grid-template-columns:repeat(2,minmax(0,1fr)); } }
  @media (max-width:560px) {
    main { padding:16px 14px 40px; } header { margin-bottom:16px; } header h1 { margin-top:12px; }
    .sample strong { width:100%; } .verdict, .priority { padding:14px; }
    .priority em { grid-column:1; grid-row:auto; margin-top:6px; font-size:14px; }
    .areas > div { padding:12px; }
  }
  @media (max-width:560px) { h1 { font-size:26px; } dl { grid-template-columns:1fr; gap:2px; } dd { margin-bottom:8px; } .finding { padding:16px 14px; } }
  @media print { .pdf { display:none; } body { background:#fff; } main { max-width:none; padding:0; } h2 { break-after:avoid; } }
  @page { size:A4; margin:16mm 14mm; }
</style></head><body><main>
<header>
  <div class="brand">${b.logo ? `<img src="${esc(b.logo)}" alt="${esc(b.name ?? '')}">` : ''}${!b.logo || b.name ? `<span>${esc(b.name ?? 'TagProof')}</span>` : ''}${b.pdf ? '<span class="pdf"><a href="summary.pdf">One page (PDF)</a> · <a href="audit.pdf">Everything (PDF)</a></span>' : ''}</div>
  <h1>Tracking audit of ${esc(hostOf(r))}</h1>
  <p class="muted">${esc(date)} · ${plural(r.pages.visited, 'page')} checked${r.platform ? ` · ${esc(r.platform)}` : ''} · seen on a ${r.devices.map(esc).join(' and a ')}</p>
</header>
<div class="verdict ${v.tone}"><strong>${esc(v.title)}</strong>${esc(v.text)}
  ${r.summary.next ? `<p class="scope"><b>Do next.</b> ${esc(r.summary.next)}</p>` : ''}
  <p class="scope"><b>Not checked:</b> ${esc(list(r.summary.notChecked ?? ['purchases', 'what your tools counted']))}. This audit sees browser activity only. <a href="#limits">See limits</a></p>
</div>
${first ? `<a class="priority" href="#finding-1"><span>${priority}</span><b>${esc(first.title)}</b><em>View details &rarr;</em></a>` : ''}
${compared(r.compared)}
<div class="areas">${r.areas.map((a) => `<div><span class="tag ${STATUS[a.status][1]}">${STATUS[a.status][0]}</span><h3>${esc(AREAS[a.area].name)}</h3><p class="muted">${esc(a.note)}</p></div>`).join('')}</div>
${proven.length ? `<section><h2>What to do, in order</h2><p class="muted" style="margin-bottom:12px">Proven: the audit recorded each of these.</p>${proven.map((f, i) => finding(f, i + 1)).join('')}</section>` : ''}
${open.length ? `<section><h2>Worth a look</h2><p class="muted" style="margin-bottom:12px">Signs, not proof: something the audit cannot see from a browser could explain them. Each says how to find out.</p>${open.map((f, i) => finding(f, proven.length + i + 1)).join('')}</section>` : ''}
${matrix(r)}${leads(r)}
<section><h2>Tools on this site</h2>${r.tools.length ? `<div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr><th>Tool</th><th>Account</th></tr></thead><tbody>${r.tools.map((t) => `<tr><td>${esc(t.name)}</td><td class="mono">${t.ids.length ? esc(t.ids.join(', ')) : '<span class="muted">not shown in its requests</span>'}</td></tr>`).join('')}</tbody></table></div>` : '<p class="muted">No analytics or advertising tool was seen.</p>'}
<p class="muted" style="margin-top:10px">${r.banner.found ? `Cookie banner: ${esc(r.banner.cmp ?? 'found, tool not recognised')}${r.banner.reject ? '' : ', without a reject button'}.` : 'Cookie banner: none seen.'}</p></section>
<section id="limits"><h2>What was not checked</h2><ul class="limits">${r.limits.map((l) => `<li>${esc(l)}</li>`).join('')}</ul></section>
${visits(r, b.screenshots)}
<footer>The audit only reads: requests to the tracking tools it knows were recorded and not delivered, so they leave nothing in your reports. ${r.visits.some((x) => x.steps.some((s) => s.role === 'test_lead')) ? 'One test enquiry was sent, as asked, and no order was placed.' : 'No form was sent and no order placed.'} It is a technical check, not legal advice.${b.name ? '' : ` Made with <a href="https://github.com/ChungKiet/tagproof">TagProof</a> ${esc(r.tool.version)}.`}</footer>
</main></body></html>`;
}

const md = (s: string) => s.replace(/([\\`*_[\]<>|])/g, '\\$1').replace(/\n/g, ' ');

export function renderAuditMarkdown(r: AuditReport): string {
  const v = verdict(r);
  const out = [`# Tracking audit of ${hostOf(r)}`, '', `**${v.title}.** ${v.text}`, '', ...(r.summary.next ? [`**Do next:** ${md(r.summary.next)}`, ''] : []), `**Not checked:** ${md(list(r.summary.notChecked ?? ['purchases', 'what your tools counted']))}.`, '', ...(r.compared ? [`**${comparedLine(r.compared)}**`, '', ...COMPARED.flatMap((g) => r.compared![g.key].map((f) => `- ${g.label}: ${md(f.title)}${f.why ? ` (${md(f.why)})` : ''}`)), ''] : []), '| Area | Result | |', '|---|---|---|',
    ...r.areas.map((a) => `| ${AREAS[a.area].name} | ${STATUS[a.status][0]} | ${md(a.note)} |`), ''];
  r.findings.forEach((f, i) => out.push(`## ${i + 1}. ${md(f.title)}`, '', `*${f.severity === 'error' ? 'Fix' : f.certainty === 'check' ? 'Check' : 'Improve'} · ${AREAS[f.area].name}*`, '', md(f.what), '', `**Why it matters:** ${md(f.impact)}`, '', ...(f.certainty === 'check' ? [`**Check first:** ${md(f.verify)}`, ''] : []), `**${f.certainty === 'check' ? 'If it is true' : 'How to fix it'}:** ${md(f.fix)}`, '', ...f.evidence.map((e) => `- ${md(e)}`), ...(f.seen ?? []).map((s) => `- Seen at ${s.n ? `step ${s.n}, ` : ''}"${md(s.step)}" (${md(s.visit)}, ${md(s.device)}; cookies: ${md(s.consent.toLowerCase())}${s.at ? `; ${clock(s.at)}` : ''})`), `- Rule: \`${f.id}\``, ''));
  out.push('## What was not checked', '', ...r.limits.map((l) => `- ${md(l)}`), '');
  return out.join('\n');
}
