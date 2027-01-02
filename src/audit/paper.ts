/** The full report on paper: a cover with the site's own sheet, one page for who decides, then the work, the proof and the limits. */
import type { Page } from 'playwright';
import type { AuditFinding, AuditReport } from './types.js';
import { AREAS } from './types.js';
import { saidAbove, brandHtml, clock, closing, compareLines, cookieBanner, dateOf, esc, eventNames, hostOf, leak, lede, notChecked, ranked, scope, steps, verdict, ways, whatWasFine, buttonPlan, type Branding } from './report.js';
import { PAPER_CSS } from './report-css.js';
import { scoreboard, untracked } from './score.js';
import { PAPER } from '../look.js';
import { auditSheet, example, GUIDE, keyHtml, repair, sheetHtml, type Sheet } from '../sheet.js';
import { SHEET_CSS } from '../sheet-css.js';

export const cut = (s: string, n: number) => (s.length <= n ? s : `${s.slice(0, n).replace(/\s+\S*$/, '')} …`);
export const sheetOfPaper = (title: string, body: string) => `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>${esc(title)}</title><style>
  ${PAPER}
  ${SHEET_CSS}
  ${PAPER_CSS}
</style></head><body>${body}</body></html>`;
export const say = (r: AuditReport) => { const { title } = verdict(r); return `<h1 class="p-say${title.length > 20 ? ' lot' : ''}">${esc(title)}</h1>`; };
export const brand = (b: Branding) => `<span class="brand">${brandHtml(b)}</span>`;

/** The first three things to do, with three lines for each text. */
export function firstThree(r: AuditReport): string {
  const groups = ranked(r), three = groups.flatMap((g) => g.list.map((f) => ({ f, check: g.kind === 'check' }))).slice(0, 3);
  if (!three.length || (untracked(r) && r.findings.length === 1)) return '';
  const title = { fix: 'Fix first', improve: 'Improve first', check: 'Look at these first' }[groups[0]!.kind];
  return `<h2 class="sub">${title}</h2><ol class="three">${three.map(({ f, check }) => `<li><h3 class="clip3">${esc(cut(f.title, 160))}</h3><p class="clip3">${esc(cut(check ? f.verify : f.fix, 320))}</p></li>`).join('')}</ol>`;
}

/** The buttons that lead to a customer where no tool is there to hear them. */
export const firstButtons = (r: AuditReport) => (untracked(r) && r.profile?.buttons.length
  ? `<h2 class="sub">What to measure first</h2><p class="quiet">No tool learns of a click on these buttons. If you add one, start here. The names are suggestions.</p><ul class="btns">${buttonPlan(r).map((b) => `<li>${example('none')}<span><b>${esc(b.label)}</b><br><code>${esc(b.suggested)}</code></span></li>`).join('')}</ul>` : '');

export const line = (title: string, text: string) => `<div class="p-not"><b>${title}</b><span>${esc(text)}</span></div>`;

function point(f: AuditFinding, n: number, kind: 'fix' | 'improve' | 'check', sheet: Sheet | null): string {
  const square = kind === 'fix' ? repair(sheet, f.id) : null, dl = (t: string, d: string) => `<div><dt>${t}</dt><dd>${d}</dd></div>`;
  const on = [...new Set((f.seen ?? []).map((s) => s.device))];
  return `<section class="p-point${kind === 'fix' ? '' : ' soft'}" data-part="todo" data-most="${kind === 'fix' ? 2 : 3}"><div><p class="pn">${n}</p>${square?.pair ?? ''}</div><div><h3>${esc(f.title)}</h3>
    <p class="kind"><b>${{ fix: 'Fix', improve: 'Improve', check: 'Check' }[kind]}</b> ${esc(AREAS[f.area].name)}${on.length ? `, on a ${esc(on.join(' and a '))}` : ''}</p><p>${esc(f.what)}</p>${leak(f)}
    <dl>${dl('Why it matters', esc(f.impact))}${kind === 'check' ? dl('Check first', `<b>${esc(f.verify)}</b>`) + dl('If it is true', esc(f.fix)) : dl('How to fix it', `${esc(f.fix)}${square ? ` ${square.goal}` : ''}`)}</dl></div></section>`;
}

function proof(f: AuditFinding, n: number, check: boolean): string {
  const places = (f.seen ?? []).map((s) => `“${s.step}” on the ${s.device}${s.at ? `, ${clock(s.at)}` : ''}`);
  return `<section class="proof" data-part="proof"><div><h3>${n}. ${esc(f.title)}</h3><p class="see"><code>${esc(f.id)}</code></p></div><div><ul>${f.evidence.map((e) => `<li>${esc(e)}</li>`).join('')}${places.length ? `<li>Seen at ${esc([...new Set(places)].join('; '))}</li>` : ''}</ul>${check ? '' : `<p class="see">${esc(f.verify)}</p>`}</div></section>`;
}

