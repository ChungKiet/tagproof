/**
 * The sheet of an audit: one square for each step of a visit on each device, printed with one ink for each tool. When every
 * tool was told once, the inks fall together and print black. It is drawn from the report and from nothing else, and a
 * place where nobody looked is dashed: it never looks like a pass. The service draws the same (server/internal/api/sheet.go).
 */
import type { AuditFinding, AuditReport, VisitSummary } from './audit/types.js';
import { VENDOR_NAME, VENDOR_SHORT } from './vendors.js';

export interface Ink { key: string; state: '' | 'miss' | 'dbl' }
export interface Patch { cls: string; inks: Ink[]; word: string; /** Proven: it gets the red ring. */ bad: boolean; /** The finding that proves it. */ find?: string; /** Wrong in the audit before this one, right now. */ fixed?: boolean }
export interface Sheet { cols: { name: string; note: string; cls: string }[]; rows: { name: string; cells: Patch[] }[]; tools: { key: string; name: string }[] }

const STAGES = [['page', 'Any page'], ['product', 'Product page'], ['add_to_cart', 'Add to cart'], ['checkout', 'Checkout']] as const;
const ORDER = ['ga4', 'meta', 'tiktok'];
const inkOf = (vendor: string, i: number) => ({ ga4: 'y', meta: 'c', tiktok: 'm' })[vendor] ?? ['x', 'z'][i % 2]!;
const short = (vendor: string) => (VENDOR_SHORT as Record<string, string>)[vendor] ?? vendor;
const and = (xs: string[]) => (xs.length < 2 ? xs.join('') : xs.length > 3 ? `${xs.slice(0, 2).join(', ')} and ${xs.length - 2} more` : `${xs.slice(0, -1).join(', ')} and ${xs.at(-1)}`);
const plain = (cls: string, word: string): Patch => ({ cls, inks: [], word, bad: false });
const quiet = [['Before the cookie answer', 'too early'], ['After a refusal', 'told anyway']] as const;
const proves = (f: AuditFinding) => f.severity === 'error' && f.certainty !== 'check';

function told(vendors: string[], state: (v: string) => 'told' | 'miss' | 'dbl' | 'none'): Patch {
  const inks: Ink[] = [], miss: string[] = [], dbl: string[] = [], open: string[] = [];
  let got = 0;
  vendors.forEach((v, i) => {
    const s = state(v);
    if (s === 'none') { open.push(short(v)); return; }
    if (s === 'miss') miss.push(short(v)); else got++;
    if (s === 'dbl') dbl.push(short(v));
    inks.push({ key: inkOf(v, i), state: s === 'told' ? '' : s });
  });
  const p = { inks, bad: false };
  if (!got && !miss.length) return plain('off', 'not checked');
  if (miss.length) return { ...p, cls: got ? 'some' : 'none', word: !got && miss.length > 1 && !open.length ? 'Nobody was told' : `${and(miss)} ${miss.length > 1 ? 'were' : 'was'} not told` };
  if (dbl.length) return { ...p, cls: 'twice', word: `${and(dbl)} twice` };
  if (open.length) return { ...p, cls: 'part', word: `${and(open)} not checked` };
  return { ...p, cls: 'ok', word: got > 1 ? 'every tool was told' : 'the tool was told' };
}

