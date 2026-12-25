// Independent check of an audit: records every third-party request, cookie and consent-like button of a first visit
// with plain Playwright and none of TagProof's code. Compare its output with the report of `tagproof audit`.
//   node scripts/record-requests.mjs <url> <output-file-without-extension>
import { chromium } from 'playwright';
import { writeFileSync } from 'node:fs';
const [,, url, out] = process.argv;
const b = await chromium.launch();
const ctx = await b.newContext({ viewport: { width: 1366, height: 800 }, locale: 'en-US' });
const p = await ctx.newPage();
const reqs = [];
ctx.on('request', (r) => { try { const u = new URL(r.url()); if (/^http/.test(u.protocol)) reqs.push({ host: u.host, path: u.pathname, q: u.search.slice(0, 1500), m: r.method(), t: r.resourceType(), body: (r.postData() || '').slice(0, 800) }); } catch {} });
// Refused by the site's own Content-Security-Policy: seen as a request, but never sent.
ctx.on('requestfailed', (r) => { if (r.failure()?.errorText !== 'csp') return; const u = new URL(r.url()); const i = reqs.findLastIndex((x) => x.host === u.host && x.path === u.pathname); if (i >= 0) reqs.splice(i, 1); });
let err = null, status = null;
try { const r = await p.goto(url, { waitUntil: 'load', timeout: 45000 }); status = r?.status(); } catch (e) { err = String(e).slice(0, 200); }
await p.waitForTimeout(9000);
const cookies = (await ctx.cookies()).map((c) => c.name + ' @' + c.domain);
const text = await p.evaluate(() => {
  const o = []; const walk = (r) => { for (const e of r.querySelectorAll('button,a,[role=button],input[type=button]')) { const t = (e.innerText || e.value || '').trim(); const b = e.getBoundingClientRect(); if (t && b.width && /accept|agree|reject|decline|refuse|cookie|consent|allow|deny|necessary|đồng ý|từ chối|chấp nhận/i.test(t)) o.push(t.slice(0, 60)); } for (const e of r.querySelectorAll('*')) if (e.shadowRoot) walk(e.shadowRoot); }; walk(document); return [...new Set(o)].slice(0, 15);
}).catch(() => []);
await p.screenshot({ path: out + '.png' }).catch(() => {});
await b.close();
const site = new URL(url).host.split('.').slice(-2).join('.');
const third = {};
for (const r of reqs) if (!r.host.endsWith(site)) (third[r.host] ??= { n: 0, types: new Set(), sample: new Set() }, third[r.host].n++, third[r.host].types.add(r.t), third[r.host].sample.size < 3 && third[r.host].sample.add(r.m + ' ' + r.path.slice(0, 60)));
writeFileSync(out + '.json', JSON.stringify({ url, status, err, cookies, text, reqs }, null, 1));
console.log(`\n### ${url} status=${status} err=${err}\nconsent-like buttons: ${text.join(' | ')}\ncookies: ${cookies.join(', ')}`);
for (const [h, v] of Object.entries(third)) if ([...v.types].some((t) => ['fetch', 'xhr', 'ping', 'image', 'script', 'other', 'beacon'].includes(t))) console.log(`  ${h} x${v.n} [${[...v.types]}] ${[...v.sample].join(' ; ')}`);
