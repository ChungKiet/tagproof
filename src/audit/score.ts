/** The result at a glance: one number, drawn as a halftone of a hundred dots, and a mark for each part of the check. */
import { AREAS, type AreaResult, type AuditReport } from './types.js';
import { esc, STATUS } from './report.js';

/** The site has no tool that could be told right or wrong. Then there is nothing to score, and no part may be called good because of it. */
export const untracked = (r: AuditReport) => r.findings.find((f) => f.id === 'no-tracking');

const WORTH: Partial<Record<AreaResult['status'], number>> = { pass: 100, warning: 50, fail: 0 };

/** The same sum as on the audit page (server/internal/api/insights.go): every part that was checked counts the same. */
export function health(r: AuditReport): { points: number | null; checked: number; total: number } {
  const scored = r.areas.map((a) => WORTH[a.status]).filter((n) => n !== undefined);
  const points = untracked(r) || !scored.length ? null : Math.floor((scored.reduce((a, b) => a + b, 0) + scored.length / 2) / scored.length);
  return { points, checked: scored.length, total: r.areas.length };
}

/** One dot for each point, from the bottom up. A dot is a line without length and with a round end. */
export function halftone(points: number): string {
  const row = (n: number, y: number) => Array.from({ length: n }, (_, x) => `M${x * 10 + 5} ${95 - y * 10}h0`).join('');
  const rows = Array.from({ length: 10 }, (_, y) => Math.max(0, Math.min(10, points - y * 10)));
  return `<svg class="ht" viewBox="0 0 100 100" aria-hidden="true"><path class="off" d="${rows.map((_, y) => row(10, y)).join('')}"/>${rows.map((n, y) => (n ? `<path class="on" style="--i:${y}" d="${row(n, y)}"/>` : '')).join('')}</svg>`;
}

/** Filled: right. A frame that is not closed: could be better. A red frame: wrong. Dashes: not looked at. */
export function mark(status: AreaResult['status']): string {
  const at = status === 'partial' ? 'skipped' : status;
  return `<svg class="mk mk-${at}" viewBox="0 0 28 28" aria-hidden="true">${{
    pass: '<rect x="1" y="1" width="26" height="26" fill="currentColor"/><path class="in" d="m8 14.5 4.2 4.2L20.5 10"/>',
    warning: '<path d="M2 9V2h7M19 2h7v7M26 19v7h-7M9 26H2v-7"/><path d="M14 8v8M14 19.5v.5"/>',
    fail: '<path d="M2 2h24v24H2zM9.5 9.5l9 9M18.5 9.5l-9 9"/>',
    skipped: '<path stroke-width="1.5" stroke-dasharray="4 3.3" d="M2 2h24v24H2z"/><path d="M10 14h8"/>',
  }[at]}</svg>`;
}

/** `note` shortens what is said about a part, for a page that has to stay one page. */
export function scoreboard(r: AuditReport, note: (s: string) => string = (s) => s): string {
  const h = health(r);
  return `<div class="score">
    <div class="sc-n">${h.points === null ? '' : halftone(h.points)}<div><b>Tracking health</b>${h.points === null ? '<strong class="no">No score</strong>' : `<strong>${h.points}<small> / 100</small></strong>`}
      <span>${h.points !== null ? `${h.checked} of ${h.total} parts scored` : untracked(r) ? 'There is no tool to check yet' : 'Too little could be checked'}</span></div></div>
    <ul class="sc-a">${r.areas.map((a, i) => `<li class="${STATUS[a.status][1]}" style="--i:${i}">${mark(a.status)}<div><b>${esc(AREAS[a.area].name)}</b> <span class="tag ${STATUS[a.status][1]}">${STATUS[a.status][0]}</span><small>${esc(note(a.note))}</small></div></li>`).join('')}</ul>
  </div>`;
}

export const SCORE_CSS = `
  .score { display:grid; grid-template-columns:minmax(0,300px) minmax(0,1fr); gap:24px 48px; align-items:center; break-inside:avoid; }
  .sc-n { display:flex; gap:20px; align-items:center; } .sc-n b, .sc-n span { display:block; } .sc-n span { color:var(--muted); font-size:15px; }
  .sc-n strong { display:block; font-size:54px; line-height:1; font-weight:900; letter-spacing:-.04em; margin:4px 0 6px; } .sc-n strong.no { font-size:32px; letter-spacing:-.02em; } .sc-n small { font-size:18px; font-weight:600; letter-spacing:0; color:var(--muted); }
  .ht { width:112px; height:112px; flex:none; } .ht path { fill:none; stroke:currentColor; stroke-linecap:round; } .ht .on { stroke-width:8.6; } .ht .off { stroke-width:2.2; opacity:.45; }
  .mk { width:28px; height:28px; flex:none; fill:none; stroke:currentColor; stroke-width:3; } .mk rect { stroke:none; } .mk .in { stroke:var(--bg); } .mk-fail { color:var(--bad); } .mk-skipped { color:var(--muted); }
  .sc-a { list-style:none; margin:0; padding:0; display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:0 24px; } .sc-a li { display:flex; gap:12px; padding:12px 0; border-top:1px solid var(--line); } .sc-a li > div { min-width:0; display:flex; flex-wrap:wrap; column-gap:7px; align-content:start; } .sc-a small { flex-basis:100%; font-size:15px; line-height:1.4; color:var(--muted); } .sc-a .tag { white-space:nowrap; }
  @media screen and (max-width:900px) { .score { grid-template-columns:minmax(0,1fr); } .sc-a { grid-template-columns:repeat(auto-fit,minmax(min(230px,100%),1fr)); } }
  /* On a phone the parts are a small table, so that the picture below is not a long way down. The notes are still read aloud. */
  @media screen and (max-width:640px) { .score { gap:14px; } .sc-a { grid-template-columns:repeat(2,minmax(0,1fr)); gap:0 16px; } .sc-a li { gap:10px; padding:10px 0; } .sc-a li b, .sc-a li strong { flex-basis:100%; } .sc-a small { position:absolute; width:1px; height:1px; overflow:hidden; clip-path:inset(50%); } }`;

/** What moves, moves once: the dots are printed from the bottom up, the marks are stamped. Never on paper, never for who asked for less. */
export const MOTION_CSS = `
  @media screen and (prefers-reduced-motion:no-preference) {
    .ht .on { animation:dot .55s calc(var(--i)*70ms + .15s) cubic-bezier(.2,.9,.2,1) backwards; } .sc-a .mk { animation:stamp .4s calc(var(--i)*80ms + .35s) cubic-bezier(.2,.9,.2,1) backwards; }
    @keyframes dot { from { stroke-width:0; } } @keyframes stamp { from { opacity:0; transform:scale(1.7); } }
    details::details-content { height:0; overflow:clip; transition:height .2s ease-out, content-visibility .2s allow-discrete; } details[open]::details-content { height:auto; } :root { interpolate-size:allow-keywords; }
  }`;
