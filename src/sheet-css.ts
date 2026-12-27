/** The same text as server/internal/api/web/static/sheet.css, which a test compares. */
export const SHEET_CSS = `/* One square for one step on one device, one ink for each tool. src/sheet-css.ts is a copy for the reports that are files;
   a test compares them. */
.pt.pt { position: relative; display: block; flex: none; margin: 0; padding: 0; width: var(--s, 84px); height: var(--s, 84px); isolation: isolate; }
.pt i { position: absolute; inset: 0; mix-blend-mode: var(--blend); background: var(--k); clip-path: inset(0); transition: transform .55s cubic-bezier(.2,.9,.2,1), opacity .3s, clip-path .45s cubic-bezier(.5,0,.1,1); }
.y { --k: var(--y); } .c { --k: var(--c); } .m { --k: var(--m); } .x { --k: var(--x); } .z { --k: var(--z); }
.pt::before, .pt::after { content: ""; position: absolute; inset: 0; opacity: 0; transition: opacity .3s; }
.pt::before { background: var(--ink); } .pt:is(.ok, .twice)::before { opacity: 1; }
.pt:is(.none, .some)::after { opacity: 1; box-shadow: inset 0 0 0 var(--l, 3px) var(--ink); }
.pt:is(.off, .part)::after { opacity: 1; border: max(1.5px, calc(var(--l, 3px) * .7)) dashed var(--t3); }
.pt.na::after { opacity: 1; inset: calc(50% - 1px) 40%; background: var(--t3); }
.pt:is(.clear, .early)::after { opacity: 1; --g1: linear-gradient(var(--ink) 0 0); --tk: var(--l, 3px); --tl: 26%; background: var(--g1) 0 0/var(--tl) var(--tk), var(--g1) 0 0/var(--tk) var(--tl), var(--g1) 100% 0/var(--tl) var(--tk), var(--g1) 100% 0/var(--tk) var(--tl), var(--g1) 0 100%/var(--tl) var(--tk), var(--g1) 0 100%/var(--tk) var(--tl), var(--g1) 100% 100%/var(--tl) var(--tk), var(--g1) 100% 100%/var(--tk) var(--tl); background-repeat: no-repeat; }
.pt i.miss { opacity: 0; }
.pt.ok .y { transform: translate(-3.5%,-3.5%); } .pt.ok .c { transform: translate(3.5%,3.5%); } .pt.ok :is(.x, .z) { transform: translate(-3.5%,3.5%); }
.pt.ok:hover .y { transform: translate(-13%,-13%); } .pt.ok:hover .c { transform: translate(13%,13%); } .pt.ok:hover .m { transform: translate(-8%,13%); }
.pt.early .y { transform: translate(-14%,-14%) scale(.56); } .pt.early .c { transform: translate(14%,14%) scale(.56); } .pt.early .m { transform: translate(16%,-16%) scale(.44); } .pt.early :is(.x, .z) { transform: translate(-16%,16%) scale(.44); }
.pt i.dbl { transform: translate(17%,17%); }
.ptw { position: relative; display: block; width: max-content; }
.ring { position: absolute; left: -23%; top: -23%; width: 146%; height: 146%; overflow: visible; pointer-events: none; fill: none; stroke: var(--pen); stroke-width: 4.4; stroke-linecap: round; stroke-dasharray: 1.02; transform: rotate(calc(var(--i, 0) * 53deg)); }
.wd { display: block; font-style: normal; font-weight: 700; font-size: 15px; line-height: 1.25; color: var(--pen); overflow-wrap: anywhere; } .wd.q { font-weight: 500; color: var(--t3); }

/* one by one: every ink shrinks to a lane of its own */
[data-apart=yes] .pt i { --h: calc((100% - (var(--of) - 1) * 10%) / var(--of)); --top: calc(var(--at) * (var(--h) + 10%)); transform: none; clip-path: inset(var(--top) 0 calc(100% - var(--top) - var(--h)) 0); }
[data-apart=yes] .pt i.miss { opacity: 1; clip-path: none; background: none; inset: var(--top) 0 auto; height: var(--h); box-shadow: inset 0 0 0 2px var(--ink); }
[data-apart=yes] .pt i.dbl { filter: drop-shadow(5px 5px 0 var(--ink)); }
[data-apart=yes] .pt:is(.ok, .twice)::before, [data-apart=yes] .pt:is(.none, .some)::after { opacity: 0; }
.rn { display: block; transition: transform .45s cubic-bezier(.5,0,.1,1); } [data-apart=yes] .guide .pt.none::after { opacity: 1; } [data-apart=yes] .rn { transform: translateY(-31px); }
.lanes { position: absolute; left: 0; top: 0; display: flex; flex-direction: column; justify-content: space-between; height: var(--s); font-weight: 600; font-size: 15px; line-height: 1; opacity: 0; transition: opacity .3s; } [data-apart=yes] .lanes { opacity: 1; }
.lanes span { display: flex; align-items: center; gap: 8px; flex: 1; } .lanes i { width: 12px; height: 12px; background: var(--k); }

/* the table of squares */
.pr { --s: 84px; width: 100%; border-collapse: separate; border-spacing: 0; table-layout: fixed; text-align: left; }
.pr th { font-weight: 700; font-size: 16px; line-height: 1.25; vertical-align: bottom; padding: 0 12px 18px 0; border: 0; color: var(--ink); overflow-wrap: anywhere; } .pr th:first-child { width: 14%; }
.pr th small { display: block; font-weight: 400; font-size: 15px; color: var(--t2); }
.pr tbody th { position: relative; vertical-align: top; padding: 0 12px 0 0; font-size: 17px; }
.pr td { vertical-align: top; padding: 0 14px 30px 0; border: 0; } .pr tbody tr:last-child td { padding-bottom: 0; }
.pr .cut { border-left: 2px solid var(--ink); padding-left: 26px; } .pr .out { border-left: 2px dashed var(--t3); padding-left: 26px; }
.pr.wide thead .out { width: 19%; } .pr.wide thead tr:has(> :nth-child(8)) :is(.cut, .out) { width: 15%; } /* room for the line and its margin */
.pr td .wd { margin-top: calc(var(--s) * .25); } .pr td a { display: block; color: inherit; text-decoration: none; } .pr td a:hover .wd { text-decoration: underline; text-underline-offset: 3px; }
.pr .said { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.pr.tall { display: none; } .down > .pr.wide { display: none; } .down > .pr.tall { display: table; }
.pr.tall th:first-child { width: 40%; } .pr.tall tbody th { font-size: 16px; padding-bottom: 26px; }
.key { display: flex; flex-wrap: wrap; gap: 10px 26px; font-size: 15px; font-weight: 600; background: var(--paper); padding: 12px 16px; } .key span { display: inline-flex; align-items: center; gap: 9px; } .key i { width: 20px; height: 20px; flex: none; border: 2px solid var(--ink); background: var(--k); }
.guide { list-style: none; margin: 40px 0 0; padding: 24px 0 0; border-top: 2px solid var(--ink); display: grid; grid-template-columns: repeat(auto-fit, minmax(min(230px, 100%), 1fr)); gap: 18px 30px; }
.guide li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 14px; align-items: center; font-size: 15px; line-height: 1.4; } .guide .pt { --s: 40px; --l: 2px; }
.sheet { position: relative; background: var(--paper); padding: clamp(20px, 3.2vw, 46px); margin: 0 24px; }
.sheet::before { content: ""; position: absolute; inset: -24px; pointer-events: none; --q: linear-gradient(var(--ink) 0 0); background: var(--q) 24px 0/2px 15px, var(--q) 0 24px/15px 2px, var(--q) calc(100% - 24px) 0/2px 15px, var(--q) 100% 24px/15px 2px, var(--q) 24px 100%/2px 15px, var(--q) 0 calc(100% - 24px)/15px 2px, var(--q) calc(100% - 24px) 100%/2px 15px, var(--q) 100% calc(100% - 24px)/15px 2px; background-repeat: no-repeat; }
@media (max-width: 760px) { .pr.wide { display: none; } .pr.tall { display: table; } .pr.tall { --s: 54px; } .sheet { margin: 0; } .sheet::before { content: none; } [data-apart=yes] .pr.tall .rn { transform: none; } }
@media print { .pt, .pt *, .pt::before, .key i, .lanes i { -webkit-print-color-adjust: exact; print-color-adjust: exact; } }
`;
