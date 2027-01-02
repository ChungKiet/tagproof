/** The audit on one sheet of paper, for somebody who decides and does not repair. */
import type { Page } from 'playwright';
import type { AuditReport } from './types.js';
import { compareLines, dateOf, esc, hostOf, lede, notChecked, scope, ways, type Branding } from './report.js';
import { brand, cut, firstButtons, firstThree, line, say, sheetOfPaper } from './paper.js';
import { scoreboard, untracked } from './score.js';
import { auditSheet, keyHtml, sheetHtml } from '../sheet.js';

export function renderOnePage(r: AuditReport, b: Branding = {}): string {
  const sheet = auditSheet(r), more = untracked(r) && r.findings.length === 1 ? 0 : r.findings.length - 3, clicks = untracked(r) ? [] : ways(r);
  return sheetOfPaper(`Tracking audit of ${hostOf(r)}, on one page`, `<article class="a4"><div class="leaf">
  <div class="run">${brand(b)}<span>Tracking audit, ${esc(dateOf(r))}</span></div>
  <p class="p-host">${esc(hostOf(r))}</p>${say(r)}
  <p class="p-lede clip3">${esc(r.compared ? compareLines(r.compared) : lede(r))}${r.summary.next ? ` Do next: ${esc(cut(r.summary.next.replace(/^[A-Z](?=[a-z])/, (c) => c.toLowerCase()), 260))}` : ''}</p>
  ${scoreboard(r, { note: (s) => cut(s, 60) })}
  ${sheet ? `<div class="p-table"><div class="p-table-h"><h2>What each tool was told</h2>${keyHtml(sheet, esc)}</div><div class="p-sheet">${sheetHtml(sheet, esc, undefined, 'wide')}</div></div>` : firstButtons(r)}
  ${firstThree(r)}
  ${clicks.length ? `<div class="spare"><h2 class="sub">From a click to an enquiry</h2><ul class="btns">${clicks.slice(0, 6).map((w) => `<li>${w.answers[0]!.square}<span><b>${esc(cut(w.name, 60))}</b><br>${esc([...new Set(w.answers.map((a) => a.says))].join(', '))}</span></li>`).join('')}</ul></div>` : ''}
  ${line('Not checked', `${notChecked(r)} The audit sees only what the browser sends.`)}
  <p class="foot-run"><span>${more > 0 ? `${more} more point${more > 1 ? 's' : ''} and the evidence are` : 'The evidence is'} in the full report. ${esc(scope(r))} A technical check, not legal advice.</span></p>
</div></article>`);
}

export const pagesIn = (pdf: Buffer) => (pdf.toString('latin1').match(/\/Type\s*\/Page\b(?!s)/g) ?? []).length;

/** One page is a promise: what can be spared goes, then the letters get smaller. */
export async function printOnePage(page: Page, html: string): Promise<Buffer> {
  await page.emulateMedia({ media: 'print' });
  await page.setContent(html, { waitUntil: 'load' });
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  await page.evaluate(() => {
    const leaf = document.querySelector<HTMLElement>('.leaf')!, over = () => leaf.scrollHeight > leaf.clientHeight + 1;
    for (let k = 1; over() && k > 0.9; k -= 0.02) leaf.style.setProperty('--k', k.toFixed(2));
    if (over()) leaf.querySelector('.spare')?.remove();
    for (let k = 0.9; over() && k > 0.3; k -= 0.03) leaf.style.setProperty('--k', k.toFixed(2));
  });
  return page.pdf({ printBackground: true, preferCSSPageSize: true, tagged: true });
}