/** Everything in the order of the pages. `inPages` cuts it into sheets, because only then is it known what fits. */
export function renderPaper(r: AuditReport, b: Branding = {}): string {
  const sheet = auditSheet(r), groups = ranked(r), host = esc(hostOf(r)), only = r.findings.length === 1 ? untracked(r) : undefined;
  const head = (part: string, title: string, text = '', fresh = false) => `<div class="part-h" data-part="${part}"${fresh ? ' data-fresh' : ''}><h2>${title}</h2>${text ? `<p>${text}</p>` : ''}</div>`;
  const row = (title: string, body: string) => (body ? `<dl class="spec" data-part="checked"><div><dt>${title}</dt><dd>${body}</dd></div></dl>` : '');
  const plain = (xs: string[]) => (xs.length ? `<div class="plain">${xs.map((x) => `<span>${x}</span>`).join('')}</div>` : '');
  const visits = new Map<string, string[]>();
  for (const v of r.visits) visits.set(v.name, [...(visits.get(v.name) ?? []), `on a ${v.device}, ${steps(v.steps.length)}${v.stopped ? ` (stopped: ${v.stopped})` : ''}`]);
  let n = 0, e = 0;
  const points = only ? row('Before you add a tool', plain([esc(only.verify), esc(only.fix), esc(only.impact)])).replace('data-part="checked"', 'data-part="minute"')
    : groups.map((g, i) => `${i ? head('todo', g.title, g.note) : head('todo', 'What to do, in order', `${g.title}. ${g.note}`, true)}${g.list.map((f) => point(f, ++n, g.kind, sheet)).join('')}`).join('');
  const count = r.findings.length;
  return sheetOfPaper(`Tracking audit of ${hostOf(r)}`, `<article class="a4 front"><div class="leaf"><div class="p-sheet">
    <div class="run">${brand(b)}<span>${esc(dateOf(r))}</span></div>
    <p class="p-host">${host}</p>${say(r)}
    <p class="p-lede">${sheet ? 'This is the site’s own proof sheet: what each tool was told at every step of a visit. Solid is right, a red ring is a proven problem, and dashed was not checked.' : esc(lede(r))}</p>
    ${sheet ? sheetHtml(sheet, esc, undefined, 'tall') : firstButtons(r) || GUIDE}
    <div class="foot-run"><span>Tracking audit</span>${sheet ? keyHtml(sheet, esc) : ''}</div></div></div></article>
<div id="flow" data-foot="Tracking audit of ${host}">
  <div class="part-h" data-part="minute" data-fresh><h2>In one minute</h2><p>${esc(`${verdict(r).title}. ${lede(r)} ${scope(r)}`.replace(/ {2,}/g, ' '))}</p></div>
  <div data-part="minute">${scoreboard(r, { note: (s) => cut(s, 90) })}</div>
  <div data-part="minute">${firstThree(r)}${r.compared ? line('What changed', compareLines(r.compared)) : ''}${r.summary.next && !saidAbove(r) ? line('Do next', r.summary.next) : ''}${line('Not checked', `${notChecked(r)} This audit sees browser activity only.`)}</div>
  <div data-part="minute"><h2 class="sub">Who needs which part</h2><div class="p-routes">
    <div><b>You decide</b><p>Pages 1 and 2: the result${count && !only ? ', and what comes first' : ''}.</p></div>
    <div><b>You repair</b><p>${count && !only ? `<span data-pages="todo"></span>: ${count === 1 ? 'one point' : `${count} points, in order`}. <span data-pages="proof"></span><span>: the proof.</span>` : 'There is nothing to repair in the part that was checked.'}</p></div>
    <div><b>You verify</b><p><span data-pages="checked"></span>: what was checked, and what was not.</p></div></div></div>
  ${points}
  ${count && !only ? head('proof', 'Evidence, for the person who repairs', '', count > 3) + groups.flatMap((g) => g.list.map((f) => proof(f, ++e, g.kind === 'check'))).join('') : ''}
  ${head('checked', 'What was checked', '', true)}
  ${row('Fixed since the last audit', plain((r.compared?.fixed ?? []).map((f) => esc(f.title))))}
  ${row('Cannot be compared, so the ticket stays open', plain((r.compared?.unsure ?? []).map((f) => esc(`${f.title}${f.why ? `: ${f.why}` : ''}`))))}
  ${row('What was fine', plain(whatWasFine(r, sheet).map(esc)))}
  ${row('What was not checked', plain((r.limits.length ? r.limits : [notChecked(r)]).map(esc)))}
  ${row('From a click to an enquiry', untracked(r) ? '' : plain(ways(r).map((w) => `<b>${esc(w.name)}</b>: ${esc([...new Set(w.answers.map((a) => `${a.says.toLowerCase()}${w.answers.length > 1 ? ` on the ${a.device}` : ''}`))].join(', '))}.${w.note ? ` ${esc(w.note)}` : ''}`)))}
  ${row('Tools on this site', plain([...(r.tools.length ? r.tools.map((t) => `${esc(t.name)} ${t.ids.length ? `<code>${esc(t.ids.join(', '))}</code>` : '(account not shown in its requests)'}`) : ['No analytics or advertising tool was seen.']), esc(cookieBanner(r))]))}
  ${row('Names of these events', eventNames(r))}
  ${row('What the audit did', plain([...visits].map(([name, on]) => `<b>${esc(name)}</b> ${esc(on.join('; '))}.`)))}
  <p class="quiet end" data-part="checked">${closing(r, b)}</p>
</div>`);
}

