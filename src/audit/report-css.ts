/**
 * The look of the two kinds of files an audit leaves: the report as a page, and the sheets of paper. The colours are in
 * src/look.ts and the squares in src/sheet-css.ts. The page of the service has the same look (static/report.css).
 */
import { MONO, SANS } from '../look.js';

/** Sizes and the two ways things move. */
const SIZES = `
  :root { --sans: ${SANS}; --mono: ${MONO}; --say: clamp(38px, 4px + 9.6vw, 92px); --part: clamp(27px, 2.9vw, 38px); --item: 20px; --read: 17px; --small: 15px;
    --pad: clamp(18px, 3.4vw, 48px); --press: cubic-bezier(.2, .9, .2, 1); --slide: cubic-bezier(.5, 0, .1, 1); --under: 20px; }`;

/** The page. Everything that moves is a "from": without motion, on paper and in a picture the page is complete. */
export const PAGE_CSS = `${SIZES}
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--paper); color: var(--ink); font-family: var(--sans); font-size: var(--read); line-height: 1.5; }
  h1, h2, h3, h4, p, ul, ol, dl, dd, figure { margin: 0; }
  ul, ol { padding: 0; list-style: none; }
  a { color: inherit; text-decoration-thickness: 1px; text-underline-offset: 4px; }
  a:hover { text-decoration-thickness: 2px; }
  :focus-visible { outline: 3px solid var(--ink); outline-offset: 3px; }
  code, .mono { font-family: var(--mono); font-size: var(--small); overflow-wrap: anywhere; }
  .in { max-width: calc(1200px + 2 * var(--pad)); margin-inline: auto; padding-inline: var(--pad); }
  .quiet { color: var(--t2); }
  .small { font-size: var(--small); }
  .unseen { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
  [hidden] { display: none !important; }
  h1 { font-size: var(--say); font-weight: 900; line-height: .96; letter-spacing: -.035em; text-wrap: balance; }
  h2 { font-size: var(--part); font-weight: 800; line-height: 1.08; letter-spacing: -.02em; text-wrap: balance; }
  h3 { font-size: var(--item); font-weight: 700; line-height: 1.3; }
  summary { cursor: pointer; }
  .fold > summary { display: flex; align-items: center; gap: 10px; min-height: 44px; font-weight: 700; list-style: none; }
  .fold > summary::-webkit-details-marker { display: none; }
  .fold > summary::before { content: ""; flex: none; width: 10px; height: 12px; background: currentColor; clip-path: polygon(0 0, 100% 50%, 0 100%); transition: transform .2s; }
  .fold[open] > summary::before { transform: rotate(90deg); }
  .fold > summary:hover { text-decoration: underline; text-underline-offset: 4px; }
  .pr { --s: clamp(70px, 7.2vw, 92px); }
  .pr th:first-child, .pr td:first-child { width: 13%; }
  .pr td { padding: 0 12px 30px 0; }
  .pr td .wd { margin-top: calc(var(--s) * .22); }
  .pr.tall :is(th, td):first-child { width: 38%; }
  .pr.tall tbody th { padding-bottom: 22px; }
  .pr.tall td { padding-bottom: 22px; }
  .table { background: var(--table); overflow: clip; }
  .sheet { padding: clamp(20px, 3.4vw, 48px); }
  .key { gap: 8px 24px; }
  .guide { grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px 28px; }
  .guide li { gap: 12px; line-height: 1.35; }
  .guide .pt { --s: 30px; }
  .guide b { display: block; }
  @media (max-width: 900px) {
    .guide { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  }
  .mk { width: 28px; height: 28px; flex: none; fill: none; stroke: currentColor; stroke-width: 3; }
  .mk rect { stroke: none; fill: currentColor; }
  .mk .in-mk { stroke: var(--paper); }
  .mk { color: var(--ink); }
  .mk.fix { color: var(--pen); }
  .mk.not { color: var(--t3); }
  .dots { display: block; width: 100%; height: auto; overflow: visible; fill: none; stroke: currentColor; stroke-linecap: round; stroke-dasharray: 0 10; }
  .dots .rest { stroke-width: 2.4; opacity: .5; }
  .dots .got { stroke-width: 8.8; }
  .dots.block { display: none; }
  @media (max-width: 760px) {
    .dots.long { display: none; }
    .dots.block { display: block; }
  }
  .pair { --s: clamp(76px, 8.4vw, 108px); --gap: clamp(34px, 5vw, 64px); display: flex; flex-wrap: wrap; align-items: center; gap: 24px var(--gap); padding: clamp(18px, 2vw, 26px) clamp(16px, 2vw, 26px) 0; }
  .pair figcaption { margin-top: 22px; font-size: 15px; font-weight: 700; }
  .pair p { flex: 1 1 220px; max-width: 24em; }
  .pair i.was { opacity: 0; }
  .pair .clear .y.was { transform: translate(-14%, -14%) scale(.56); }
  .pair .clear .c.was { transform: translate(14%, 14%) scale(.56); }
  .addr { display: inline-block; padding: 14px 0; font-size: clamp(16px, 1.9vw, 21px); }
  .addr mark { background: none; color: inherit; box-shadow: inset 0 -3px 0 var(--pen); }
  .lede { max-width: 30em; font-size: clamp(18px, 1.6vw, 21px); line-height: 1.42; }
  .meta { margin-top: 6px; font-size: var(--small); color: var(--t2); }
  .health { margin-top: clamp(26px, 3.4vw, 44px); padding-top: clamp(18px, 2vw, 26px); border-top: 2px solid var(--ink); }
  .health-n { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 4px 34px; align-items: center; }
  .health-n strong { display: block; font-size: clamp(52px, 5.4vw, 72px); font-weight: 900; line-height: .9; letter-spacing: -.045em; }
  .health-n strong small { font-size: 19px; font-weight: 600; letter-spacing: 0; color: var(--t2); }
  .health-n strong.blank { font-size: clamp(34px, 3.4vw, 44px); letter-spacing: -.03em; }
  .health-n p { font-size: var(--small); }
  .health-n p b { font-size: var(--read); }
  .parts { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 18px 22px; margin-top: 26px; }
  .parts li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 4px 11px; align-content: start; font-size: 15px; line-height: 1.35; color: var(--t2); }
  .parts b { display: block; color: var(--ink); font-size: 16px; }
  .parts .fix-w { color: var(--pen); font-weight: 700; }
  .parts .word { color: var(--ink); font-weight: 700; }
  .parts a { text-decoration: none; }
  .parts a:hover b { text-decoration: underline; text-underline-offset: 3px; }
  @media (max-width: 1060px) {
    .parts { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  }
  @media (max-width: 760px) {
    .parts { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
    .health-n { grid-template-columns: minmax(0, 1fr); gap: 12px; }
  }
  .body { display: grid; gap: clamp(54px, 6.4vw, 92px); padding-block: clamp(40px, 5vw, 72px) clamp(54px, 6.4vw, 96px); }
  .body > * { min-width: 0; scroll-margin-top: var(--under); }
  .since { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 22px; margin-top: 12px; color: var(--t2); }
  .since b { color: var(--ink); font-weight: 800; }
  .since a { color: var(--ink); font-weight: 600; }
  .since .pen { color: var(--pen); }
  .fixed { display: grid; gap: 14px; margin-top: 24px; padding-top: 20px; border-top: 2px solid var(--ink); }
  .fixed li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 16px; align-items: center; font-weight: 600; }
  .fixed .pt { --s: 34px; --l: 2px; }
  .fixed .ring { stroke-dashoffset: 1.02; }
  .seen { width: 100%; margin-top: 12px; border-collapse: collapse; font-size: 15px; text-align: left; }
  .seen :is(th, td) { padding: 8px 14px 8px 0; border-bottom: 1px solid var(--hair); vertical-align: top; }
  .seen th { color: var(--t2); font-weight: 600; }
  .seen small { display: block; font-size: 15px; color: var(--t2); }
  .scroll { overflow-x: auto; }
  .seen td { min-width: 92px; }
  .ways { width: 100%; margin-top: 24px; border-collapse: collapse; text-align: left; }
  .ways :is(th, td) { padding: 16px 20px 16px 0; border-top: 1px solid var(--hair); vertical-align: middle; }
  .ways thead th { border: 0; padding-bottom: 8px; font-size: var(--small); color: var(--t2); }
  .ways tbody tr:first-child > * { border-top: 2px solid var(--ink); }
  .ways tbody th { width: 24%; font-size: var(--item); font-weight: 700; line-height: 1.25; }
  .ways .pt { --s: 40px; --l: 2px; }
  .ways .got-it { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 12px; align-items: center; font-weight: 600; line-height: 1.3; }
  .ways .pen { color: var(--pen); }
  @media (max-width: 760px) {
    .ways, .ways tbody, .ways tr { display: block; }
    .ways thead { display: none; }
    .ways tr { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 16px; padding: 16px 0; border-top: 1px solid var(--hair); }
    .ways tbody tr:first-child { border-top: 2px solid var(--ink); }
    .ways tbody :is(th, td), .ways tbody tr:first-child > * { width: auto; padding: 0; border: 0; }
    .ways tbody :is(th, td.all) { grid-column: 1 / -1; }
  }
  .first { display: grid; gap: 0; }
  .first li { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; gap: 6px 24px; align-items: center; padding: 18px 0; border-top: 1px solid var(--hair); font-size: clamp(20px, 2.2vw, 27px); font-weight: 800; }
  .first li:first-child { border-top: 2px solid var(--ink); }
  .first .pt { --s: 56px; }
  @media (max-width: 760px) {
    .first li { grid-template-columns: auto minmax(0, 1fr); }
    .first code { grid-column: 2; }
  }
  .spec { margin-top: 22px; }
  .spec > div { display: grid; grid-template-columns: minmax(180px, 290px) minmax(0, 1fr); gap: 4px clamp(20px, 5.6vw, 84px); padding: 16px 0; border-top: 1px solid var(--hair); }
  .spec > div:first-child { border-top: 2px solid var(--ink); }
  .spec dt { font-weight: 700; }
  .spec dd { max-width: 46em; }
  .spec ul { display: grid; gap: 6px; }
  .spec .row { display: flex; flex-wrap: wrap; gap: 2px 18px; }
  .spec .fold > form { padding: 6px 0 10px; }
  @media (max-width: 760px) {
    .spec > div { grid-template-columns: minmax(0, 1fr); }
  }
  .bar.client .in { gap: 6px 26px; flex-wrap: nowrap; }
  .bar.client .brand { margin-right: auto; }
  .pdfs { display: flex; align-items: center; gap: clamp(10px, 2vw, 24px); font-size: 16px; white-space: nowrap; }
  .pdfs a { display: inline-flex; align-items: center; min-height: 44px; font-weight: 600; }
  .brand .plate { display: grid; place-items: center; flex: none; width: 40px; height: 40px; background: var(--ink); color: var(--paper); font-size: 19px; font-weight: 900; letter-spacing: -.04em; }
  .cover { padding-block: clamp(34px, 5vw, 64px) clamp(30px, 4vw, 54px); }
  .cover-h { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 4px 30px; margin-bottom: clamp(20px, 3vw, 38px); font-size: 18px; }
  .cover-h p:first-child { font-weight: 700; overflow-wrap: anywhere; }
  @media (max-width: 430px) {
    .bar.client .in { gap: 10px; }
    .bar.client .brand { gap: 8px; font-size: 19px; line-height: 1.1; }
    .pdfs { gap: 9px; font-size: 15px; }
  }
  @media (max-width: 760px) {
    .cover h1 { font-size: clamp(32px, 9.3vw, 64px); }
  }
  .cover .lede { margin-top: clamp(16px, 2vw, 24px); }
  .cover .told { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 10px 30px; margin: clamp(26px, 4vw, 52px) 0 clamp(22px, 2.6vw, 34px); padding-top: clamp(16px, 2vw, 22px); border-top: 2px solid var(--ink); }
  .cover .told h2 { font-size: clamp(21px, 1.9vw, 25px); }
  .cover .guide { margin: clamp(22px, 4.4vw, 50px) 24px 0; }
  .routes { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 22px clamp(24px, 4vw, 52px); margin: clamp(26px, 3.4vw, 42px) 24px 0; padding-top: 20px; border-top: 2px solid var(--ink); }
  .routes h2 { margin-bottom: 4px; font-size: 22px; }
  .routes a { font-weight: 700; }
  @media (max-width: 760px) {
    .cover .guide, .routes { margin-inline: 0; }
    .routes { grid-template-columns: minmax(0, 1fr); gap: 16px; }
  }
  .points { counter-reset: p; }
  .points > .next { max-width: 42em; margin-top: 14px; font-size: 19px; line-height: 1.45; }
  .points > h3 { display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px 14px; margin-top: clamp(38px, 4.4vw, 62px); padding-bottom: 14px; font-size: 24px; font-weight: 800; letter-spacing: -.01em; }
  .points > h3 span { font-size: 17px; font-weight: 400; letter-spacing: 0; color: var(--t2); }
  .point { counter-increment: p; border-top: 1px solid var(--hair); scroll-margin-top: var(--under); }
  h3 + .point { border-top: 2px solid var(--ink); }
  .point > summary { display: grid; grid-template-columns: 92px minmax(0, 1fr) auto; gap: 0 clamp(18px, 3vw, 40px); align-items: start; padding: clamp(20px, 2.2vw, 30px) 0; list-style: none; }
  .point > summary::-webkit-details-marker { display: none; }
  .point .n { position: relative; isolation: isolate; font-size: 76px; font-weight: 900; line-height: .84; letter-spacing: -.05em; }
  .point .n::before { content: counter(p); }
  .point .n :is(i, b) { position: absolute; z-index: -1; left: 0; top: 0; font-style: normal; font-weight: 900; color: var(--y); }
  .point .n b { color: var(--c); }
  .point .n :is(i, b)::before { content: counter(p); }
  .point h4 { font-size: clamp(22px, 2.1vw, 28px); font-weight: 800; line-height: 1.15; letter-spacing: -.015em; text-wrap: balance; }
  .point summary p { max-width: 42em; margin-top: 8px; color: var(--t2); }
  .point summary:hover h4 { text-decoration: underline; text-decoration-thickness: 2px; text-underline-offset: 5px; }
  .point .show { display: inline-flex; align-items: center; gap: 10px; min-height: 44px; margin-top: 4px; font-weight: 700; grid-column: 2; grid-row: 2; }
  .point .show::before { content: ""; width: 10px; height: 12px; background: currentColor; clip-path: polygon(0 0, 100% 50%, 0 100%); transition: transform .2s; }
  .point[open] .show::before { transform: rotate(90deg); }
  .point .pair { grid-column: 3; grid-row: 1 / span 2; --s: 64px; --gap: 34px; flex-wrap: nowrap; align-items: flex-start; padding: 12px 10px 0 16px; }
  .point .pair figcaption { max-width: 74px; margin-top: 17px; line-height: 1.25; }
  .point .inside { margin: 0 0 34px calc(92px + clamp(18px, 3vw, 40px)); max-width: 46em; display: grid; gap: 16px; }
  .point .inside h5 { margin: 0 0 2px; font-size: 17px; font-weight: 800; }
  .point .inside ul { display: grid; gap: 5px; }
  .point .fold { border-top: 1px solid var(--hair); }
  .point .fold + .fold { margin-top: -16px; }
  .point .fold > :not(summary) { margin-bottom: 14px; }
  .point:has(:target) h4 { text-decoration: underline; text-decoration-color: var(--pen); text-decoration-thickness: 3px; text-underline-offset: 5px; }
  .point.light > summary { grid-template-columns: 92px minmax(0, 1fr) 140px; padding: 15px 0 17px; }
  .point.light .show { grid-column: 3; grid-row: 1; margin-top: -8px; }
  .point.light .n { font-size: 30px; line-height: 1; letter-spacing: -.02em; }
  .point.light h4 { font-size: 20px; font-weight: 700; }
  .point.light summary p { margin-top: 3px; }
  .ticket { padding: 16px 18px; background: var(--tint); white-space: pre-wrap; }
  .shot { display: flex; flex-wrap: wrap; gap: 20px; margin-top: 14px; }
  .shot figure { width: 200px; }
  .shot svg { display: block; width: 100%; height: auto; border: 1px solid var(--hair); background: #fff; }
  .shot figcaption { margin-top: 6px; font-size: 15px; line-height: 1.35; color: var(--t2); }
  .visit ol { display: grid; gap: 10px; counter-reset: v; padding-bottom: 8px; }
  .visit li { display: grid; grid-template-columns: 26px minmax(0, 1fr); margin: 0 !important; counter-increment: v; }
  .visit li::before { content: counter(v) "."; font-weight: 700; }
  .foot { margin-top: 0; padding-top: 18px; border-top: 2px solid var(--ink); max-width: none; font-size: 15px; color: var(--t2); }
  @media (max-width: 760px) {
    .point > summary, .point.light > summary { grid-template-columns: 46px minmax(0, 1fr); gap: 0 12px; }
    .point .n { font-size: 46px; }
    .point.light .n { font-size: 24px; }
    .point .pair { grid-column: 2; grid-row: 2; padding: 20px 0 0 12px; }
    .point .show, .point.light .show { grid-column: 2; grid-row: 3; margin-top: 4px; }
    .point.light > summary { padding-bottom: 4px; }
    .point .pair figcaption { max-width: none; }
    .point .inside { margin-left: 0; }
  }
  .films { position: absolute; inset: 0; overflow: clip; pointer-events: none; }
  .films i { position: absolute; inset: 0; background: var(--k); mix-blend-mode: var(--blend); }
  .films .y { transform: translateX(-109%) rotate(-2deg); }
  .films .c { transform: translateX(109%) rotate(2deg); }
  @media (max-width: 760px) {
    .films .y { transform: translateX(-101%); }
    .films .c { transform: translateX(101%); }
  }
  .say-ink { display: block; width: fit-content; position: relative; isolation: isolate; }
  .say-ink::before, .say-ink::after { content: attr(data-say) / ""; position: absolute; z-index: -1; inset: 0; color: var(--y); }
  .say-ink::after { color: var(--c); }
  .mended .ring { stroke-dashoffset: 1.02; }
  @media print {
    .films, .say-ink::before, .say-ink::after, .point .n :is(i, b) { display: none; }
  }
  @media screen and (prefers-reduced-motion: no-preference) {
    .say-ink::before { animation: register-y .8s var(--press) backwards; }
    .say-ink::after { animation: register-c .8s .06s var(--press) backwards; }
    .health .got { animation: count .6s 860ms steps(var(--p), end) backwards; }
    .mended .pt::after { box-shadow: inset 0 0 0 var(--l, 3px) var(--ink); animation: gone .3s 1.3s backwards; }
    .pr .mended .ring, .fixed .ring { animation: unpen .4s .85s ease-in backwards; }
    .fixed .pt i { animation: pour .5s 1.05s var(--press) backwards; }
    .fixed .pt .c { animation-delay: 1.15s; }
    .fixed .pt::before { animation: appear .2s 1.4s backwards; }
    .point[open] .then { animation: pull .45s .15s var(--slide) backwards; }
    .point[open] .then .was { animation: drain .45s .55s var(--slide) backwards; }
    .point[open] .then .ok i:not(.was) { animation: pour .5s .5s var(--press) backwards; }
    .point[open] .then .ok .c:not(.was) { animation-delay: .6s; }
    .point[open] .then .ok::before { animation: appear .2s .9s backwards; }
    .fold[open]::details-content, .point[open]::details-content { animation: unroll .3s var(--slide); }
    .films .y { animation: lift .85s .12s cubic-bezier(.6, 0, .1, 1) backwards; }
    .films .c { animation: lift .85s cubic-bezier(.6, 0, .1, 1) backwards; }
    .cover .pr .ring { animation: pen .36s calc(var(--i, 0) * 48ms + 760ms) ease-out backwards; }
    @supports (animation-timeline: view()) {
      .point .n i { animation: register-y linear both; animation-timeline: view(); animation-range: entry 0% cover 42%; }
      .point .n b { animation: register-c linear both; animation-timeline: view(); animation-range: entry 0% cover 42%; }
    }
    @keyframes pour {
      from { clip-path: inset(100% 0 0 0); transform: translate(-10%, 9%); }
      55% { clip-path: inset(0); }
    }
    @keyframes drain {
      from { opacity: 1; clip-path: inset(0); }
      99% { opacity: 1; clip-path: inset(0 0 100% 0); }
    }
    @keyframes pull {
      from { transform: translateX(calc(-1 * (var(--s) + var(--gap)))); }
    }
    @keyframes pen {
      from { stroke-dashoffset: 1.02; }
    }
    @keyframes unpen {
      from { stroke-dashoffset: 0; }
    }
    @keyframes count {
      from { clip-path: inset(-20% 100% -20% 0); }
      to { clip-path: inset(-20% 0 -20% 0); }
    }
    @keyframes appear {
      from { opacity: 0; }
    }
    @keyframes gone {
      from { opacity: 1; }
    }
    @keyframes unroll {
      from { clip-path: inset(0 0 100% 0); }
      to { clip-path: inset(0 0 0 0); }
    }
    @keyframes register-y {
      from { transform: translate(-.13em, -.05em); }
    }
    @keyframes register-c {
      from { transform: translate(.13em, .06em); }
    }
    @keyframes lift {
      from { transform: none; }
    }
  }
  .bar { border-bottom: 2px solid var(--ink); }
  .bar .in { display: flex; align-items: center; min-height: 64px; }
  .brand { display: inline-flex; align-items: center; gap: 11px; font-size: 21px; font-weight: 900; letter-spacing: -.02em; text-decoration: none; }
  .brand svg { width: 30px; height: 30px; flex: none; isolation: isolate; } .brand rect { mix-blend-mode: var(--blend); }
  .brand span { overflow-wrap: anywhere; }
  body { overflow-wrap: break-word; }
  .in { max-width: 1296px; }
  .key { padding: 0; background: none; }
  .guide { margin: 40px 0 0; padding-top: 0; border-top: 0; list-style: none; }
  .brand img { max-height: 44px; max-width: 220px; padding: 5px 8px; background: #fff; }
  .body { display: block; }
  .body > * + * { margin-top: clamp(54px, 6.4vw, 92px); }
  .body > p { max-width: 46em; }
  h2, h3, h4, .lede, .meta, li, dd, td, .point p { overflow-wrap: anywhere; }
  .sample { display: flex; flex-wrap: wrap; gap: 4px 20px; max-width: 1296px; margin: 0 auto; padding: 11px var(--pad); }
  .sample strong { margin-right: auto; }
  .intro { max-width: 44em; margin-top: 10px; }
  .next { max-width: 42em; margin-top: 14px; font-size: 19px; line-height: 1.45; }
  .fixed li > div { min-width: 0; }
  .fixed .fold { font-weight: 400; }
  .fixed + p { margin-top: 18px; }
  .verification p { margin-block: 6px; }
  .point .inside ul, .spec ul { list-style: none; }
  /* A link goes here: in the part that opens, and at the height of the title. */
  .point { position: relative; } .mark { position: absolute; left: 0; top: 0; scroll-margin-top: 8px; }
  .point .inside { grid-template-columns: minmax(0, 1fr); }
  .point .fold > div > p { margin-top: 12px; }
  .ticket { margin: 0; }
  .visit small { font-size: var(--read); font-weight: 400; color: var(--t2); }
  .visit img { float: right; width: 120px; max-height: 150px; margin-left: 14px; object-fit: cover; object-position: top; border: 1px solid var(--hair); }
  .visit li { overflow: hidden; }
  .visits .fold:first-child > summary { margin-top: -10px; }
  .shot { display: block; width: 240px; margin-top: 16px; }
  .shot img { display: block; width: 100%; max-height: 300px; object-fit: cover; object-position: top; border: 1px solid var(--hair); background: #fff; }
  .spec .seen { margin-top: 0; } .spec .seen .mono { overflow-wrap: normal; }
  .first { margin-top: 24px; } .first .ptw { flex: none; }
  .ways small { display: block; font-weight: 400; font-size: var(--small); color: var(--t2); }
  .tells { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 24px clamp(24px, 3.4vw, 48px); max-width: 76em; margin-top: 18px; }
  .tells h5 { margin: 0 0 4px; font-size: 17px; font-weight: 800; }
  footer { padding-top: 18px; border-top: 2px solid var(--ink); font-size: var(--small); color: var(--t2); }
  .mended .pt:not(.ok)::after { box-shadow: none; }
  @media (max-width: 760px) { .tells { grid-template-columns: minmax(0, 1fr); } .shot { width: 180px; } .guide { margin-top: 24px; } }
  @media (max-width: 420px) { .bar.client .in { flex-wrap: wrap; gap: 0 8px; padding-block: 8px; } .brand { gap: 8px; font-size: 19px; } .brand span { overflow-wrap: break-word; } .pdfs { gap: 8px; }
    .visits .fold:first-child > summary { margin-top: 0; } .visits .fold > summary { padding-block: 6px; } }
  @media print {
    body { font-size: 14px; } .bar .pdfs, .routes, .sample { display: none; } .in { max-width: none; padding-inline: 0; }
    .cover { padding-block: 24px; } .cover h1 { font-size: 44px; } .cover .sheet { padding: 24px; } .pr.wide { --s: 48px; display: table; } .pr.tall { display: none; } .pr th { font-size: 12px; } .pr tbody th { font-size: 12px; } .pr :is(small, .wd) { font-size: 11.5px; } .pr :is(.cut, .out) { padding-left: 12px; }
    .parts { grid-template-columns: repeat(3, minmax(0, 1fr)); } .point > summary { grid-template-columns: 50px minmax(0, 1fr) auto; } .point .n { font-size: 40px; } .point .inside { margin-left: 50px; } tr, .visit li { break-inside: avoid; } h2, h3 { break-after: avoid; }
  }
@media screen and (min-width: 761px) and (max-width: 900px) {
  /* a tablet has no room for seven squares beside each other and their words */
  .pr.wide { display: none; }
  .pr.tall { display: table; --s: 64px; }
  [data-apart=yes] .pr.tall .rn { transform: none; }
}`;