export function auditSheet(r: AuditReport): Sheet | null {
  if (!r.matrix.some((c) => c.count !== null)) return null;
  const rank = (v: string) => (ORDER.includes(v) ? ORDER.indexOf(v) : ORDER.length);
  const vendors: string[] = [...new Set(r.matrix.map((c) => c.vendor as string))].sort((a, b) => rank(a) - rank(b));
  const devices = [...new Set(r.matrix.map((c) => c.device))];
  const count = (v: string, s: string, d: string) => r.matrix.find((c) => c.vendor === v && c.stage === s && c.device === d)?.count ?? null;
  const findingOf = (d: string, ...ids: string[]) => {
    for (const id of ids) {
      const f = r.findings.find((x) => (id.endsWith('*') ? x.id.startsWith(id.slice(0, -1)) : x.id === id) && (!x.seen?.length || x.seen.some((s) => s.device === d)));
      if (f) return f;
    }
    return undefined;
  };
  const banner = r.banner.found && r.visits.some((v) => v.steps[0]?.role);
  const stages = r.isShop ? STAGES : STAGES.slice(0, 1);
  const cols = [...(banner ? quiet.map(([name]) => ({ name, note: 'must stay empty', cls: '' })) : []), ...stages.map(([, name], i) => ({ name, note: '', cls: banner && !i ? 'cut' : '' })), ...(r.isShop ? [{ name: 'Purchase', note: '', cls: 'out' }] : [])];

  const silent = (d: string, at: number): Patch => {
    const f = at ? findingOf(d, 'consent-after-reject', 'cookies-after-reject') : findingOf(d, 'consent-before');
    if (!f) {
      const step = (v: VisitSummary, role: string) => v.steps.findIndex((s) => s.role === role && s.ok);
      const looked = r.visits.some((v) => v.device === d && (at ? step(v, 'reject') >= 0 && v.steps.slice(step(v, 'reject') + 1).some((s) => s.ok) : step(v, 'home') >= 0 && (step(v, 'accept') >= 0 || step(v, 'reject') >= 0)));
      return looked ? plain('clear', 'nothing was sent, as it should be') : plain('off', 'not checked');
    }
    const names = new Set<string>();
    for (const line of f.evidence) {
      const m = /^(.{2,40}?) (?:sent|received) .*?(?:\(([^()]*)\))?$/.exec(line);
      if (m && (!m[2] || m[2].split(', ').includes(d))) names.add(m[1]!.replace(/ pixel$/i, ''));
    }
    const late = quiet[at]![1];
    return { cls: names.size ? 'early' : 'clear', word: names.size ? `${and([...names])}, ${late}` : `cookies stored, ${late}`, bad: proves(f), find: f.id, inks: vendors.flatMap((v, i) => (names.has(short(v)) ? [{ key: inkOf(v, i), state: '' as const }] : [])) };
  };
  const step = (d: string, s: string): Patch => {
    const doubled = (v: string) => findingOf(d, `duplicate-${v}-${s}`, `duplicate-${v}-${s}-*`) ?? (s === 'page' ? [findingOf(d, 'crawl-duplicate_page_view')].find((f) => f?.what.startsWith(short(v))) : undefined);
    const p = told(vendors, (v) => { const n = count(v, s, d); return n === null ? 'none' : !n ? 'miss' : doubled(v) ? 'dbl' : 'told'; });
    const proof = vendors.map((v) => { const n = count(v, s, d); return n === null ? undefined : n ? doubled(v) : findingOf(d, `shop-missing-${v}-${s}`) ?? findingOf(d, `shop-none-${v}`); }).find(Boolean);
    return proof ? { ...p, find: proof.id, bad: proves(proof), word: p.cls === 'twice' && proof.id === 'crawl-duplicate_page_view' ? `${p.word}, on other pages` : p.word } : p;
  };
  const name = (d: string) => (['computer', 'phone', 'tablet'].includes(d) ? `On a ${d}` : d.replace(/^./, (x) => x.toUpperCase()).replace(/-/g, ' '));
  return mended(r, {
    cols,
    rows: devices.map((d) => ({ name: name(d), cells: [...(banner ? [silent(d, 0), silent(d, 1)] : []), ...stages.map(([s]) => step(d, s)), ...(r.isShop ? [plain('off', 'not checked')] : [])] })),
    tools: vendors.map((v, i) => ({ key: inkOf(v, i), name: (VENDOR_NAME as Record<string, string>)[v] ?? v })),
  }, name);
}

/** The step that a finding is about. Only these have a square that can turn from wrong to right. */
function stepOf(id: string): string | undefined {
  if (id === 'consent-before') return quiet[0][0];
  if (/^(consent|cookies)-after-reject$/.test(id)) return quiet[1][0];
  const at = /^(?:shop-missing|duplicate)-(?:ga4|meta|tiktok)-(page|product|add_to_cart|checkout)(?:-|$)/.exec(id)?.[1];
  return STAGES.find(([key]) => key === at)?.[1];
}

/** Marks the squares whose proven problem is gone: on that device the audit did the same step again. */
function mended(r: AuditReport, m: Sheet, name: (device: string) => string): Sheet {
  for (const f of r.compared?.fixed ?? []) {
    const j = m.cols.findIndex((c) => c.name === stepOf(f.id));
    if (j < 0 || f.severity !== 'error') continue;
    for (const o of f.verification?.observations ?? []) {
      const p = m.rows.find((x) => x.name === name(o.device))?.cells[j];
      if (p && !p.find && (p.cls === 'ok' || p.cls === 'clear')) p.fixed = true;
    }
  }
  return m;
}

const RING = '<svg class="ring" viewBox="0 0 120 120" aria-hidden="true"><path pathLength="1" d="M34 14 C64 1 110 13 114 55 C117 97 81 117 49 113 C16 108 3 80 7 50 C10 27 31 11 71 9"/></svg>';
/** `i` and `j`: the place in the order in which the squares are printed. */
export const patchHtml = (p: Patch, i = 0, j = 0) => `<span class="ptw${p.fixed ? ' mended' : ''}" style="--i:${i};--j:${j}"><span class="pt ${p.cls}" aria-hidden="true">${p.inks.map((k) => `<i class="${k.key}${k.state ? ` ${k.state}` : ''}"></i>`).join('')}</span>${p.bad || p.fixed ? RING : ''}</span>`;
export const keyHtml = (m: Sheet, esc: (v: unknown) => string) => `<div class="key">${m.tools.map((t) => `<span><i class="${t.key}"></i>${esc(t.name)}</span>`).join('')}</div>`;

