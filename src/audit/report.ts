/** The audit as something to hand over: one self-contained HTML file (also printed to PDF) and a short Markdown text. */
import { EVENTS, STAGES } from './events.js';
import { trackerName } from './trackers.js';
import { AREAS, type AreaResult, type AuditFinding, type AuditReport, type Compared, type ComparedFinding } from './types.js';
import { VENDOR_NAME } from '../vendors.js';
import { LOGO, TOKENS } from '../look.js';
import { auditSheet, example, fine, GUIDE, keyHtml, repair, sheetHtml, type Sheet } from '../sheet.js';
import { SHEET_CSS } from '../sheet-css.js';
import { PAGE_CSS } from './report-css.js';
import { scoreboard, untracked } from './score.js';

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
  if (errors) return { tone: 'bad', title: `${plural(errors, 'problem')} to fix`, text: `${warnings ? `And ${plural(warnings, 'thing')} to improve. ` : ''}${look}`.trim() };
  if (warnings || checks) return { tone: 'warn', title: 'No proven problem to fix', text: [warnings ? `${plural(warnings, 'thing')} could be better.` : '', look, r.summary.complete ? '' : 'Not everything could be checked: see "What was not checked".'].filter(Boolean).join(' ') };
  if (r.profile?.buttons.some(b => b.status !== 'seen')) return { tone: 'warn', title: 'Review button tracking', text: 'Some clicks could not be linked to an analytics event. Confirm them before relying on conversion counts.' };
  if (!r.summary.complete) return { tone: 'warn', title: 'Not fully checked', text: 'No problem in the part that was checked, but the site did not let the audit do everything. What is missing is listed under "What was not checked".' };
  return { tone: 'good', title: 'No problem found', text: 'Everything that was checked works as it should.' };
}

export const STATUS: Record<AreaResult['status'], [string, string]> = { pass: ['OK', 'good'], warning: ['Improve', 'warn'], fail: ['Fix', 'bad'], skipped: ['Not checked', 'none'], partial: ['Not fully checked', 'warn'] };

