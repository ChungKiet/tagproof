/** The audit as something to hand over: one self-contained HTML file (also printed to PDF) and a short Markdown text. */
import { EVENTS, STAGES } from './events.js';
import { trackerName } from './trackers.js';
import { AREAS, type AreaResult, type AuditFinding, type AuditReport, type Compared, type ComparedFinding } from './types.js';
import { VENDOR_NAME } from '../vendors.js';
import { LOGO, MONO, SANS, SIGN, TOKENS } from '../look.js';
import { auditSheet, GUIDE, keyHtml, repairHtml, sheetHtml, type Sheet } from '../sheet.js';
import { SHEET_CSS } from '../sheet-css.js';
import { MOTION_CSS, SCORE_CSS, scoreboard, untracked } from './score.js';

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
  const { errors, checks } = r.summary, nothing = untracked(r);
  if (nothing && !errors) return { tone: 'warn', title: nothing.title, text: 'So there was nothing to check for mistakes, and no score is given. If your team measures another way, or wants no tracking, nothing has to change.' };
  const warnings = r.summary.warnings - checks;
  const look = checks ? `${plural(checks, 'point')} ${checks > 1 ? 'need' : 'needs'} a look from you.` : '';
  if (errors) return { tone: 'bad', title: `${plural(errors, 'problem')} to fix`, text: `${warnings ? `And ${plural(warnings, 'thing')} to improve. ` : ''}${look ? `${look} ` : ''}Start with number 1: the list is in order of importance.` };
  if (warnings || checks) return { tone: 'warn', title: 'No proven problem to fix', text: [warnings ? `${plural(warnings, 'thing')} could be better.` : '', look, r.summary.complete ? '' : 'Not everything could be checked: see "What was not checked".'].filter(Boolean).join(' ') };
  if (r.profile?.buttons.some(b => b.status !== 'seen')) return { tone: 'warn', title: 'Review button tracking', text: 'Some clicks could not be linked to an analytics event. Confirm them before relying on conversion counts.' };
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

function finding(f: AuditFinding, n: number, sheet: Sheet | null): string {
  const check = f.certainty === 'check';
  const [tone, word] = f.severity === 'error' ? ['bad', 'Fix'] : check ? ['none', 'Check'] : ['warn', 'Improve'];
  return `<article id="finding-${n}" class="finding ${check ? 'check' : f.severity}">
    <div class="n">${n}</div>
    <div>
      <h3>${esc(f.title)}</h3>
      <div class="kind"><span class="tag ${tone}">${word}</span> ${esc(AREAS[f.area].name)}</div>
      <p>${esc(f.what)}</p>
      <dl><dt>Why it matters</dt><dd>${esc(f.impact)}</dd>${check ? `<dt>Check first</dt><dd><strong>${esc(f.verify)}</strong></dd><dt>If it is true</dt>` : '<dt>How to fix it</dt>'}<dd>${esc(f.fix)}</dd></dl>
      ${repairHtml(sheet, f.id)}
      ${f.evidence.length ? `<details class="ev"><summary>Evidence (${f.evidence.length})${check ? '' : ' and how to see it yourself'}</summary><ul>${f.evidence.map((e) => `<li>${esc(e)}</li>`).join('')}</ul>${seen(f)}${check ? '' : `<p class="see">${esc(f.verify)}</p>`}<p class="see muted">Rule: <span class="mono">${esc(f.id)}</span></p></details>` : ''}
      ${f.ticket ? `<details class="ticket"><summary>Text for a ticket</summary><pre>${esc(f.ticket)}</pre></details>` : ''}
    </div>
  </article>`;
}

const RESULT = { measured: ['measured', 'good'], not_measured: ['not measured', 'bad'], not_tested: ['not tested', 'none'] } as const;
const buttonStatus = { seen: 'Click event seen', review: 'Check the event', unseen: 'No matching click event seen', untested: 'Not tested' };

// Combine matching observations, keeping a separate row if devices disagree.
export function buttonRows(r: AuditReport) {
  const rows = new Map<string, { label: string; suggested: string; result: string; detail: string; devices: string[] }>();
  for (const b of r.profile?.buttons ?? []) {
    const key = JSON.stringify([b.label, b.suggested, b.status, b.detail]);
    const row = rows.get(key) ?? { label: b.label, suggested: b.suggested, result: buttonStatus[b.status], detail: b.status === 'unseen' ? '' : b.detail, devices: [] };
    row.devices.push(b.device);
    rows.set(key, row);
  }
  return [...rows.values()];
}

