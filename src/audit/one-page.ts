/** The audit on one sheet of paper, for somebody who decides and does not repair. */
import type { Page } from 'playwright';
import { AREAS, type AuditReport } from './types.js';
import { comparedLine, esc, hostOf, list, STATUS, verdict, type Branding } from './report.js';

const SHOWN = 5;
const cut = (s: string, n: number) => (s.length <= n ? s : `${s.slice(0, n).replace(/\s+\S*$/, '')} …`);

export function renderOnePage(r: AuditReport, b: Branding = {}): string {
  const v = verdict(r);
  const proven = r.findings.filter((f) => f.certainty === 'confirmed'), top = (proven.length ? proven : r.findings).slice(0, SHOWN), more = r.findings.length - top.length;
  const date = new Date(r.startedAt).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' });
  const word = (f: (typeof top)[number]) => (f.severity === 'error' ? ['Fix', 'bad'] : f.certainty === 'check' ? ['Check', 'none'] : ['Improve', 'warn']);
  return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Tracking audit of ${esc(hostOf(r))}, on one page</title><style>
  @page { size:A4; margin:14mm; } * { box-sizing:border-box; } body,h1,h2,p,ol,ul { margin:0; padding:0; }
  body { color:#0c0c0d; font:12.5px/1.5 Inter,system-ui,"Segoe UI",Roboto,Arial,sans-serif; overflow-wrap:anywhere; -webkit-print-color-adjust:exact; print-color-adjust:exact; }
  .brand { display:flex; align-items:center; gap:8px; font-weight:600; } .brand img { max-height:28px; max-width:160px; } .muted { color:#5d5d63; }
  h1 { font-size:24px; line-height:1.2; letter-spacing:-.02em; margin:14px 0 2px; } h2 { font-size:14px; margin:18px 0 6px; }
  .verdict { margin-top:14px; padding:12px 16px; border:1px solid #0c0c0d; border-left-width:7px; } .verdict strong { display:block; font-size:18px; }
  .bad { --c:#c92f16; } .warn { --c:#8f5600; } .good { --c:#0f7441; } .none { --c:#5d5d63; } .verdict { border-left-color:var(--c); }
  .tag { color:var(--c); font-weight:700; } ol { list-style:none; } ol li { display:grid; grid-template-columns:62px minmax(0,1fr); gap:0 10px; padding:7px 0; border-top:1px solid #d9d6cc; break-inside:avoid; }
  .areas { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); border-top:1px solid #d9d6cc; } .areas div { padding:6px 10px 6px 0; border-bottom:1px solid #d9d6cc; } .areas b { display:block; }
  footer { margin-top:16px; padding-top:8px; border-top:1px solid #d9d6cc; font-size:11px; color:#5d5d63; } a { color:inherit; }
</style></head><body>
<div class="brand">${b.logo ? `<img src="${esc(b.logo)}" alt="${esc(b.name ?? '')}">` : ''}${!b.logo || b.name ? `<span>${esc(b.name ?? 'TagProof')}</span>` : ''}</div>
<h1>Tracking audit of ${esc(hostOf(r))}</h1>
<p class="muted">${esc(date)} · <a href="${esc(r.origin)}">${esc(r.origin)}</a> · ${r.pages.visited} page${r.pages.visited === 1 ? '' : 's'} checked · seen on a ${r.devices.map(esc).join(' and a ')}</p>
<div class="verdict ${v.tone}"><strong>${esc(v.title)}</strong>${r.compared ? `${esc(comparedLine(r.compared))}<br>` : ''}${r.summary.next ? `Do next: ${esc(cut(r.summary.next, 260))}` : ''}</div>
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
