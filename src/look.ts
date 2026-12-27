/** What every report has in common with the service: the sign at the top, rules instead of boxes, and the line diagram. */

const LIGHT = { bg: '#fff', soft: '#f1f3f6', ink: '#14181f', muted: '#4a5260', line: '#d5dae1', edge: '#7c8695', bad: '#c4260f', 'bad-bg': '#fcebe7', warn: '#8a5200', 'warn-bg': '#fbf1dd', good: '#0b6b3a', 'good-bg': '#e4f3ea', route: '#0b3a82', sign: '#0b3a82' };
const DARK: typeof LIGHT = { bg: '#11151b', soft: '#191f28', ink: '#eef1f5', muted: '#b4bcc8', line: '#2b333f', edge: '#66717f', bad: '#ff8069', 'bad-bg': '#33180f', warn: '#f0b34a', 'warn-bg': '#2c210c', good: '#6ccb91', 'good-bg': '#12291c', route: '#9dbdff', sign: '#0d3578' };
const vars = (value: (k: keyof typeof LIGHT) => string) => (Object.keys(LIGHT) as (keyof typeof LIGHT)[]).map((k) => `--${k}:${value(k)}`).join(';');

export const SANS = 'Overpass,"Segoe UI",system-ui,-apple-system,Roboto,Arial,sans-serif';
export const MONO = '"Overpass Mono",ui-monospace,"Cascadia Mono",Consolas,monospace';

/** Colours for paper only: always light. */
export const PAPER = `:root{${vars((k) => LIGHT[k])}}`;
/** Light on paper; on a screen the reader's choice, else the system's. */
export const TOKENS = `${PAPER}
  @media screen{:root{color-scheme:light dark}:root[data-theme="light"]{color-scheme:light}:root[data-theme="dark"]{color-scheme:dark}
  @supports (color:light-dark(black,white)){:root{${vars((k) => (LIGHT[k] === DARK[k] ? LIGHT[k] : `light-dark(${LIGHT[k]},${DARK[k]})`))}}}}`;

/** The sign. A client's logo can have any colour, so it gets a white plate. */
export const SIGN = `body>header{background:var(--sign);color:#fff;-webkit-print-color-adjust:exact;print-color-adjust:exact}body>header a{color:inherit}body>header .muted{color:#c9d8f2}
  .brand{display:flex;align-items:center;gap:9px;font-weight:700;font-size:18px}.brand img{max-height:44px;max-width:220px;background:#fff;padding:5px 8px;border-radius:3px}.brand svg{width:28px;height:28px;flex:none}`;
export const LOGO = '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M0 12h24" stroke="#fff" stroke-width="4"/><circle cx="12" cy="12" r="6" fill="#0b3a82" stroke="#fff" stroke-width="3.5"/></svg>';

export type Mark = 'sent' | 'gap' | 'off';
export const MARK: Record<Mark, string> = { sent: 'sent', gap: 'not sent', off: 'not checked' };
export interface Line { name: string; sub: string; marks: Mark[] }

const LINE_DOWN = `.lines{grid-template-columns:minmax(84px,1fr) repeat(var(--m),minmax(0,84px))}.lines [role=row]>*{grid-row:var(--s);grid-column:var(--l)}
  .ln-s{text-align:left;align-self:stretch;padding:11px 8px 11px 0;border-top:1px solid var(--line)}.ln-t{text-align:center;padding:0 3px 10px;align-self:end}.ln-t b{font-size:14px}.ln-t small{font-size:12px}
  .mk{min-height:46px;padding:0;border-top:1px solid var(--line)}.mk em{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
  .mk::before{top:auto;bottom:50%;right:auto;left:50%;margin-left:-4px;width:8px;height:calc(100% + 1px)}.mk i{top:50%;margin-top:-11px}.mk.gap i{margin-top:-15px;top:50%}.mk.off i{margin-top:-9px;top:50%}
  .mk.off::before{top:auto;width:0;height:calc(100% + 1px);margin-left:-1.5px;border-top:0;border-left:3px dotted var(--edge)}`;
export const LINES = `.lines{display:grid;grid-template-columns:minmax(120px,180px) repeat(var(--n),minmax(0,1fr));margin:10px 0 4px;-webkit-print-color-adjust:exact;print-color-adjust:exact}
  .lines>[role=row]{display:contents}.lines [role=row]>*{grid-row:var(--l);grid-column:var(--s)}
  .ln-s{text-align:center;font-weight:700;line-height:20px;padding:0 6px 12px;align-self:end;overflow-wrap:anywhere}.ln-t{padding:13px 12px 0 0;line-height:20px}.ln-t small{display:block;font-size:13px;line-height:17px;color:var(--muted)}
  .mk{position:relative;min-height:66px;padding-top:40px;text-align:center}.mk::before{content:"";position:absolute;top:19px;right:50%;width:100%;height:8px;background:var(--route)}.mk[style*="--s:2;"]::before{content:none}
  .mk i{position:absolute;top:12px;left:50%;margin-left:-11px;width:22px;height:22px;border-radius:50%;background:var(--bg);border:5px solid var(--route);z-index:1}
  .mk em{font:600 13px/18px ${SANS}}.mk.sent em{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}.mk.gap em{color:var(--bad)}.mk.off em{color:var(--muted);font-weight:400}
  .mk.gap i{width:30px;height:30px;margin-left:-15px;top:8px;border:0;border-radius:0}.mk.off i{width:18px;height:18px;margin-left:-9px;top:14px;border:2.5px solid var(--edge)}.mk.off::before{height:0;top:21.5px;background:none;border-top:3px dotted var(--edge)}
  .ln-key{display:flex;flex-wrap:wrap;gap:4px 20px;color:var(--muted);font-size:13px}.ln-key span{display:inline-flex;align-items:center;gap:7px}.ln-key span::before{content:"";box-sizing:border-box;width:13px;height:13px;border-radius:50%;border:3.5px solid var(--route)}.ln-key .off::before{border:2px solid var(--edge)}
  .mk.gap i::before,.ln-key .gap::before{content:"";background:var(--bad);border:0;border-radius:0;clip-path:polygon(18% 0,50% 32%,82% 0,100% 18%,68% 50%,100% 82%,82% 100%,50% 68%,18% 100%,0 82%,32% 50%,0 18%)}.mk.gap i::before{position:absolute;inset:3px}
  .sr{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
  @media (max-width:640px){${LINE_DOWN}}`;

