/** What every report has in common with the service: ink on paper, rules instead of boxes, and its font. */
import { FONT } from './font.js';

const LIGHT = { bg: '#fff', soft: '#EDEDED', ink: '#000', muted: '#4A4A4A', line: '#CFCFCF', bad: '#D3200B', table: '#FFD400', t3: '#666', blend: 'multiply' };
const DARK: typeof LIGHT = { bg: '#171717', soft: '#262626', ink: '#fff', muted: '#C9C9C9', line: '#414141', bad: '#FF7561', table: '#262626', t3: '#A8A8A8', blend: 'screen' };
const vars = (from: typeof LIGHT) => (Object.keys(from) as (keyof typeof LIGHT)[]).map((k) => `--${k}:${from[k]}`).join(';');
/** The inks, for nothing else than their tool; and the names the sheet uses for the colours above. */
const INKS = '--y:#FFD400;--c:#00AEEF;--m:#EC1380;--x:#8E8E8E;--z:#BDBDBD;--paper:var(--bg);--t2:var(--muted);--hair:var(--line);--tint:var(--soft);--pen:var(--bad);--warn:var(--ink);--good:var(--ink);--route:var(--ink)';

export const SANS = '"Libre Franklin","Franklin Gothic Medium",Arial,sans-serif';
export const MONO = 'ui-monospace,"Cascadia Mono",Consolas,monospace';

/** Colours for paper only: always light. */
export const PAPER = `${FONT}:root{color-scheme:light;${vars(LIGHT)};${INKS}}`;
/** Light on paper; on a screen the reader's choice, else the system's. */
export const TOKENS = `${PAPER}
  @media screen and (prefers-color-scheme:dark){:root:not([data-theme="light"]){color-scheme:dark;${vars(DARK)}}}
  @media screen{:root[data-theme="dark"]{color-scheme:dark;${vars(DARK)}}}`;

/** The bar with the name. A client's logo can have any colour, so it gets a white plate. */
export const SIGN = `.bar{border-bottom:2px solid var(--ink)}.brand{display:flex;align-items:center;gap:11px;min-height:64px;font-weight:900;font-size:21px;letter-spacing:-.02em}.brand img{max-height:44px;max-width:220px;background:#fff;padding:5px 8px 5px 0}.brand svg{width:30px;height:30px;flex:none;isolation:isolate}.brand rect{mix-blend-mode:var(--blend)}.bar,.brand{-webkit-print-color-adjust:exact;print-color-adjust:exact}`;
export const LOGO = '<svg viewBox="0 0 30 30" aria-hidden="true"><rect x="1" y="1" width="19" height="19" fill="#FFD400"/><rect x="10" y="5" width="19" height="19" fill="#00AEEF"/><rect x="5" y="10" width="19" height="19" fill="#EC1380"/></svg>';

/** The reports of a scan, a crawl and a container: for the person who repairs. */
export const REPORT_CSS = `${TOKENS}
  *{box-sizing:border-box}body{margin:0;font:16px/1.5 ${SANS};background:var(--bg);color:var(--ink)}
  ${SIGN}
  main,header .in{max-width:1200px;margin:0 auto;padding:0 24px}main{padding-bottom:56px}header .in{padding-block:40px 32px}
  h1{font-size:19px;line-height:26px;font-weight:600;margin:0}h2{font-size:25px;line-height:1.1;font-weight:800;letter-spacing:-.017em;margin:52px 0 0;padding:16px 0 10px;border-top:2px solid var(--ink)}
  .verdict{font-size:clamp(34px,4.4vw,60px);line-height:1;font-weight:900;letter-spacing:-.028em;margin:12px 0 18px;max-width:19em;text-wrap:balance}
  .muted{color:var(--muted)}.small{font-size:15px}.mono{font-family:${MONO};font-size:15px;overflow-wrap:anywhere}a{color:var(--route)}
  .cards{display:flex;flex-wrap:wrap;gap:4px 32px;margin-top:28px}h2+.cards{margin-top:0;display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:0 32px}h2+.cards .card{border-top:1px solid var(--line);padding:8px 0}
  .card{display:flex;align-items:baseline;gap:7px}.card .n{font-size:20px;font-weight:700}.card.err .n{color:var(--bad)}.card.warn .n{color:var(--warn)}
  table{width:100%;border-collapse:collapse}th,td{text-align:left;padding:11px 18px 11px 0;border-bottom:1px solid var(--line);vertical-align:top}th{font-size:15px;color:var(--muted);font-weight:600}
  tr.paused td{color:var(--muted)}td.fix{width:28%}
  .pill{font-size:15px;font-weight:700;white-space:nowrap}.pill.error{color:var(--bad)}.pill.warning{color:var(--warn)}.pill.info{color:var(--muted)}
  .refs{margin-top:6px}.ref{font-size:15px;color:var(--muted);margin-right:14px}.ref.tag::before{content:'tag: '}.ref.trigger::before{content:'trigger: '}.ref.variable::before{content:'variable: '}
  .dot{display:inline-block;width:12px;height:12px;margin-right:9px;background:var(--ink)}.dot.error{background:none;border:3px solid var(--bad)}.dot.warning,.dot.info{background:none;border:2px solid var(--ink)}
  .dest{display:inline-block;min-width:78px;font-size:15px;font-weight:700}
  @media (max-width:720px){main,header .in{padding-inline:18px;overflow-wrap:anywhere}}
  footer{margin-top:44px;padding-top:14px;border-top:1px solid var(--line);font-size:15px;color:var(--muted)}
`;