/** Paper. One em is 10.5 pt; \`--k\` makes a sheet smaller that would not hold its text. */
export const PAPER_CSS = `${SIZES}
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--paper); color: var(--ink); font-family: var(--sans); font-size: var(--read); line-height: 1.5; }
  h1, h2, h3, h4, p, ul, ol, dl, dd, figure { margin: 0; }
  ul, ol { padding: 0; list-style: none; }
  a { color: inherit; text-decoration-thickness: 1px; text-underline-offset: 4px; }
  code, .mono { font-family: var(--mono); font-size: var(--small); overflow-wrap: anywhere; }
  .quiet { color: var(--t2); }
  [hidden] { display: none !important; }
  h2 { font-size: var(--part); font-weight: 800; line-height: 1.08; letter-spacing: -.02em; text-wrap: balance; }
  h3 { font-size: var(--item); font-weight: 700; line-height: 1.3; }
  .pr { --s: clamp(70px, 7.2vw, 92px); }
  .pr th:first-child, .pr td:first-child { width: 13%; }
  .pr td { padding: 0 12px 30px 0; }
  .pr td .wd { margin-top: calc(var(--s) * .22); }
  .pr.tall :is(th, td):first-child { width: 38%; }
  .pr.tall tbody th { padding-bottom: 22px; }
  .pr.tall td { padding-bottom: 22px; }
  .sheet { padding: clamp(20px, 3.4vw, 48px); }
  .key { gap: 8px 24px; }
  .guide { grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px 28px; }
  .guide li { gap: 12px; line-height: 1.35; }
  .guide .pt { --s: 30px; }
  .guide b { display: block; }
  .mk { width: 28px; height: 28px; flex: none; fill: none; stroke: currentColor; stroke-width: 3; }
  .mk rect { stroke: none; fill: currentColor; }
  .mk .in-mk { stroke: var(--paper); }
  .mk { color: var(--ink); }
  .mk.fix { color: var(--pen); }
  .mk.not { color: var(--t3); }
  .dots { display: block; width: 100%; height: auto; overflow: visible; fill: none; stroke: currentColor; stroke-linecap: round; stroke-dasharray: 0 10; }
  .dots .rest { stroke-width: 2.4; opacity: .5; }
  .dots .got { stroke-width: 8.8; }
  .dots.block { display: none; }
  .pair { --s: clamp(76px, 8.4vw, 108px); --gap: clamp(34px, 5vw, 64px); display: flex; flex-wrap: wrap; align-items: center; gap: 24px var(--gap); padding: clamp(18px, 2vw, 26px) clamp(16px, 2vw, 26px) 0; }
  .pair figcaption { margin-top: 22px; font-size: 15px; font-weight: 700; }
  .pair p { flex: 1 1 220px; max-width: 24em; }
  .pair i.was { opacity: 0; }
  .pair .clear .y.was { transform: translate(-14%, -14%) scale(.56); }
  .pair .clear .c.was { transform: translate(14%, 14%) scale(.56); }
  .addr { display: inline-block; padding: 14px 0; font-size: clamp(16px, 1.9vw, 21px); }
  .addr mark { background: none; color: inherit; box-shadow: inset 0 -3px 0 var(--pen); }
  .lede { max-width: 30em; font-size: clamp(18px, 1.6vw, 21px); line-height: 1.42; }
  .health { margin-top: clamp(26px, 3.4vw, 44px); padding-top: clamp(18px, 2vw, 26px); border-top: 2px solid var(--ink); }
  .health-n { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 4px 34px; align-items: center; }
  .health-n strong { display: block; font-size: clamp(52px, 5.4vw, 72px); font-weight: 900; line-height: .9; letter-spacing: -.045em; }
  .health-n strong small { font-size: 19px; font-weight: 600; letter-spacing: 0; color: var(--t2); }
  .health-n strong.blank { font-size: clamp(34px, 3.4vw, 44px); letter-spacing: -.03em; }
  .health-n p { font-size: var(--small); }
  .health-n p b { font-size: var(--read); }
  .parts { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 18px 22px; margin-top: 26px; }
  .parts li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 4px 11px; align-content: start; font-size: 15px; line-height: 1.35; color: var(--t2); }
  .parts b { display: block; color: var(--ink); font-size: 16px; }
  .parts .fix-w { color: var(--pen); font-weight: 700; }
  .parts .word { color: var(--ink); font-weight: 700; }
  .parts a { text-decoration: none; }
  .seen { width: 100%; margin-top: 12px; border-collapse: collapse; font-size: 15px; text-align: left; }
  .seen :is(th, td) { padding: 8px 14px 8px 0; border-bottom: 1px solid var(--hair); vertical-align: top; }
  .seen th { color: var(--t2); font-weight: 600; }
  .seen small { display: block; font-size: 15px; color: var(--t2); }
  .seen td { min-width: 92px; }
  .spec { margin-top: 22px; }
  .spec > div { display: grid; grid-template-columns: minmax(180px, 290px) minmax(0, 1fr); gap: 4px clamp(20px, 5.6vw, 84px); padding: 16px 0; border-top: 1px solid var(--hair); }
  .spec > div:first-child { border-top: 2px solid var(--ink); }
  .spec dt { font-weight: 700; }
  .spec dd { max-width: 46em; }
  .spec ul { display: grid; gap: 6px; }
  .leaf { position: relative; display: flex; flex-direction: column; height: 100%; padding: 2.5em 3.6em 1.9em; overflow: hidden; line-height: 1.42; }
  .leaf > * { flex: none; }
  .leaf :is(code, .mono) { font-size: .92em; }
  .leaf .run { display: flex; justify-content: space-between; align-items: center; gap: 2em; padding-bottom: .9em; border-bottom: .18em solid var(--ink); }
  .leaf .brand { gap: .5em; margin: 0; font-size: 1.5em; }
  .leaf .brand svg { width: 1.5em; height: 1.5em; }
  .leaf .brand .plate { width: 1.9em; height: 1.9em; font-size: 1em; }
  .leaf .p-host { margin-top: 1em; font-size: 1.25em; font-weight: 700; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .leaf .p-say { font-size: 4.9em; font-weight: 900; line-height: .98; letter-spacing: -.035em; }
  .leaf .p-lede { margin-top: .6em; max-width: 52em; }
  .leaf .clip2, .leaf .clip3, .leaf .clip4 { display: -webkit-box; -webkit-box-orient: vertical; overflow: hidden; -webkit-line-clamp: 2; }
  .leaf .clip3 { -webkit-line-clamp: 3; }
  .leaf .clip4 { -webkit-line-clamp: 4; }
  .leaf h2 { font-size: 2em; letter-spacing: -.02em; }
  .leaf h3 { font-size: 1.2em; font-weight: 800; line-height: 1.2; }
  .leaf .foot-run { display: flex; justify-content: space-between; gap: 2em; margin-top: auto; padding-top: .8em; border-top: 1px solid var(--hair); font-size: .86em; color: var(--t2); }
  .leaf .health { display: grid; grid-template-columns: 10.6em minmax(0, 1fr); gap: 0 2em; margin-top: 1em; padding-top: 1em; border-top: 1px solid var(--ink); }
  .leaf .health-n { position: relative; display: block; }
  .leaf .health-n strong { font-size: 3.6em; }
  .leaf .health-n strong small { font-size: .3em; }
  .leaf .health-n p { margin-top: .3em; font-size: .95em; line-height: 1.3; }
  .leaf .health-n p b { font-size: 1.05em; }
  .leaf .health-n > div { position: absolute; left: 12.6em; top: .3em; width: 36.6em; }
  .leaf .dots.long { display: block; }
  .leaf .dots.block { display: none; }
  .leaf .parts { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .7em 1.2em; margin-top: 2.1em; }
  .leaf .parts li { gap: 0 .7em; font-size: .92em; line-height: 1.3; }
  .leaf .parts b { font-size: 1.05em; }
  .leaf .mk { width: 1.7em; height: 1.7em; }
  .leaf .p-table { margin: 1.1em -3.6em 0; padding: .8em 2em 1.1em; background: var(--table); }
  .leaf .p-table-h { display: flex; justify-content: space-between; align-items: center; margin-bottom: .7em; padding-left: 1.6em; }
  .leaf .p-table h2 { font-size: 1.35em; }
  .leaf .key { flex: none; gap: .3em 1.4em; padding: .25em .7em; background: var(--paper); font-size: .95em; }
  .leaf .key i { width: 1.1em; height: 1.1em; border-width: .12em; }
  .leaf .p-sheet { padding: 1em 1.6em .9em; background: var(--paper); }
  .leaf .pr { --l: .22em; }
  .leaf .pr.wide { --s: 2.9em; display: table; }
  .leaf .pr.tall { display: none; }
  .leaf .pr.wide :is(th, td):first-child { width: 12%; }
  .leaf .pr th { padding: 0 .5em .7em 0; font-size: .95em; line-height: 1.2; }
  .leaf .pr th small, .leaf .pr .wd { font-size: .95em; }
  .leaf .pr tbody th { font-size: .95em; }
  .leaf .pr td { padding: 0 .4em .9em 0; }
  .leaf .pr td .wd { margin-top: .65em; line-height: 1.18; font-size: .9em; }
  .leaf .pr .cut { border-left-width: .18em; padding-left: 1.1em; }
  .leaf .pr .out { border-left-width: .18em; padding-left: 1.1em; }
  .leaf .pr.wide thead tr :is(.cut, .out) { width: 14%; }
  .leaf .three { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 0 2em; margin-top: .6em; counter-reset: t; }
  .leaf .three li { counter-increment: t; padding-top: .6em; border-top: .18em solid var(--ink); }
  .leaf .three li::before { content: counter(t); display: block; font-size: 2.6em; font-weight: 900; line-height: .95; letter-spacing: -.04em; }
  .leaf .three h3 { margin: .3em 0 .25em; font-size: 1.12em; }
  .leaf .p-not { display: grid; grid-template-columns: 7em minmax(0, 1fr); gap: 1em; margin-top: .9em; padding-top: .6em; border-top: 1px solid var(--hair); }
  .a4.front { background: var(--table); }
  .front .leaf { padding: 3.4em; }
  .front .p-sheet { position: relative; display: flex; flex-direction: column; height: 100%; padding: 2.6em 3em 2em; }
  .front .p-sheet::before { content: ""; position: absolute; inset: -1.7em; --q: linear-gradient(var(--ink) 0 0); --o: 1.7em; --n: 1.1em; --w: .16em; background: var(--q) var(--o) 0/var(--w) var(--n), var(--q) 0 var(--o)/var(--n) var(--w), var(--q) calc(100% - var(--o)) 0/var(--w) var(--n), var(--q) 100% var(--o)/var(--n) var(--w), var(--q) var(--o) 100%/var(--w) var(--n), var(--q) 0 calc(100% - var(--o))/var(--n) var(--w), var(--q) calc(100% - var(--o)) 100%/var(--w) var(--n), var(--q) 100% calc(100% - var(--o))/var(--n) var(--w); background-repeat: no-repeat; }
  .front .run { border: 0; padding: 0; }
  .front .p-host { margin-top: 2em; font-size: 1.5em; }
  .front .p-say { font-size: 5.6em; }
  .front .p-lede { font-size: 1.1em; }
  .front .pr.wide { display: none; }
  .front .pr.tall { --s: 4.5em; --l: .3em; display: table; margin-top: 2em; }
  .front .pr.tall :is(th, td):first-child { width: 23%; }
  .front .pr.tall td { padding-right: 2.4em; }
  .front .pr.tall :is(tbody th, td) { padding-bottom: 1.35em; vertical-align: middle; }
  .front .pr.tall thead th { font-size: 1.1em; }
  .front .pr.tall tbody th { font-size: 1.1em; }
  .front .pr.tall td > :is(a, span.cell) { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 1.4em; align-items: center; }
  .front .pr.tall td .wd { margin: 0; font-size: 1em; }
  .front .key { padding: 0; }
  .front .foot-run { border-top: .18em solid var(--ink); color: var(--ink); font-size: 1em; }
  .leaf .p-routes { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 2em; margin-top: 1em; }
  .leaf .p-routes > div { padding-top: .7em; border-top: 1px solid var(--ink); }
  .leaf .p-routes b { font-size: 1.2em; }
  .leaf .part-h { margin-bottom: 1.2em; }
  .leaf .part-h p { margin-top: .4em; color: var(--t2); }
  .p-point { display: grid; grid-template-columns: 11.4em minmax(0, 1fr); gap: 0 2.2em; padding: 1.5em 0 1.9em; border-top: .18em solid var(--ink); }
  .leaf > .p-point { flex: 1 1 auto; }
  .p-point .pn { font-size: 5.4em; font-weight: 900; line-height: .86; letter-spacing: -.05em; }
  .p-point h3 { font-size: 1.75em; letter-spacing: -.015em; line-height: 1.12; text-wrap: balance; }
  .p-point .kind { margin: .5em 0 .9em; color: var(--t2); }
  .p-point .kind b { color: var(--pen); }
  .p-point dl { display: grid; gap: .8em; margin-top: 1em; }
  .p-point dt { font-weight: 800; }
  .p-point .pair { --s: 4em; --gap: 2em; flex-wrap: nowrap; align-items: flex-start; padding: 2.4em 0 0 .9em; }
  .p-point .pt, .leaf .pair .pt { --l: .24em; }
  .p-point .pair figcaption { margin-top: 1.1em; font-size: .95em; line-height: 1.2; }
  .p-point .addr { padding: .2em 0; font-size: 1.15em; }
  .p-point.soft { border-top: 1px solid var(--ink); padding: 1.2em 0 1.5em; }
  .p-point.soft .pn { font-size: 2.8em; }
  .p-point.soft h3 { font-size: 1.35em; }
  .p-point.soft .kind b { color: var(--ink); }
  .p-point.soft dl { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .8em 2em; }
  .p-point.soft dl:has(> :nth-child(3)) { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 1.6em; }
  .proof { display: grid; grid-template-columns: 14.6em minmax(0, 1fr); gap: 0 2em; padding: .85em 0 .95em; border-top: 1px solid var(--hair); line-height: 1.36; }
  .proof h3 { font-size: 1.05em; }
  .proof li { padding-left: 1em; text-indent: -1em; }
  .proof li::before { content: "– "; }
  .proof .see { margin-top: .35em; color: var(--t2); }
  .leaf .plain { display: grid; gap: .5em; }
  .leaf .spec { margin-top: 1em; }
  .leaf .spec > div { grid-template-columns: 11.4em minmax(0, 1fr); gap: 2.2em; padding: .9em 0; }
  .leaf .spec > div:first-child { border-top: .18em solid var(--ink); }
  .leaf .spec table { width: 100%; border-collapse: collapse; text-align: left; }
  .leaf .spec table :is(th, td) { padding: .15em 1em .15em 0; font-weight: 400; }
  .leaf .spec thead th { font-weight: 700; }
  body { overflow-wrap: anywhere; }
  .a4 { width: 210mm; height: 296.8mm; background: var(--paper); break-after: page; -webkit-print-color-adjust: exact; print-color-adjust: exact; }
  .a4:last-child { break-after: auto; }
  .a4.front { background: var(--table); }
  .leaf { font-size: calc(3.704mm * var(--k, 1)); }
  .a4.long { height: auto; min-height: 296.8mm; } .a4.long .leaf { height: auto; min-height: 296.8mm; overflow: visible; }
  .leaf a { text-decoration: underline; }
  .leaf .brand { display: inline-flex; align-items: center; font-weight: 900; letter-spacing: -.02em; }
  .leaf .brand svg { flex: none; isolation: isolate; } .leaf .brand rect { mix-blend-mode: var(--blend); }
  .leaf .brand .plate { display: grid; place-items: center; flex: none; background: var(--ink); color: var(--paper); letter-spacing: -.04em; }
  .leaf .brand img { max-height: 2em; max-width: 10em; }
  .leaf .p-say { overflow: hidden; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 3; padding-bottom: .1em; }
  .leaf h2.sub { margin: 1em 0 0; font-size: 1.5em; }
  .leaf .spec { margin-top: 0; } .leaf .spec > div, .leaf .spec > div:first-child { border-top: 1px solid var(--hair); } .leaf .part-h + .spec > div:first-child { border-top: .18em solid var(--ink); }
  .leaf .spec dd { max-width: none; } .leaf .spec .seen { margin: 0; }
  .leaf .end { margin-top: 1.4em; }
  .leaf .guide { margin: 3em 0 0; padding: 1.4em 0 0; border-top: .18em solid var(--ink); grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 2em; } .leaf .guide li { font-size: 1.1em; } .leaf .guide .pt { --s: 4em; --l: .24em; }
  .leaf .btns { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 0 2em; margin-top: .6em; } .leaf .btns li { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: .9em; align-items: center; padding: .6em 0; border-top: 1px solid var(--hair); line-height: 1.3; } .leaf .btns .pt { --s: 2.2em; --l: .2em; }
  .front .btns { grid-template-columns: minmax(0, 1fr); } .front .btns li { padding: 1em 0; font-size: 1.15em; } .front .btns .pt { --s: 3.6em; --l: .28em; }
  .front .wd:not(.said) { font-size: 1em; }
  .leaf .p-say.lot { font-size: 3.9em; } .front .p-say.lot { font-size: 4.6em; }
  .leaf .mended .ring { display: none; }
  .leaf .health-n strong.blank { font-size: 2em; line-height: 1; }
  .leaf .three:has(> :last-child:nth-child(1)) { grid-template-columns: minmax(0, 1fr); } .leaf .three:has(> :last-child:nth-child(2)) { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .leaf:has(> .proof) > .p-point { flex: none; } .leaf > .p-point + .part-h { margin-top: 1em; }
  .leaf .spec[data-part=minute] { margin-top: 2em; }
  .front .pr.tall tbody th { padding-right: 1.8em; }
  @page { size: A4; margin: 0; }`;