/** Tools as lines and the steps of a visit as stops. Two devices with the same result share a line. */
export function linesHtml(stops: string[], rows: { name: string; device: string; marks: Mark[] }[], esc: (v: unknown) => string): string {
  const lines: (Line & { devices: string[] })[] = [];
  for (const r of rows) {
    const same = lines.find((l) => l.name === r.name && l.marks.join() === r.marks.join());
    if (same) same.devices.push(r.device);
    else lines.push({ name: r.name, sub: '', marks: r.marks, devices: [r.device] });
  }
  for (const l of lines) l.sub = l.devices.length < 2 ? l.devices.join('') : `${l.devices.slice(0, -1).join(', ')} and ${l.devices.at(-1)}`;
  const used = (Object.keys(MARK) as Mark[]).filter((k) => lines.some((l) => l.marks.includes(k)));
  return `<div class="lines" role="table" aria-label="What each tool was sent at each step" style="--n:${stops.length};--m:${lines.length}">
    <div role="row"><span role="columnheader" style="--l:1;--s:1"><span class="sr">Tool</span></span>${stops.map((s, i) => `<span role="columnheader" class="ln-s" style="--l:1;--s:${i + 2}">${esc(s)}</span>`).join('')}</div>
    ${lines.map((l, i) => `<div role="row"><span role="rowheader" class="ln-t" style="--l:${i + 2};--s:1"><b>${esc(l.name)}</b> <small>${esc(l.sub)}</small></span>${l.marks.map((m, j) => `<span role="cell" class="mk ${m}" style="--l:${i + 2};--s:${j + 2};"><i aria-hidden="true"></i><em>${MARK[m]}</em></span>`).join('')}</div>`).join('')}
  </div><p class="ln-key">${used.map((k) => `<span class="${k}">${MARK[k]}</span>`).join('')}</p>`;
}

/** The reports of a scan, a crawl and a container: for the person who repairs. */
export const REPORT_CSS = `${TOKENS}
  *{box-sizing:border-box}body{margin:0;font:15px/1.5 ${SANS};background:var(--bg);color:var(--ink)}
  ${SIGN}
  main,header .in{max-width:1200px;margin:0 auto;padding:0 24px}main{padding-bottom:56px}header .in{padding-block:22px 28px}
  h1{font-size:19px;line-height:26px;font-weight:600;margin:0}h2{font-size:20px;line-height:27px;margin:44px 0 0;padding:12px 0 8px;border-top:2px solid var(--ink)}
  .verdict{font-size:30px;line-height:38px;font-weight:700;margin:2px 0 8px;max-width:28em;text-wrap:balance}
  .muted{color:var(--muted)}.small{font-size:14px}.mono{font-family:${MONO};font-size:13px;overflow-wrap:anywhere}a{color:var(--route)}
  .cards{display:flex;flex-wrap:wrap;gap:4px 32px;margin-top:28px}h2+.cards{margin-top:0;display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:0 32px}h2+.cards .card{border-top:1px solid var(--line);padding:8px 0}
  .card{display:flex;align-items:baseline;gap:7px}.card .n{font-size:20px;font-weight:700}.card.err .n{color:var(--bad)}.card.warn .n{color:var(--warn)}
  table{width:100%;border-collapse:collapse}th,td{text-align:left;padding:11px 18px 11px 0;border-bottom:1px solid var(--line);vertical-align:top}th{font-size:14px;color:var(--muted);font-weight:600}
  tr.paused td{color:var(--muted)}td.fix{width:28%}
  .pill{font-size:14px;font-weight:700;white-space:nowrap}.pill.error{color:var(--bad)}.pill.warning{color:var(--warn)}.pill.info{color:var(--muted)}
  .refs{margin-top:6px}.ref{font-size:14px;color:var(--muted);margin-right:14px}.ref.tag::before{content:'tag: '}.ref.trigger::before{content:'trigger: '}.ref.variable::before{content:'variable: '}
  .dot{display:inline-block;width:10px;height:10px;border-radius:50%;margin-right:8px}.dot.error{background:var(--bad)}.dot.warning{background:var(--warn)}.dot.info{background:var(--muted)}
  .dest{display:inline-block;min-width:78px;font-size:14px;font-weight:700}
  @media (max-width:720px){main,header .in{padding-inline:18px;overflow-wrap:anywhere}.verdict{font-size:25px;line-height:32px}}
  footer{margin-top:44px;padding-top:14px;border-top:1px solid var(--line);font-size:14px;color:var(--muted)}
`;