/** Each button with the devices it was seen on and a name to start with. */
export function buttonPlan(r: AuditReport) {
  return [...new Map(buttonRows(r).map((b) => [b.label, b])).values()].map((b) => ({ ...b, devices: buttonRows(r).filter((x) => x.label === b.label).flatMap((x) => x.devices) }));
}

function buttonReport(r: AuditReport): string {
  if (!r.profile?.buttons.length) return '';
  const row = (b: ReturnType<typeof buttonRows>[number], result: string) => `<tr><td><strong>${esc(b.label)}</strong><div class="muted">${esc(list([...new Set(b.devices)]))}</div></td><td><code>${esc(b.suggested)}</code></td>${result}</tr>`;
  const table = (heads: string[], rows: string) => `<div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr>${heads.map((h) => `<th>${h}</th>`).join('')}</tr></thead><tbody>${rows}</tbody></table></div>`;
  // Without a tool every line would say the same: nobody was told. What helps is what to measure.
  if (untracked(r)) return `<section class="button-report"><h2>What to measure first</h2>
    <p class="muted">These buttons on the start page lead to a customer, and no tool learns of a click. If you add one, start with them. The names are suggestions.</p>
    ${table(['Button', 'Name for the event'], buttonPlan(r).map((b) => row(b, '')).join(''))}</section>`;
  return `<section class="button-report"><h2>What happens when visitors click?</h2>
    <p class="muted">Selected buttons on the start page. The suggested names are examples. Check missing events against your analytics and server records. A click alone cannot confirm a successful conversion.</p>
    ${table(['Button', 'Suggested event', 'Result'], buttonRows(r).map((b) => row(b, `<td><b>${esc(b.result)}</b>${b.detail ? `<div class="muted">${esc(b.detail)}</div>` : ''}</td>`)).join(''))}</section>`;
}

function leads(r: AuditReport): string {
  if (!r.leads.length) return '';
  return `<section><h2>From visitor to enquiry</h2><p class="muted">The ways to get in touch that the audit found, and whether a tool learns when somebody uses them.</p>
    <div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr><th>Way</th><th>Result</th><th>What happened</th></tr></thead><tbody>${r.leads.map((l) => `<tr><td><strong>${esc(l.name)}</strong></td><td class="${RESULT[l.result][1]}">${RESULT[l.result][0]}</td><td>${esc(l.note)}</td></tr>`).join('')}</tbody></table></div></section>`;
}

const STOP: Record<(typeof STAGES)[number]['stage'], string> = { page: 'Any page', product: 'Product page', add_to_cart: 'Add to cart', checkout: 'Checkout' };

/** The names a developer looks for. */
function eventNames(r: AuditReport): string {
  const vendors = [...new Set(r.matrix.map((c) => c.vendor))];
  if (!r.isShop || !vendors.length) return '';
  return `<details><summary>Names of these events</summary><div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr><th>Step</th>${vendors.map((v) => `<th>${esc(VENDOR_NAME[v])}</th>`).join('')}</tr></thead><tbody>${STAGES.map((s) => `<tr><td>${STOP[s.stage]}</td>${vendors.map((v) => `<td class="mono">${esc(EVENTS[v][s.stage])}</td>`).join('')}</tr>`).join('')}</tbody></table></div></details>`;
}

