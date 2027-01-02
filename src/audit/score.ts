/** The result at a glance: one number, drawn as a hundred dots, and a mark for each part of the check. */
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

/** One dot for each point: in one long row, and in four rows for a phone. Also in server/internal/api/insights.go. */
export function dots(points: number): string {
  const rows = [0, 1, 2, 3], line = (y: number, n: number) => (n > 0 ? `M5 ${y * 10 + 5}H${n * 10 - 4}` : '');
  return `<svg class="dots long" viewBox="0 0 1000 12" aria-hidden="true"><path class="rest" d="M5 6H996"/><path class="got" d="${points > 0 ? `M5 6H${points * 10 - 4}` : ''}"/></svg>`
    + `<svg class="dots block" viewBox="0 0 250 40" aria-hidden="true"><path class="rest" d="${rows.map((y) => line(y, 25)).join('')}"/><path class="got" d="${rows.map((y) => line(y, Math.min(25, points - y * 25))).join('')}"/></svg>`;
}

/** Filled: right. A frame that is not closed: could be better. A red frame: wrong. Dashes: not looked at. */
export function mark(status: AreaResult['status']): string {
  const [cls, d] = {
    pass: ['ok', '<rect x="1" y="1" width="26" height="26"/><path class="in-mk" d="m8 14.5 4.2 4.2L20.5 10"/>'],
    warning: ['improve', '<path d="M2 9V2h7M19 2h7v7M26 19v7h-7M9 26H2v-7"/><path d="M14 8v8M14 19.5v.5"/>'],
    fail: ['fix', '<path d="M2 2h24v24H2zM9.5 9.5l9 9M18.5 9.5l-9 9"/>'],
    skipped: ['not', '<path stroke-width="1.5" stroke-dasharray="4 3.3" d="M2 2h24v24H2z"/><path d="M10 14h8"/>'],
  }[status === 'partial' ? 'skipped' : status]!;
  return `<svg class="mk ${cls}" viewBox="0 0 28 28" aria-hidden="true">${d}</svg>`;
}

/** What follows a comma starts small; a name such as GA4 stays as it is. */
export const uncapital = (s: string) => s.replace(/^[A-Z](?=[a-z ])/, (c) => c.toLowerCase());

/** `link`: where the first finding of a part is. `note` shortens what is said about a part, for a sheet of paper. */
export function scoreboard(r: AuditReport, o: { link?: (area: string) => string | undefined; note?: (s: string) => string } = {}): string {
  const h = health(r), { link = () => undefined, note = (s: string) => s } = o;
  const part = (a: AreaResult) => {
    const word = STATUS[a.status][0], cls = a.status === 'fail' ? 'fix-w' : a.status === 'skipped' || a.status === 'partial' ? '' : 'word', to = link(a.area);
    // "Improve, 5 things to improve" says it twice.
    const said = note(uncapital(a.note.replace(/^(\d+ things?) to improve$/, '$1')));
    const body = `<b>${esc(AREAS[a.area].name)}</b> <span${cls ? ` class="${cls}"` : ''}>${word}</span>${said ? `, ${esc(said)}` : ''}`;
    return `<li>${mark(a.status)}<div>${to ? `<a href="${esc(to)}">${body}</a>` : body}</div></li>`;
  };
  return `<div class="health"${h.points ? ` style="--p:${h.points}"` : ''}><div class="health-n">${h.points === null ? '<strong class="blank">No score</strong><div></div>' : `<strong>${h.points}<small> / 100</small></strong><div>${dots(h.points)}</div>`}
    <p><b>Tracking health</b></p><p class="quiet">${h.points !== null ? `${h.checked} of ${h.total} parts were checked. Every dot is one point.` : untracked(r) ? 'There is no tool to check yet.' : 'Too little could be checked.'}</p></div>
  <ul class="parts">${r.areas.map(part).join('')}</ul></div>`;
}
