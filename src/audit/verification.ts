import { LOGO, SANS, TOKENS } from '../look.js';
import { COMPARED, esc, evidence, hostOf } from './report.js';
import type { AuditReport } from './types.js';

/** Offline worksheet. A human decision is separate from the scanner verdict. */
export function renderVerification(r: AuditReport): string {
  const c = r.compared;
  if (!c) throw new Error('A retest needs a previous audit.');
  const tickets = COMPARED.flatMap(g => c[g.key].map(f => ({ g, f })));
  const sheets = tickets.map(({g, f}, index) => {
    const canAccept = g.key === 'fixed' && f.verification?.observations.length;
    return `<article id="ticket-${index+1}">
      <div class="state"><b>${esc(g.label)}</b> · ${canAccept ? 'Review this fix' : 'Keep this ticket open'}</div>
      <h2>${esc(f.title)}</h2>
      <p class="note">Ticket ${index+1} of ${tickets.length}</p>
      <div class="runs">
        <div>Original audit<strong>${esc(c.at)}</strong>TagProof ${esc(f.verification?.previousVersion ?? 'version unknown')}</div>
        <div>Retest<strong>${esc(r.startedAt)}</strong>TagProof ${esc(r.tool.version)}</div>
      </div>
      ${f.why ? `<p class="reason">${esc(f.why)}</p>` : ''}
      ${f.verification ? evidence(f) : `<p>Rule · ${esc(f.id)}</p><p>No earlier ticket evidence is available for this finding.</p>`}
      <div class="fields">
        <label>Change reference<input maxlength="60" placeholder="Release or commit" autocomplete="off"></label>
        <label>Reviewer<input maxlength="48" placeholder="Initials or team" autocomplete="off"></label>
        <label>Review decision<select><option>Awaiting review</option><option>Keep open</option>${canAccept ? '<option>Accept this fix</option>' : ''}</select></label>
      </div>
      <p class="note">This decision covers this ticket only. Browser observations do not verify receipt in analytics.</p>
    </article>`;
  }).join('');
  return `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Fix verification · ${esc(hostOf(r))}</title>
<style>
${TOKENS}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:16px/1.5 ${SANS};overflow-wrap:anywhere}
main{max-width:1040px;margin:auto;padding:32px 5%}header,.bar{display:flex;flex-wrap:wrap;align-items:center;gap:14px}
header{border-bottom:2px solid;padding-bottom:18px;font-weight:800}header svg{width:32px;height:32px}header span{margin-left:auto}
h1{font-weight:900;font-size:clamp(36px,6vw,66px);line-height:1;letter-spacing:-.04em;margin:36px 0 24px}h2{font-size:clamp(24px,4vw,36px);line-height:1.15;margin:18px 0}
input,button,select{border:1px solid var(--ink);background:var(--bg);color:var(--ink);padding:12px;font:inherit;width:100%;min-width:0}
button{background:var(--ink);color:var(--bg);font-weight:700;cursor:pointer;width:auto}
.bar label{flex:1;min-width:200px}label{font-weight:700;display:grid;gap:6px}input,select{font-weight:500}
article{border-top:3px solid;margin-top:24px;padding-top:18px}.state{font-size:18px}.state b{background:#ffd400;color:#101113;padding:4px 8px}
.runs,.fields{display:grid;gap:18px;margin:20px 0;grid-template-columns:repeat(2,minmax(0,1fr))}
.runs div{border-top:5px solid #ec1380;padding-top:10px}.runs div+div{border-color:#00aeef}.runs strong{display:block}
.fields{grid-template-columns:repeat(3,minmax(0,1fr));border-top:1px solid var(--line);padding-top:16px}
.reason{border-left:5px solid var(--bad);padding-left:12px}.note,aside{color:var(--muted);font-size:14px}aside{margin-top:12px}
@media screen and (max-width:660px){.runs,.fields{grid-template-columns:1fr}.bar label{flex-basis:100%}}
@page{size:A4;margin:15mm}
@media print{.bar,aside{display:none}main{padding:0}body{font-size:11pt}h1{font-size:26pt}h2{font-size:17pt}.fields{display:block}.fields label{display:block;margin:8px 0}
.fields input,.fields select{display:none}.fields .printed{display:block;font-weight:500}article{break-inside:avoid}.state b{print-color-adjust:exact}}
@media screen{.printed{display:none}}
</style></head><body><main>
<header>${LOGO} TagProof <span>${esc(hostOf(r))}</span></header><h1>Fix verification</h1>
${tickets.length ? `<div class="bar"><label>Ticket<select id="choose">${tickets.map(({g,f},i)=>`<option value="${i}">${i+1}. ${esc(g.label)} · ${esc(f.title)}</option>`).join('')}</select></label>
<button type="button" id="print">Print / Save PDF</button></div>
<aside>Entries stay in this tab. Save a PDF before closing. Use non-sensitive references.</aside>` : '<p>No findings in either audit.</p>'}
${c.notes.map(note=>`<p class="note">${esc(note)}</p>`).join('')}${sheets}</main>
<script>
const choose=document.querySelector('#choose');
if(choose){
  const sheets=[...document.querySelectorAll('article')];
  function show(){sheets.forEach((sheet,i)=>{sheet.hidden=i!==choose.selectedIndex})}
  choose.addEventListener('change',show);show();
  for(const field of document.querySelectorAll('.fields input,.fields select')){
    const output=document.createElement('span');output.className='printed';
    field.after(output);
    const update=()=>{output.textContent=field.value.trim()||'—'};
    field.addEventListener('input',()=>{field.setCustomValidity('');update()});window.addEventListener('beforeprint',update);update();
  }
  document.querySelector('#print').onclick=()=>{
    const current=sheets[choose.selectedIndex];
    if(current.querySelector('.fields select').selectedIndex===2){
      for(const input of current.querySelectorAll('input')){
        input.setCustomValidity(input.value.trim()?'':'Enter this field to document acceptance.');
        if(!input.reportValidity())return;
      }
    }
    window.print();
  };
}
</script></body></html>`;
}