function visits(r: AuditReport, shots?: Map<string, string>): string {
  return `<section class="visits"><h2>What the audit did</h2>${r.visits.map((v) => `<details class="visit"><summary><strong>${esc(v.name)}</strong> <span class="muted">on a ${esc(v.device)}, ${plural(v.steps.length, 'step')}</span></summary>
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

function observation(n: number | null | undefined): string {
  return n === undefined ? '' : n === null ? 'Not measured' : n === 1 ? '1 event' : String(n) + ' events';
}

export function evidence(f: ComparedFinding): string {
  const v = f.verification;
  if (!v) return '';
  return `<p class="mono">Rule · ${esc(f.id)}</p>
    ${v.observations.map((s) => `<p><b>${esc(s.device)} · ${esc(s.step)}</b> · Original consent · ${esc(s.consent)}
    ${s.previous !== undefined ? `<br>Before · ${observation(s.previous)} &nbsp; → &nbsp; Retest · ${observation(s.current)}` : ''}</p>`).join('')}
    <p><b>Original recommendation</b><br>${esc(v.fix)}</p>`;
}

function compared(c?: Compared): string {
  if (!c) return '';
  const row = (f: ComparedFinding) => `<li>${esc(f.title)}${f.why ? `<div class="muted">${esc(f.why.replace(/^./, (x) => x.toUpperCase()))}.</div>` : ''}${f.verification ? `<details class="verification"><summary>Verification evidence</summary>${evidence(f)}</details>` : ''}</li>`;
  return `<section id="compared"><h2>Since the audit of ${esc(day(c.at))}</h2>${COMPARED.map((g) => `<div class="cmp"><p><span class="tag ${g.tone}">${g.label}</span> <b>${c[g.key].length}</b>${g.text && c[g.key].length ? ` <span class="muted">${g.text}</span>` : ''}</p>${c[g.key].length ? `<ul>${c[g.key].map(row).join('')}</ul>` : ''}</div>`).join('')}${c.notes.map((n) => `<p class="muted">${esc(n)}</p>`).join('')}</section>`;
}

export function renderAuditHtml(r: AuditReport, b: Branding = {}): string {
  const v = verdict(r), sheet = auditSheet(r);
  const proven = r.findings.filter((f) => f.certainty === 'confirmed'), open = r.findings.filter((f) => f.certainty === 'check');
  const ranked = [...proven, ...open], first = ranked[0];
  const at = (id: string) => { const n = ranked.findIndex((f) => f.id === id); return n < 0 ? undefined : `#finding-${n + 1}`; };
  const priority = first?.certainty === 'check' ? 'Verify first' : first?.severity === 'error' ? 'Fix first' : 'Improve first';
  const date = new Date(r.startedAt).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' });
  return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>Tracking audit of ${esc(hostOf(r))}</title>
<style>
  ${TOKENS}
  * { box-sizing:border-box; } body { margin:0; background:var(--bg); color:var(--ink); font:16px/1.5 ${SANS}; overflow-wrap:break-word; } h1,h2,h3,p,dl,dd,ul,ol { margin:0; }
  ${SIGN}
  main, .in, .sample { max-width:1128px; margin:0 auto; padding:0 24px; } main { padding-bottom:56px; } header .in { padding-block:44px 40px; }
  .muted { color:var(--muted); } .mono { font:15px/1.5 ${MONO}; } a { color:var(--route); text-underline-offset:3px; }
  .pdf { margin-left:auto; font-weight:600; font-size:15px; display:flex; flex-wrap:wrap; gap:4px 20px; }
  h1 { font-size:19px; line-height:26px; font-weight:600; margin:0 0 14px; overflow-wrap:anywhere; } .say { display:block; font-size:clamp(38px,5vw,66px); line-height:.98; font-weight:900; letter-spacing:-.028em; text-wrap:balance; } .verdict p { max-width:36em; margin-top:20px; font-size:19px; line-height:1.42; color:var(--muted); }
  section { margin-top:44px; border-top:2px solid var(--ink); padding-top:12px; } h2 { font-size:clamp(25px,2.3vw,31px); line-height:1.1; font-weight:800; letter-spacing:-.017em; margin:4px 0 14px; } h3 { font-size:17px; line-height:24px; overflow-wrap:anywhere; } .finding h3 { font-size:22px; line-height:1.2; font-weight:800; letter-spacing:-.01em; }
  .first { margin-top:36px; } .priority { display:block; color:inherit; text-decoration:none; } .priority b { display:block; font-size:19px; line-height:27px; }
  .scope { margin-top:12px; padding-top:11px; border-top:1px solid var(--line); display:grid; grid-template-columns:120px minmax(0,1fr); gap:0 16px; }
  ${SCORE_CSS} header .score { margin-top:36px; padding-top:22px; border-top:2px solid var(--ink); }
  .tops { list-style:none; padding:0; counter-reset:t; } .tops li { counter-increment:t; display:grid; grid-template-columns:34px minmax(0,1fr); gap:2px 10px; padding:12px 0; border-top:1px solid var(--line); break-inside:avoid; } .tops li::before { content:counter(t); font-size:22px; line-height:27px; font-weight:900; } .tops span { grid-column:2; color:var(--muted); } .tops a { text-decoration:underline; text-decoration-thickness:1px; }
  .who dl { grid-template-columns:repeat(3,minmax(0,1fr)); gap:16px 32px; margin:0; } .who dt { font-weight:800; font-size:17px; }
  .tag { font-weight:700; } .tag.bad,td.bad { color:var(--bad); } .tag.warn,td.warn { color:var(--warn); } .tag.good,td.good { color:var(--good); } .tag.none,td.none { color:var(--muted); } td:is(.bad,.warn,.good) { font-weight:700; }
  .finding { display:grid; grid-template-columns:34px minmax(0,1fr); gap:0 10px; border-top:1px solid var(--line); padding:18px 0 20px; break-inside:avoid; scroll-margin-top:16px; } .finding:target h3 { text-decoration:underline; text-underline-offset:4px; }
  .finding .n { font-size:22px; line-height:1.2; font-weight:900; } .finding p { max-width:76ch; margin-top:8px; } .finding .see { font-size:15px; } .kind { color:var(--muted); font-size:15px; }
  dl { display:grid; grid-template-columns:120px minmax(0,1fr); gap:6px 16px; margin:12px 0 10px; } dt { font-weight:600; }
  details summary { cursor:pointer; font-weight:600; font-size:15px; padding:3px 0; } .finding ul { padding-left:18px; margin-top:6px; color:var(--muted); font-size:15px; overflow-wrap:anywhere; }
  .scroll { overflow-x:auto; margin-top:8px; } table { width:100%; border-collapse:collapse; } th,td { text-align:left; padding:9px 16px 9px 0; border-bottom:1px solid var(--line); vertical-align:top; } th { font-size:15px; font-weight:600; color:var(--muted); }
  .button-report { break-inside:avoid; } code { font:15px/1.5 ${MONO}; }
  .limits { padding-left:20px; } .limits li { margin-bottom:6px; }
  .visit { border-top:1px solid var(--line); padding:8px 0; } .visit:last-child { border-bottom:1px solid var(--line); } .visit summary { font-size:15px; font-weight:400; } .visit ol { list-style:none; padding:0; margin-top:8px; } .visit li { padding:10px 0; border-top:1px solid var(--line); break-inside:avoid; }
  .step { display:flex; gap:14px; } .step > div { min-width:0; } .step img { width:120px; max-height:150px; object-fit:cover; object-position:top; border:1px solid var(--line); flex:none; } .url { overflow-wrap:anywhere; }
  .step .sent { margin-top:4px; } .step .sent span:not(:last-child)::after { content:", "; } .step .sent em { color:var(--muted); }
  footer { margin-top:48px; padding-top:14px; border-top:1px solid var(--line); font-size:15px; color:var(--muted); }
  table.seen { font-size:15px; } table.seen td, table.seen th { padding-block:6px; } table.seen .mono { overflow-wrap:anywhere; }
  .ticket pre { white-space:pre-wrap; overflow-wrap:anywhere; margin:6px 0 0; padding:12px 14px; background:var(--soft); font:15px/1.5 ${MONO}; }
  .verification { padding-block:6px; } .verification p { margin:6px 0; } .verification summary { cursor:pointer; font-weight:700; }
  .cmp { border-top:1px solid var(--line); padding:10px 0; } .cmp ul { margin-top:4px; padding-left:18px; }
  .sample { display:flex; flex-wrap:wrap; gap:4px 20px; padding-block:11px; } .sample strong { margin-right:auto; }
  ${SHEET_CSS}
  .table { background:var(--table); padding:34px 0 56px; -webkit-print-color-adjust:exact; print-color-adjust:exact; } .table-h { display:flex; flex-wrap:wrap; gap:14px 26px; align-items:center; justify-content:space-between; margin-bottom:44px; } .table h2 { margin:0; } .table details { margin-top:44px; } .table + main > .first { margin-top:44px; }
  .then { display:grid; grid-template-columns:auto auto minmax(0,1fr); gap:20px 40px; align-items:center; margin:20px 0; padding:26px 28px; background:var(--soft); break-inside:avoid; } .then figure { margin:0; } .then figcaption { font-weight:700; margin-top:18px; } .finding .then p { margin:0; max-width:27em; } .then .pt { --s:64px; }
  @media (max-width:640px) { main, .in, .sample { padding-inline:18px; } header .in { padding-block:28px 26px; } .brand { flex-wrap:wrap; } .pdf { width:100%; margin:0 0 14px; } .then { grid-template-columns:auto auto; justify-content:start; } .then p { grid-column:1 / -1; } .table { padding-block:26px 32px; } .table-h { margin-bottom:24px; } .sample strong { width:100%; }
    section { margin-top:36px; } .first h2 { margin-bottom:2px; } .priority b { font-size:17px; line-height:23px; } .scope { margin-top:8px; padding-top:8px; line-height:21px; } dl, .scope, .who dl { grid-template-columns:1fr; gap:2px; } .who dl { gap:10px; } dd { margin-bottom:8px; } .finding { grid-template-columns:24px minmax(0,1fr); } }
  @media print { .pdf, section > details:not([open],.visit) { display:none; } main, .in { max-width:none; padding-inline:0; } header .in { padding-block:22px 20px; } main { padding:0; } .bar { margin-top:-6px; } .say { font-size:44px; } .table { padding:18px 22px 24px; margin:0 0 30px; break-inside:avoid; } .table-h { margin-bottom:34px; } .pr.wide { display:table; } .pr.tall { display:none; } .pr { --s:50px; } .pr th { font-size:12px; overflow-wrap:normal; padding-right:6px; } .pr tbody th { font-size:11.5px; } .pr :is(small,.wd) { font-size:11.5px; } .pr :is(.cut,.out) { padding-left:12px; } .pr td { padding-right:8px; } .sheet { margin:0 22px; padding:18px 14px; } .sheet::before { content:""; } .guide { grid-template-columns:1fr 1fr; margin-top:22px; padding-top:16px; } .guide li { font-size:12.5px; } .guide .pt { --s:28px; } h2 { break-after:avoid; } tr { break-inside:avoid; } p { break-inside:avoid; } h2 + .muted { break-after:avoid; } .scroll + .muted { break-before:avoid; } }
  @media print { body { font-size:14px; } .verdict p { font-size:16px; margin-top:12px; } h2 { font-size:22px; } .finding h3 { font-size:18px; } .finding .n, .tops li::before { font-size:18px; line-height:22px; } .priority b { font-size:16px; line-height:22px; } .kind, .finding .see, th { font-size:13px; } .mono, code { font-size:12.5px; } dl, .scope { grid-template-columns:104px minmax(0,1fr); } .finding { padding:13px 0 14px; } .tops li { padding:9px 0; }
    .first + .table { margin-top:30px; } header .score { margin-top:18px; padding-top:14px; gap:12px 26px; grid-template-columns:190px minmax(0,1fr); } .sc-n { gap:12px; } .sc-n strong { font-size:38px; } .sc-n small { font-size:13px; } .sc-n span, .sc-a small { font-size:11.5px; } .ht { width:74px; height:74px; } .sc-a { gap:0 16px; font-size:13px; } .sc-a li { padding:7px 0; gap:9px; } .mk { width:21px; height:21px; }
    .who { break-inside:avoid; } .finding > div > :is(p,dl) { margin-block:6px; } section { margin-top:30px; } .then { padding:16px 20px; margin:12px 0 6px; } .then .pt { --s:48px; }
    .appendix h3 { margin-top:18px; break-after:avoid; } .appendix details { margin-top:4px; } .appendix summary { display:none; } .appendix { font-size:13.5px; } .appendix :is(table.seen,li,.see,.mono,.see) { font-size:12.5px !important; } .appendix ul { break-after:avoid; padding-left:18px; margin:4px 0; color:var(--muted); } }
  ${MOTION_CSS}
  @page { size:A4; margin:14mm; }
</style></head><body>
<div class="bar"><div class="in"><div class="brand">${b.logo ? `<img src="${esc(b.logo)}" alt="${esc(b.name ?? '')}">` : ''}${!b.logo && !b.name ? LOGO : ''}${!b.logo || b.name ? `<span>${esc(b.name ?? 'TagProof')}</span>` : ''}${b.pdf ? '<span class="pdf"><a href="summary.pdf">One page (PDF)</a><a href="audit.pdf">Everything (PDF)</a></span>' : ''}</div></div></div>
<header><div class="in">
  <h1>Tracking audit of ${esc(hostOf(r))}</h1>
  <div class="verdict ${v.tone}"><strong class="say">${esc(v.title)}</strong><p>${esc(v.text)}</p></div>
  <p class="muted" style="margin-top:10px">${esc(date)}, ${plural(r.pages.visited, 'page')} checked${r.platform ? ` on ${esc(r.platform)}` : ''}, seen on a ${r.devices.map(esc).join(' and a ')}.${r.profile ? ` Likely site type: <b>${esc(r.profile.type)}</b>.` : ''}</p>
  ${scoreboard(r)}
</div></header>
${sheet ? `<div class="table"><div class="in"><div class="table-h"><h2>What each tool was told</h2>${keyHtml(sheet, esc)}</div><div class="sheet">${sheetHtml(sheet, esc, at)}${GUIDE}</div>${eventNames(r)}</div></div>` : ''}
<main>
<section class="first">${first ? `<h2>${priority}</h2><ol class="tops">${ranked.slice(0, 3).map((f, i) => `<li><a class="priority" href="#finding-${i + 1}"><b>${esc(f.title)}</b></a><span>${esc(f.impact)}</span></li>`).join('')}</ol>${ranked.length > 3 ? `<p class="scope"><b>And then</b><span><a href="#todo">${ranked.length - 3} more, in order</a></span></p>` : ''}` : '<h2>What comes next</h2>'}
  ${r.summary.next ? `<p class="scope"><b>Do next</b><span>${esc(r.summary.next)}</span></p>` : ''}
  <p class="scope"><b>Not checked</b><span>${esc(list(r.summary.notChecked ?? ['purchases', 'what your tools counted']).replace(/^./, (x) => x.toUpperCase()))}. This audit sees browser activity only. <a href="#limits">See limits</a></span></p>
</section>
${compared(r.compared)}
<section class="who"><h2>Who needs which part</h2><dl>
  <div><dt>You decide</dt><dd>Everything up to here: the result, the parts of the check and what comes first.</dd></div>
  <div><dt>You repair</dt><dd>${first ? '<a href="#todo">What to do, in order</a>: each point with its reason, the repair and the proof.' : 'There is nothing to repair in the part that was checked.'}</dd></div>
  <div><dt>You verify</dt><dd><a href="#tools">The tools that were seen</a> and <a href="#limits">what was not checked</a>, before you rely on the result.</dd></div>
</dl></section>
${proven.length ? `<section id="todo"><h2>What to do, in order</h2><p class="muted" style="margin-bottom:12px">Proven: the audit recorded each of these.</p>${proven.map((f, i) => finding(f, i + 1, sheet)).join('')}</section>` : ''}
${open.length ? `<section${proven.length ? '' : ' id="todo"'}><h2>Worth a look</h2><p class="muted" style="margin-bottom:12px">Signs, not proof: something the audit cannot see from a browser could explain them. Each says how to find out.</p>${open.map((f, i) => finding(f, proven.length + i + 1, sheet)).join('')}</section>` : ''}
${buttonReport(r)}
${leads(r)}
<section id="tools"><h2>Tools on this site</h2>${r.tools.length ? `<div class="scroll" tabindex="0" role="region" aria-label="Table, scrolls sideways on a small screen"><table><thead><tr><th>Tool</th><th>Account</th></tr></thead><tbody>${r.tools.map((t) => `<tr><td>${esc(t.name)}</td><td class="mono">${t.ids.length ? esc(t.ids.join(', ')) : '<span class="muted">not shown in its requests</span>'}</td></tr>`).join('')}</tbody></table></div>` : '<p class="muted">No analytics or advertising tool was seen.</p>'}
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
  if (r.profile) {
    out.push('## Likely site type', '', md(r.profile.type) + ' · ' + md(r.profile.reason), '');
    if (r.profile.buttons.length) out.push('## Button checks', '', ...buttonRows(r).map(b =>
      '- ' + [b.label, list(b.devices), b.result, b.detail, 'Suggested event ' + b.suggested].filter(Boolean).map(md).join(' · ')), '');
  }
  out.push('## What was not checked', '', ...r.limits.map((l) => `- ${md(l)}`), '');
  return out.join('\n');
}