/**
 * Runs in the browser. Moves the parts onto sheets, each as long as it has room, and writes the page numbers. A part that
 * is too long for a sheet of its own is set smaller, and if that is not enough its sheet grows: nothing is ever cut off.
 */
function cutIntoPages(): void {
  const flow = document.querySelector<HTMLElement>('#flow')!, pages: HTMLElement[] = [], of = new Map<string, number[]>();
  const over = (leaf: HTMLElement) => leaf.scrollHeight > leaf.clientHeight + 1;
  const open = () => {
    const a4 = document.createElement('article'), leaf = document.createElement('div'), foot = document.createElement('p');
    a4.className = 'a4'; leaf.className = 'leaf'; foot.className = 'foot-run'; foot.append(document.createElement('span'), document.createElement('span'));
    leaf.append(foot); a4.append(leaf); flow.before(a4); pages.push(leaf);
  };
  const put = (x: Element) => { const leaf = pages.at(-1)!; leaf.insertBefore(x, leaf.lastElementChild); return leaf; };
  for (const x of [...flow.children] as HTMLElement[]) {
    if (!pages.length || x.dataset.fresh !== undefined) open();
    const before = pages.at(-1)!, full = Number(x.dataset.most) <= before.querySelectorAll(':scope > [data-most]').length;
    const leaf = put(x), heading = x.previousElementSibling;
    const first = !heading || (heading.matches('.part-h') && !heading.previousElementSibling);
    if ((full || over(leaf)) && !first) {
      open();
      if (heading.matches('.part-h')) put(heading);
      put(x);
    }
    const now = pages.at(-1)!;
    for (let k = 0.95; over(now) && k > 0.6; k -= 0.05) now.style.setProperty('--k', k.toFixed(2));
    if (over(now)) now.parentElement!.classList.add('long');
  }
  flow.remove();
  pages.forEach((leaf, i) => leaf.querySelectorAll<HTMLElement>('[data-part]').forEach((x) => of.set(x.dataset.part!, [...new Set([...(of.get(x.dataset.part!) ?? []), i + 2])])));
  const where = (part: string) => { const at = of.get(part) ?? []; return at.length > 1 ? `Pages ${at[0]} ${at.length > 2 ? 'to' : 'and'} ${at.at(-1)}` : `Page ${at[0]}`; };
  document.querySelectorAll<HTMLElement>('[data-pages]').forEach((x) => {
    x.textContent = where(x.dataset.pages!);
    // Few points have their proof on the same page.
    if (x.dataset.pages === 'proof' && where('proof') === where('todo')) { x.textContent = 'The proof is there too.'; x.nextElementSibling?.remove(); }
  });
  pages.forEach((leaf, i) => {
    const [left, right] = leaf.lastElementChild!.children, proof = leaf.querySelector('.p-point') && !leaf.querySelector('.proof') && of.get('proof')?.[0];
    left!.textContent = `${flow.dataset.foot}${proof ? `. The proof begins on page ${proof}.` : ''}`; right!.textContent = `${i + 2} / ${pages.length + 1}`;
  });
  // The cover is one sheet, whatever a site is called.
  const cover = document.querySelector<HTMLElement>('.front .leaf')!, paper = cover.querySelector('.p-sheet')!;
  const spill = () => paper.lastElementChild!.getBoundingClientRect().bottom > paper.getBoundingClientRect().bottom - 8;
  for (let k = 0.95; spill() && k > 0.5; k -= 0.05) cover.style.setProperty('--k', k.toFixed(2));
}

export async function printPaper(page: Page, html: string): Promise<Buffer> {
  await page.emulateMedia({ media: 'print' });
  await page.setContent(html, { waitUntil: 'load' });
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  await page.evaluate(cutIntoPages);
  return page.pdf({ printBackground: true, preferCSSPageSize: true, tagged: true, outline: true });
}