export const list = (xs: string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`);
export const clock = (iso: string) => `${iso.slice(11, 19)} UTC`;
const pageOf = (url: string) => { try { const u = new URL(url); return u.pathname + u.search; } catch { return url; } };

const scroll = (label: string, table: string) => `<div class="scroll" tabindex="0" role="region" aria-label="${esc(label)}">${table}</div>`;

function seen(f: AuditFinding): string {
  if (!f.seen?.length) return '';
  return scroll(`Where it was seen: ${f.title}`, `<table class="seen"><thead><tr><th>Step</th><th>Device</th><th>Cookies</th><th>Page</th><th>Time</th></tr></thead><tbody>${f.seen.map((s) => `<tr><td>${s.n ? `${s.n}. ` : ''}${esc(s.step)}<small>${esc(s.visit)}</small></td><td>${esc(s.device)}</td><td>${esc(s.consent)}</td><td class="mono">${esc(pageOf(s.url))}</td><td class="mono">${s.at ? esc(clock(s.at)) : ''}</td></tr>`).join('')}</tbody></table>`);
}

/** The findings as they are worked through: proven and wrong, proven and less urgent, and signs that a person has to look at. */
export function ranked(r: AuditReport): { title: string; note: string; kind: 'fix' | 'improve' | 'check'; list: AuditFinding[] }[] {
  const proven = r.findings.filter((f) => f.certainty !== 'check'), bad = proven.filter((f) => f.severity === 'error'), rest = proven.filter((f) => f.severity !== 'error'), look = r.findings.filter((f) => f.certainty === 'check');
  const one = (xs: AuditFinding[], a: string, b: string) => (xs.length === 1 ? a : b);
  return ([
    { title: 'Fix', note: one(bad, 'Proven: the audit recorded it.', 'Proven: the audit recorded each of these.'), kind: 'fix', list: bad },
    { title: 'Improve', note: bad.length ? 'Also proven, and less urgent.' : one(rest, 'Proven: the audit recorded it.', 'Proven: the audit recorded each of these.'), kind: 'improve', list: rest },
    { title: 'Look at it yourself', note: one(look, 'A sign, not proof: something a browser cannot see could explain it.', 'Signs, not proof: something a browser cannot see could explain them.'), kind: 'check', list: look },
  ] as const).filter((g) => g.list.length).map((g) => ({ ...g, list: [...g.list] }));
}

/** The masked part of a page address is what the reader has to look at. */
export function leak(f: AuditFinding): string {
  const m = f.area === 'privacy' ? /^(?:https?:\/\/[^/\s]+)?(\/\S*[?&])([^=&\s]+=[^&\s]*\*\*\*[^&\s]*)(\S*)$/.exec(f.evidence[0] ?? '') : null;
  return m ? `<p><code class="addr">${esc(m[1])}<mark>${esc(m[2])}</mark>${esc(m[3])}</code></p>` : '';
}

const fold = (title: string, body: string, cls = '') => `<details class="fold${cls}"><summary>${title}</summary>${body}</details>`;

/** The picture of the first place where a finding was seen. */
function shot(f: AuditFinding, r: AuditReport, shots?: Map<string, string>): string {
  for (const s of f.seen ?? []) {
    const v = r.visits.find((x) => x.name === s.visit && x.device === s.device), step = s.n ? v?.steps[s.n - 1] : v?.steps.find((x) => x.name === s.step);
    const img = step?.screenshot && shots?.get(step.screenshot);
    if (img) return `<figure class="shot"><img src="${img}" alt="" loading="lazy"><figcaption>${esc(s.step)}, on a ${esc(s.device)}</figcaption></figure>`;
  }
  return '';
}

function point(f: AuditFinding, n: number, kind: 'fix' | 'improve' | 'check', r: AuditReport, sheet: Sheet | null, shots?: Map<string, string>): string {
  const check = kind === 'check', square = kind === 'fix' ? repair(sheet, f.id) : null;
  const again = r.compared?.open.find((x) => x.id === f.id)?.verification && evidence(r.compared.open.find((x) => x.id === f.id)!);
  const fresh = r.compared?.fresh.some((x) => x.id === f.id) ? '<b>New.</b> ' : '';
  const part = (title: string, text: string) => `<div><h5>${title}</h5><p>${esc(text)}</p></div>`;
  return `<details class="point${kind === 'fix' ? '' : ' light'}"${n === 1 ? ' open' : ''}>
    <summary><span class="n"><i aria-hidden="true"></i><b aria-hidden="true"></b></span>
      <div><h4>${esc(f.title)}</h4><p>${fresh}${check ? `<b>Check first.</b> ${esc(f.verify)}` : esc(f.impact)}</p>${leak(f)}</div>
      ${square?.pair ?? ''}<span class="show">${check ? 'If it is true' : kind === 'fix' && f.evidence.length ? 'How to fix it, and the proof' : 'How to fix it'}</span></summary>
    <div class="inside"><span class="mark" id="finding-${n}"></span>
      ${part('What happens', f.what)}${check ? part('Why it matters', f.impact) + part('If it is true', f.fix) : part('How to fix it', `${f.fix}${square ? ` ${square.goal}` : ''}`)}
      ${f.evidence.length ? fold(check ? 'Evidence' : 'Evidence, and how to see it yourself', `<div><ul>${f.evidence.map((e) => `<li>${esc(e)}</li>`).join('')}</ul>${seen(f)}${shot(f, r, shots)}${check ? '' : `<p>${esc(f.verify)}</p>`}<p class="quiet small">Rule: <code>${esc(f.id)}</code></p></div>`) : ''}
      ${again ? fold('Before and after', `<div class="verification">${again}</div>`) : ''}
      ${f.ticket ? fold('Text for a ticket', `<pre class="ticket mono">${esc(f.ticket)}</pre>`) : ''}
    </div></details>`;
}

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

const ANSWER: Record<string, [string, string]> = { seen: ['ok', 'Click event seen'], unseen: ['none', 'No matching event'], review: ['part', 'Check event'], untested: ['off', 'Not tested'], measured: ['ok', 'Measured'], not_measured: ['none', 'Not measured'], not_tested: ['off', 'Not tested'] };
export interface Way { name: string; /** One answer, or one for each device. */ answers: { device?: string; square: string; says: string }[]; note: string }

/** The clicks that were tried and the enquiries: both ask whether a tool learned of it. The page of the service has the same (button_checks.go). */
export function ways(r: AuditReport): Way[] {
  const buttons = r.profile?.buttons ?? [], rows: Way[] = [], stop = (s: string) => `${s.replace(/\.+$/, '')}.`;
  const answer = (status: string, device?: string) => ({ device, square: example(ANSWER[status]![0]), says: ANSWER[status]![1] });
  for (const name of new Set(buttons.map((b) => b.label))) {
    const own = r.devices.flatMap((d) => buttons.filter((b) => b.label === name && b.device === d).slice(0, 1)), notes = new Map<string, string[]>();
    for (const b of own) if (b.detail) notes.set(stop(b.detail), [...(notes.get(stop(b.detail)) ?? []), b.device]);
    const open = own.find((b) => b.status !== 'seen');
    rows.push({ name, answers: own.map((b) => answer(b.status, b.device)), note: [...[...notes].map(([text, on]) => (on.length < own.length ? `On the ${on.join(' and ')}: ${text}` : text)), ...(open ? [`Suggested event name: ${open.suggested}.`] : [])].join(' ') });
  }
  for (const l of r.leads) rows.push({ name: l.name, answers: [answer(l.result)], note: l.note });
  return rows;
}

function clicks(r: AuditReport): string {
  // Without a tool every line would say the same: nobody was told. What helps is what to measure.
  if (untracked(r) && r.profile?.buttons.length) return `<section id="clicks"><h2>What to measure first</h2><p class="quiet intro">These buttons on the start page lead to a customer, and no tool learns of a click. If you add one, start with them. The names are suggestions.</p>
    <ul class="first">${buttonPlan(r).map((b) => `<li>${example('none')}<span>${esc(b.label)}</span><code>${esc(b.suggested)}</code></li>`).join('')}</ul></section>`;
  const rows = ways(r), device = r.devices.length > 1 ? r.devices : [];
  if (!rows.length) return '';
  const cell = (a: Way['answers'][number] | undefined, all: boolean) => `<td${all ? ` colspan="${Math.max(1, device.length)}" class="all"` : ''}>${a ? `<span class="got-it">${a.square}<span>${a.says}${all && a.device && device.length ? `<small>on the ${esc(a.device)} only</small>` : ''}</span></span>` : ''}</td>`;
  return `<section id="clicks"><h2>From a click to an enquiry</h2><p class="quiet intro">Did a tool learn of it when a visitor used these? Check missing events against your analytics and server records. A click alone cannot confirm an enquiry or a booking.</p>
    <table class="ways"><thead><tr><th scope="col">Way to reach you</th>${device.length ? device.map((d) => `<th scope="col">On a ${esc(d)}</th>`).join('') : '<th scope="col">Result</th>'}<th scope="col">What happened</th></tr></thead>
    <tbody>${rows.map((w) => `<tr><th scope="row">${esc(w.name)}</th>${w.answers.length === 1 ? cell(w.answers[0], true) : device.map((d) => cell(w.answers.find((a) => a.device === d), false)).join('')}<td class="all quiet">${esc(w.note)}</td></tr>`).join('')}</tbody></table></section>`;
}

const STOP: Record<(typeof STAGES)[number]['stage'], string> = { page: 'Any page', product: 'Product page', add_to_cart: 'Add to cart', checkout: 'Checkout' };

/** The names a developer looks for. */
export function eventNames(r: AuditReport): string {
  const vendors = [...new Set(r.matrix.map((c) => c.vendor))];
  if (!r.isShop || !vendors.length) return '';
  // <wbr>: a narrow column breaks a name between its words
  return `<table class="seen"><thead><tr><th>Step</th>${vendors.map((v) => `<th>${esc(VENDOR_NAME[v])}</th>`).join('')}</tr></thead><tbody>${STAGES.map((s) => `<tr><td>${STOP[s.stage]}</td>${vendors.map((v) => `<td class="mono">${esc(EVENTS[v][s.stage]).replace(/_|(?<=[a-z])(?=[A-Z])/g, '$&<wbr>')}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
}

export const cookieBanner = (r: AuditReport) => (r.banner.found ? `Cookie banner: ${r.banner.cmp ?? 'found, tool not recognised'}${r.banner.reject ? '' : ', without a reject button'}.` : 'Cookie banner: none seen.');
export const steps = (n: number) => plural(n, 'step');

function visits(r: AuditReport, shots?: Map<string, string>): string {
  return r.visits.map((v) => fold(`<span>${esc(v.name)} <small>on a ${esc(v.device)}, ${steps(v.steps.length)}</small></span>`, `<ol>${v.steps.map((s) => {
    const told = new Map<string, Map<string, number>>(); // tool → its events, and how often
    for (const h of s.hits) { const tool = told.get(toolName(h.destination)) ?? new Map<string, number>(); told.set(toolName(h.destination), tool.set(h.event, (tool.get(h.event) ?? 0) + 1)); }
    for (const t of s.trackers) if (!told.has(toolName(t))) told.set(toolName(t), new Map());
    const img = s.screenshot ? shots?.get(s.screenshot) : undefined;
    return `<li><div>${img ? `<img src="${img}" alt="" loading="lazy">` : ''}<b>${esc(s.name)}</b>${s.ok ? '' : ' <b>(did not work)</b>'} <span class="mono quiet">${esc(pageOf(s.url))}</span><br><span class="quiet">${told.size ? [...told].map(([tool, events]) => `${esc(tool)}${events.size ? `: ${[...events].map(([e, n]) => `${esc(e)}${n > 1 ? ` ×${n}` : ''}`).join(', ')}` : ''}`).join('. ') : 'nothing sent'}</span></div></li>`;
  }).join('')}</ol>${v.stopped ? `<p class="quiet">Stopped here: ${esc(v.stopped)}.</p>` : ''}`, ' visit')).join('');
}

export const COMPARED: { key: 'fixed' | 'open' | 'fresh' | 'unsure'; label: string; tone: string; text: string }[] = [
  { key: 'fixed', label: 'Fixed', tone: 'good', text: 'The audit did the same step again and the problem is gone. Its ticket can be closed.' },
  { key: 'open', label: 'Still there', tone: 'bad', text: '' },
  { key: 'fresh', label: 'New', tone: 'warn', text: '' },
  { key: 'unsure', label: 'Cannot be compared', tone: 'none', text: 'Not seen this time, but the audit did not look at the same place. Keep the ticket open.' },
];
const day = (iso: string) => new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' });
export const compareLines = (c: Compared) => `Since ${day(c.at)}: ${c.fixed.length} fixed, ${c.open.length} still there, ${c.fresh.length} new, ${c.unsure.length} cannot be compared.`;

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

const why = (f: ComparedFinding) => (f.why ? ` ${f.why.replace(/^./, (x) => x.toUpperCase()).replace(/\.?$/, '.')}` : '');

/** What changed since the audit before this one: one line, what is fixed with its square, and what nobody can tell. */
function compared(c: Compared | undefined): string {
  if (!c) return '';
  const row = (f: ComparedFinding, square: string, text: string) => `<li>${square}<div>${esc(f.title)} <span class="quiet">${esc(text)}</span>${f.verification ? fold('Verification evidence', `<div class="verification">${evidence(f)}</div>`) : ''}</div></li>`;
  const group = (key: 'fixed' | 'unsure') => c[key].map((f) => row(f, example(key === 'fixed' ? 'ok' : 'off', key === 'fixed' ? 3 : 0), key === 'fixed' ? 'Fixed: the same step was done again and the problem is gone.' : `Cannot be compared, so keep the ticket open.${why(f)}`)).join('');
  return `<div id="compared"><p class="since"><span>Since the audit of ${esc(day(c.at))}:</span>${COMPARED.map((g) => `<span${g.key === 'open' && c.open.length ? ' class="pen"' : ''}><b>${c[g.key].length}</b> ${g.label.toLowerCase()}</span>`).join('')}</p>
    ${c.fixed.length + c.unsure.length ? `<ul class="fixed">${group('fixed')}${group('unsure')}</ul>` : ''}${c.fresh.filter((f) => f.why).map((f) => `<p class="quiet small">New: ${esc(f.title)}.${esc(why(f))}</p>`).join('')}${c.notes.map((n) => `<p class="quiet small">${esc(n)}</p>`).join('')}</div>`;
}

/** An agency's own logo; without one the first letters of its name; else ours. */
export function brandHtml(b: Branding): string {
  const letters = (b.name ?? '').split(/\s+/).map((w) => [...w][0]?.toUpperCase() ?? '').slice(0, 2).join('');
  return `${b.logo ? `<img src="${esc(b.logo)}" alt="${esc(b.name ?? '')}">` : b.name ? `<span class="plate" aria-hidden="true">${esc(letters)}</span>` : LOGO}${!b.logo || b.name ? `<span>${esc(b.name || 'TagProof')}</span>` : ''}`;
}

export const dateOf = (r: AuditReport) => day(r.startedAt);
export const notChecked = (r: AuditReport) => `${list(r.summary.notChecked ?? ['purchases', 'what your tools counted']).replace(/^./, (x) => x.toUpperCase())}.`;
/** The sentence under the answer. */
export const lede = (r: AuditReport) => `${r.compared?.fixed.length ? `${r.compared.fixed.length} ${r.compared.fixed.length > 1 ? 'are' : 'is'} fixed since the last audit. ` : ''}${verdict(r).text}`;
export const scope = (r: AuditReport) => `${plural(r.pages.visited, 'page')}${r.platform ? ` on ${r.platform}` : ''}, seen on a ${r.devices.join(' and a ')}.${r.profile ? ` Likely site type: ${r.profile.type}.` : ''}`;
export const closing = (r: AuditReport, b: Branding) => `The audit only reads: requests to the tracking tools it knows were recorded and not delivered, so they leave nothing in your reports. ${r.visits.some((x) => x.steps.some((s) => s.role === 'test_lead')) ? 'One test enquiry was sent, as asked, and no order was placed.' : 'No form was sent and no order placed.'} It is a technical check, not legal advice.${b.name ? '' : ` Made with <a href="https://github.com/ChungKiet/tagproof">TagProof</a> ${esc(r.tool.version)}.`}`;
/** What was seen to be right, in sentences. */
export function whatWasFine(r: AuditReport, sheet: Sheet | null): string[] {
  const parts = untracked(r) ? [] : r.areas.filter((a) => a.status === 'pass').map((a) => AREAS[a.area].name);
  return [...fine(sheet), ...(parts.length ? [`Nothing to repair in: ${list(parts)}.`] : [])];
}

/** The next step is what the first point says already. */
export const saidAbove = (r: AuditReport) => r.findings[0]?.verify === r.summary.next;

function todo(r: AuditReport, sheet: Sheet | null, shots?: Map<string, string>): string {
  const next = r.summary.next && !saidAbove(r) ? `<p class="next">${esc(r.summary.next)}</p>` : '', only = r.findings.length === 1 ? untracked(r) : undefined;
  if (only) return `<section id="todo"><h2>Before you add a tool</h2>${compared(r.compared)}<div class="tells"><div><h5>Check first</h5><p>${esc(only.verify)}</p></div><div><h5>If you want these numbers</h5><p>${esc(only.fix)} ${esc(only.impact)}</p></div></div></section>`;
  if (!r.findings.length) return `<section id="todo"><h2>${r.summary.complete ? 'Nothing to repair' : 'Nothing to repair in the part that was checked'}</h2>${next}${compared(r.compared)}</section>`;
  let n = 0;
  return `<section class="points" id="todo"><h2>What to do, in order</h2>${next}${compared(r.compared)}
    ${ranked(r).map((g) => `<h3>${g.title} <span>${g.note}</span></h3>${g.list.map((f) => point(f, ++n, g.kind, r, sheet, shots)).join('')}`).join('\n')}</section>`;
}

export function renderAuditHtml(r: AuditReport, b: Branding = {}): string {
  const v = verdict(r), sheet = auditSheet(r), order = ranked(r).flatMap((g) => g.list), fixable = order.length && !(order.length === 1 && untracked(r));
  const to = (n: number) => (n < 0 || !fixable ? undefined : `#finding-${n + 1}`), right = whatWasFine(r, sheet), names = eventNames(r);
  const row = (title: string, body: string, id = '') => (body ? `<div${id ? ` id="${id}"` : ''}><dt>${title}</dt><dd>${body}</dd></div>` : '');
  const ul = (xs: string[]) => (xs.length ? `<ul>${xs.map((x) => `<li>${x}</li>`).join('')}</ul>` : '');
  return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>Tracking audit of ${esc(hostOf(r))}</title>
<style>
  ${TOKENS}
  ${SHEET_CSS}
  ${PAGE_CSS}
</style></head><body>
<div class="bar client"><div class="in"><a class="brand" href="#cover">${brandHtml(b)}</a>${b.pdf ? '<div class="pdfs"><span class="quiet">PDF</span> <a href="summary.pdf" aria-label="One page, PDF">One page</a> <a href="audit.pdf" aria-label="Everything, PDF">Everything</a></div>' : ''}</div></div>
<header><div class="table cover" id="cover"><div class="in">
  <div class="sheet">
    <div class="cover-h"><p>Tracking audit of ${esc(hostOf(r))}</p><p class="quiet">${esc(dateOf(r))}</p></div>
    <h1><span class="say-ink" data-say="${esc(v.title)}">${esc(v.title)}</span></h1>
    <p class="lede">${esc(lede(r))}</p>
    <p class="meta">${esc(scope(r))}</p>
    ${sheet ? `<div class="told"><h2>What each tool was told</h2>${keyHtml(sheet, esc)}</div>${sheetHtml(sheet, esc, (id) => to(order.findIndex((f) => f.id === id)))}` : ''}
    ${scoreboard(r, { link: (area) => to(order.findIndex((f) => f.area === area)) })}
    <div class="films" aria-hidden="true"><i class="y"></i><i class="c"></i></div>
  </div>
  ${sheet ? GUIDE : ''}
  <div class="routes">
    <div><h2>You decide</h2><p>You have just read your part.${fixable ? ' Give point 1 to the person who looks after your tags.' : ''}</p></div>
    <div><h2>You repair</h2><p>${fixable ? '<a href="#todo">What to do, in order</a>: each point with its reason, the repair and the proof.' : untracked(r) ? '<a href="#todo">Before you add a tool</a>: what to check first.' : '<a href="#todo">What comes next</a>: there is nothing to repair in the part that was checked.'}</p></div>
    <div><h2>You verify</h2><p><a href="#checked">What was checked</a>, and what was not, before you rely on the result.</p></div>
  </div>
</div></div></header>
<main class="body in">
${untracked(r) ? clicks(r) + todo(r, sheet, b.screenshots) : todo(r, sheet, b.screenshots) + clicks(r)}
<section id="checked"><h2>What was checked</h2><dl class="spec">
  ${row('What was fine', ul(right.map(esc)))}
  ${row('What was not checked', ul((r.limits.length ? r.limits : [notChecked(r)]).map(esc)), 'limits')}
  ${row('Tools on this site', ul([...(r.tools.length ? r.tools.map((t) => `<span class="row"><span>${esc(t.name)}</span> ${t.ids.length ? `<code>${esc(t.ids.join(', '))}</code>` : '<span class="quiet">account not shown in its requests</span>'}</span>`) : ['No analytics or advertising tool was seen.']), `<span class="quiet">${esc(cookieBanner(r))}</span>`]), 'tools')}
  ${row('Names of these events', names && scroll('Names of these events', names))}
  ${row('What the audit did', r.visits.length ? `<div class="visits">${visits(r, b.screenshots)}</div>` : '')}
</dl></section>
<footer>${closing(r, b)}</footer>
</main></body></html>`;
}

const md = (s: string) => s.replace(/([\\`*_[\]<>|])/g, '\\$1').replace(/\n/g, ' ');

export function renderAuditMarkdown(r: AuditReport): string {
  const v = verdict(r);
  const out = [`# Tracking audit of ${hostOf(r)}`, '', `**${v.title}.** ${v.text}`, '', ...(r.summary.next ? [`**Do next:** ${md(r.summary.next)}`, ''] : []), `**Not checked:** ${md(list(r.summary.notChecked ?? ['purchases', 'what your tools counted']))}.`, '', ...(r.compared ? [`**${compareLines(r.compared)}**`, '', ...COMPARED.flatMap((g) => r.compared![g.key].map((f) => `- ${g.label}: ${md(f.title)}${f.why ? ` (${md(f.why)})` : ''}`)), ''] : []), '| Area | Result | |', '|---|---|---|',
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
