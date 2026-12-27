/** The audit on one sheet of paper, for somebody who decides and does not repair. */
import type { Page } from 'playwright';
import { AREAS, type AuditReport } from './types.js';
import { comparedLine, esc, hostOf, list, STATUS, verdict, type Branding } from './report.js';
import { LOGO, PAPER, SANS, SIGN } from '../look.js';
import { auditSheet, keyHtml, sheetHtml } from '../sheet.js';
import { SHEET_CSS } from '../sheet-css.js';

const SHOWN = 5;
const cut = (s: string, n: number) => (s.length <= n ? s : `${s.slice(0, n).replace(/\s+\S*$/, '')} …`);

export function renderOnePage(r: AuditReport, b: Branding = {}): string {
  const v = verdict(r), sheet = auditSheet(r);
  const proven = r.findings.filter((f) => f.certainty === 'confirmed'), top = (proven.length ? proven : r.findings).slice(0, SHOWN), more = r.findings.length - top.length;
  const date = new Date(r.startedAt).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' });
  const word = (f: (typeof top)[number]) => (f.severity === 'error' ? ['Fix', 'bad'] : f.certainty === 'check' ? ['Check', 'none'] : ['Improve', 'warn']);
  return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Tracking audit of ${esc(hostOf(r))}, on one page</title><style>
  ${PAPER} @page { size:A4; margin:12mm; } * { box-sizing:border-box; } body,h1,h2,p,ol,ul { margin:0; padding:0; }
  body { color:var(--ink); font:12.5px/1.5 ${SANS}; overflow-wrap:anywhere; -webkit-print-color-adjust:exact; print-color-adjust:exact; } .muted { color:var(--muted); } a { color:inherit; }
  ${SIGN} .brand { min-height:34px; font-size:16px; } .brand img { max-height:32px; } .brand svg { width:22px; height:22px; }
  h1 { font-size:14px; font-weight:600; margin:12px 0 2px; } .verdict strong { display:block; font-size:34px; line-height:1; font-weight:900; letter-spacing:-.028em; margin-bottom:8px; } h2 { font-size:15px; font-weight:800; margin:16px 0 0; padding:7px 0 5px; border-top:2px solid var(--ink); }
  .bad { --tone:var(--bad); } .warn { --tone:var(--warn); } .good { --tone:var(--good); } .none { --tone:var(--muted); }
  .tag { color:var(--tone); font-weight:700; } ol { list-style:none; } ol li { display:grid; grid-template-columns:62px minmax(0,1fr); gap:0 10px; padding:6px 0; border-top:1px solid var(--line); break-inside:avoid; }
  .areas { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:0 16px; } .areas div { padding:5px 0; border-top:1px solid var(--line); } .areas b { display:block; }
  ${SHEET_CSS} .table { background:var(--table); padding:10px 14px 14px; margin-top:12px; } .table h2 { border:0; margin:0; padding:0; } .table-h { display:flex; align-items:center; justify-content:space-between; margin-bottom:8px; } .key { padding:4px 8px; font-size:11.5px; gap:4px 14px; } .key i { width:12px; height:12px; border-width:1.5px; }
  .sheet { margin:0; padding:14px 16px 12px; } .sheet::before { content:none; } .pr.wide { display:table; } .pr.tall { display:none; } .pr { --s:34px; --l:2px; } .pr th { font-size:11.5px; padding-bottom:9px; } .pr tbody th { font-size:12px; } .pr :is(small,.wd) { font-size:10.5px; } .pr td { padding:0 6px 12px 0; } .pr :is(.cut,.out) { padding-left:12px; }
  footer { margin-top:14px; padding-top:7px; border-top:1px solid var(--line); font-size:11px; color:var(--muted); }
</style></head><body>
<div class="bar"><div class="brand">${b.logo ? `<img src="${esc(b.logo)}" alt="${esc(b.name ?? '')}">` : ''}${!b.logo && !b.name ? LOGO : ''}${!b.logo || b.name ? `<span>${esc(b.name ?? 'TagProof')}</span>` : ''}</div></div>
<header><h1>Tracking audit of ${esc(hostOf(r))}</h1>
<div class="verdict"><strong>${esc(v.title)}</strong>${r.compared ? `${esc(comparedLine(r.compared))}<br>` : ''}${r.summary.next ? `Do next: ${esc(cut(r.summary.next, 260))}` : ''}</div>
<p class="muted">${esc(date)}, <a href="${esc(r.origin)}">${esc(r.origin)}</a>, ${r.pages.visited} page${r.pages.visited === 1 ? '' : 's'} checked, seen on a ${r.devices.map(esc).join(' and a ')}</p></header>
${sheet ? `<div class="table"><div class="table-h"><h2>What each tool was told</h2>${keyHtml(sheet, esc)}</div><div class="sheet">${sheetHtml(sheet, esc)}</div></div>` : ''}
${top.length ? `<h2>${proven.length ? 'Most important first' : 'Worth a look'}</h2><ol>${top.map((f) => { const [w, c] = word(f); return `<li><span class="tag ${c}">${w}</span><div><b>${esc(cut(f.title, 140))}</b><br><span class="muted">${esc(cut(f.certainty === 'check' ? f.verify : f.fix, 300))}</span></div></li>`; }).join('')}</ol>${more > 0 ? `<p class="muted">And ${more} more in the full report.</p>` : ''}` : ''}
<h2>What was looked at</h2><div class="areas">${r.areas.map((a) => `<div><b>${esc(AREAS[a.area].name)}</b><span class="tag ${STATUS[a.status][1]}">${STATUS[a.status][0]}</span> <span class="muted">${esc(cut(a.note, 90))}</span></div>`).join('')}</div>
<h2>Not checked</h2><p>${esc(list(r.summary.notChecked ?? ['purchases', 'what your tools counted']).replace(/^./, (c) => c.toUpperCase()))}. The audit sees what the browser sends, not what a tool counted.</p>
<footer>The full report has the evidence, the way to repeat each finding and every limit. A technical check, not legal advice.${b.name ? '' : ` Made with TagProof ${esc(r.tool.version)}.`}</footer>
</body></html>`;
}

export const pagesIn = (pdf: Buffer) => (pdf.toString('latin1').match(/\/Type\s*\/Page\b(?!s)/g) ?? []).length;

/** One page is a promise: a long one is printed smaller. */
export async function printOnePage(page: Page, html: string): Promise<Buffer> {
  await page.setContent(html, { waitUntil: 'load' });
  let pdf: Buffer = Buffer.alloc(0);
  for (const scale of [1, 0.92, 0.84, 0.76, 0.68]) {
    pdf = await page.pdf({ format: 'A4', printBackground: true, preferCSSPageSize: true, scale });
    if (pagesIn(pdf) === 1) break;
  }
  return pdf;
}