/** `link`: where the finding of a square is on the page. */
export function sheetHtml(m: Sheet, esc: (v: unknown) => string, link: (find: string) => string | undefined = () => undefined, only?: 'wide' | 'tall'): string {
  const cell = (p: Patch, i: number, j: number) => {
    const said = !p.fixed && (p.cls === 'ok' || (p.cls === 'clear' && !p.bad)), to = p.find && link(p.find);
    const body = `${patchHtml(p, i + j, j)}<em class="wd${p.bad ? '' : ' q'}${said ? ' said' : ''}">${p.fixed ? 'fixed, ' : ''}${esc(p.word)}</em>`;
    return to ? `<a href="${esc(to)}">${body}</a>` : `<span class="cell">${body}</span>`;
  };
  const cls = (c: string) => (c ? ` class="${c}"` : ''), note = (n: string) => (n ? `<small>${esc(n)}</small>` : '');
  const wide = () => `<table class="pr wide"><thead><tr><td></td>${m.cols.map((c) => `<th scope="col"${cls(c.cls)}>${esc(c.name)}${note(c.note)}</th>`).join('')}</tr></thead><tbody>${m.rows.map((r, i) => `<tr><th scope="row">${esc(r.name)}</th>${r.cells.map((p, j) => `<td${cls(m.cols[j]!.cls)}>${cell(p, i, j)}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
  const tall = () => `<table class="pr tall"><thead><tr><td></td>${m.rows.map((r) => `<th scope="col">${esc(r.name)}</th>`).join('')}</tr></thead><tbody>${m.cols.map((c, j) => `<tr><th scope="row">${esc(c.name)}${note(c.note)}</th>${m.rows.map((r, i) => `<td>${cell(r.cells[j]!, i, j)}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
  return only === 'wide' ? wide() : only === 'tall' ? tall() : `${wide()}\n${tall()}`;
}

/** A square that stands for an answer, not for a place on the sheet. */
export const example = (cls: string, inks = 0): string => patchHtml({ ...plain(cls, ''), inks: ['y', 'c', 'm'].slice(0, inks).map((key) => ({ key, state: '' as const })) });
export const GUIDE = `<ul class="guide" aria-label="How to read the squares">${([[example('ok', 3), 'Solid', 'Every tool was told, once.'], [example('early', 3), 'Colour', 'Too early, twice, or not every tool.'], [example('none'), 'Empty frame', 'It happened, and nobody was told.'], [example('off'), 'Dashed', "We did not look there, so we don't know."]] as const).map(([p, name, text]) => `<li>${p}<span><b>${name}</b> ${text}</span></li>`).join('')}</ul>`;

/** The square of a finding as it is, as it has to become, and that in words. */
export function repair(m: Sheet | null, find: string): { pair: string; goal: string } | null {
  for (const r of m?.rows ?? []) {
    const at = r.cells.findIndex((p) => p.find === find);
    if (at < 0) continue;
    const now = r.cells[at]!, empty = !!m!.cols[at]!.note;
    // The inks that have to go are still there for who sees them leave; without motion they are not seen.
    const then = `<span class="ptw then"><span class="pt ${empty ? 'clear' : 'ok'}" aria-hidden="true">${[...new Set(now.inks.map((k) => k.key))].map((k) => `<i class="${k}${empty ? ' was' : ''}"></i>`).join('')}</span></span>`;
    return { goal: empty ? 'The square has to be empty: nothing is sent until the visitor agrees.' : 'The square has to turn solid: every tool is told, once.',
      pair: `<div class="pair"><figure>${patchHtml(now, r.cells.indexOf(now))}<figcaption>Now</figcaption></figure><figure>${then}<figcaption>After the repair</figcaption></figure></div>` };
  }
  return null;
}

/** What needs no work, from the squares that are right. */
export function fine(m: Sheet | null): string[] {
  const out: string[] = [], low = (s: string) => s.replace(/^./, (c) => c.toLowerCase());
  for (const [cls, text] of [['ok', 'Every tool was told once'], ['clear', 'Nothing was sent']] as const) {
    const places = new Map<string, string[]>(); // where it was right → the steps
    m?.cols.forEach((c, j) => {
      const on = m.rows.filter((r) => r.cells[j]!.cls === cls && !r.cells[j]!.bad && !r.cells[j]!.find).map((r) => low(r.name));
      if (on.length) places.set(on.join(' and '), [...(places.get(on.join(' and ')) ?? []), cls === 'clear' ? low(c.name) : `“${c.name}”`]);
    });
    for (const [where, steps] of places) out.push(`${text} ${cls === 'ok' ? 'at ' : ''}${steps.length > 1 ? `${steps.slice(0, -1).join(', ')} and ${steps.at(-1)}` : steps[0]}, ${where}.`);
  }
  return out;
}
