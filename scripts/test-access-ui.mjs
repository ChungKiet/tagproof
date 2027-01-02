/**
 * Can the service be used with a keyboard, a screen reader, 200% zoom and a small screen? A whole audit with the
 * keyboard alone, then every page: where the focus goes and whether it can be seen, whether an action is lost on a small
 * screen, and the rules of axe-core. Starts its own server, demo shop and simulated Shopify and GA4 (needs Go).
 *   npm install --no-save axe-core && node scripts/test-access-ui.mjs [server binary] [path of axe.min.js] [screenshot directory]
 */
import { execFileSync, spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { createInterface } from 'node:readline';
import { chromium } from 'playwright';

const [bin = 'dist/tagproof-server', axeFile = 'node_modules/axe-core/axe.min.js', shots] = process.argv.slice(2);
const PORT = 8089, SHOP = 4189, B = `http://127.0.0.1:${PORT}`;
const axe = await readFile(axeFile, 'utf8');
const data = await mkdtemp(path.join(os.tmpdir(), 'tp-access-'));
// A mail server that takes everything: the page behind the link in an email can only be opened with an email.
const mails = [];
const post = net.createServer((c) => {
  let data = false, mail = '';
  c.on('error', () => {}); c.write('220 test\r\n');
  createInterface({ input: c }).on('line', (l) => {
    if (data) { if (l === '.') { data = false; mails.push(mail); mail = ''; c.write('250 ok\r\n'); } else mail += `${l}\n`; return; }
    if (/^QUIT/i.test(l)) { c.end('221 bye\r\n'); return; }
    data = /^DATA/i.test(l); c.write(data ? '354 go on\r\n' : '250 ok\r\n');
  });
}).listen(SHOP + 1, '127.0.0.1');
const FAKE = `http://127.0.0.1:${SHOP + 2}`;
const env = { ...process.env, TAGPROOF_TEST_SHOPIFY: FAKE, TAGPROOF_TEST_GOOGLE: FAKE,
  TAGPROOF_GOOGLE_CLIENT_ID: 'fake-app', TAGPROOF_GOOGLE_CLIENT_SECRET: ['fake', 'app', 'secret'].join('-'), TAGPROOF_SHOPIFY_CLIENT_ID: 'fake-app', TAGPROOF_SHOPIFY_CLIENT_SECRET: ['fake', 'app', 'secret'].join('-'), TAGPROOF_CONTACT: 'help@example.com',
  TAGPROOF_SMTP_HOST: '127.0.0.1', TAGPROOF_SMTP_PORT: String(SHOP + 1), TAGPROOF_SMTP_FROM: 'alerts@example.com' }; delete env.TAGPROOF_API_TOKEN;
const up = async (url) => { for (let i = 0; i < 100; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await new Promise((r) => setTimeout(r, 200)); } throw new Error(`${url} did not start`); };
const gone = (p) => new Promise((r) => { if (p.exitCode !== null || p.signalCode !== null) r(); else { p.on('exit', r); p.kill(); } });
const api = async (at, body, method = 'POST') => { const r = await fetch(B + at, body === undefined ? {} : { method, body: JSON.stringify(body) }); if (!r.ok) throw new Error(`${at}: ${r.status} ${await r.text()}`); return r.json(); };
const problems = [];
const check = (ok, what) => { if (ok) console.log(`✓ ${what}`); else { problems.push(what); console.log(`✗ ${what}`); } };

const shop = spawn(process.execPath, ['demo-shop/server.mjs', '--port', String(SHOP)], { stdio: 'ignore' });
const simulated = path.join(data, process.platform === 'win32' ? 'fakeapi.exe' : 'fakeapi');
execFileSync('go', ['build', '-o', simulated, './internal/pull/fakeapi/run'], { cwd: 'server', stdio: 'inherit' });
const fake = spawn(simulated, ['-addr', `127.0.0.1:${SHOP + 2}`, '-keys', data], { stdio: 'ignore' });
const server = spawn(path.resolve(bin), ['-addr', `127.0.0.1:${PORT}`, '-cli', 'dist/cli.js', '-data', data, '-public-audit', '-audit-allow-private'], { env, stdio: 'ignore' });
// The sign-in page only exists on a server with a token.
const LOCKED = `http://127.0.0.1:${PORT + 1}`;
const locked = spawn(path.resolve(bin), ['-addr', `127.0.0.1:${PORT + 1}`, '-cli', 'dist/cli.js', '-data', path.join(data, 'locked')], { env: { ...env, TAGPROOF_API_TOKEN: 'made-up-for-this-test' }, stdio: 'ignore' });
const browser = await chromium.launch();

/** Presses Tab until an element with this name has the focus. */
async function tabTo(page, name, max = 80) {
  for (let i = 0; i < max; i++) {
    await page.keyboard.press('Tab');
    const at = await page.evaluate(() => { const e = document.activeElement; return e.getAttribute('aria-label') || e.labels?.[0]?.textContent || e.placeholder || e.textContent || ''; });
    if (name.test(at.trim().replace(/\s+/g, ' '))) return true;
  }
  throw new Error(`the keyboard does not get to ${name}`);
}

/** Walks through the page with Tab: what cannot be reached, and what does not show that it has the focus. */
async function walk(page) {
  const total = await page.evaluate(() => {
    const all = [...document.querySelectorAll('a[href], button, input, select, textarea, summary, [tabindex]')].filter((e) => !e.disabled && e.tabIndex >= 0 && e.type !== 'hidden' && e.checkVisibility({ visibilityProperty: true }));
    all.forEach((e, i) => { e.dataset.stop = String(i); });
    document.body.tabIndex = -1; document.body.focus(); window.scrollTo(0, 0);
    // One tab stop for a group of radio buttons.
    return all.map((e) => ({ name: (e.getAttribute('aria-label') || e.textContent || e.name || e.id).trim().replace(/\s+/g, ' ').slice(0, 50), radio: e.type === 'radio' ? e.name : '' }));
  });
  const seen = new Set(), faint = new Set(), hidden = new Set();
  for (let i = 0; i < total.length * 2 + 5; i++) {
    await page.keyboard.press('Tab');
    const look = () => page.evaluate(() => {
      const e = document.activeElement;
      if (!e || e === document.body || e === document.documentElement) return null;
      if (!e.dataset.stop) return { stop: '' }; // the browser makes boxes that scroll a stop of their own
      const r = e.getBoundingClientRect();
      const lit = (x) => { const s = getComputedStyle(x); return s.outlineStyle === 'auto' || s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2 && !/^rgba.*, 0\)$/.test(s.outlineColor); };
      let shown = false;
      for (let x = e, n = 0; x && n < 3; x = x.parentElement, n++) shown ||= lit(x);
      const box = r.width > 1 && r.height > 1 ? r : (e.closest('label') ?? e).getBoundingClientRect();
      return { stop: e.dataset.stop, radio: e.type === 'radio' ? e.name : '', shown, inView: box.bottom > 0 && box.top < innerHeight && box.right > 0 && box.left < innerWidth };
    });
    let f = await look();
    // The browser scrolls to the focus with its next frames: only what stays outside is hidden.
    for (let n = 0; n < 5 && f?.stop && !f.inView; n++) { await page.waitForTimeout(100); f = await look(); }
    if (!f) { if (seen.size) break; continue; }
    if (!f.stop) continue;
    seen.add(f.stop); if (f.radio) total.forEach((t, k) => { if (t.radio === f.radio) seen.add(String(k)); });
    if (!f.shown) faint.add(total[f.stop].name);
    if (!f.inView) hidden.add(total[f.stop].name);
  }
  return { lost: total.filter((_, i) => !seen.has(String(i))).map((t) => t.name), faint: [...faint], hidden: [...hidden] };
}

const actions = (page) => page.evaluate(() => [...document.querySelectorAll('main a[href], main button, main summary, main input:not([type=hidden]), main select, main textarea')].filter((e) => e.checkVisibility({ visibilityProperty: true }) && !e.closest('.table-wrap, .matrix, svg'))
  .map((e) => (e.getAttribute('aria-label') || e.labels?.[0]?.textContent || e.textContent || e.name).trim().replace(/\s+/g, ' ').slice(0, 60)));

try {
  await up(`http://127.0.0.1:${SHOP}/`); await up(`${B}/healthz`); await up(`${LOCKED}/healthz`);
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, permissions: ['clipboard-read', 'clipboard-write'] });
  const page = await context.newPage();

  // ---- a whole audit without a mouse
  await page.goto(`${B}/audits`);
  await page.keyboard.press('Tab');
  check(/skip/i.test(await page.evaluate(() => document.activeElement.textContent)), 'the first Tab offers to skip the navigation');
  await page.keyboard.press('Enter');
  check(await page.evaluate(() => document.activeElement.closest('main') !== null || document.activeElement.id === 'main'), 'and that moves the focus to the content');
  await tabTo(page, /website|address|shop/i);
  await page.keyboard.type(`http://127.0.0.1:${SHOP}`);
  await page.keyboard.press('Enter');
  await page.waitForURL(/\/audits\/\d+$/);
  check(await page.locator('[role=progressbar]').getAttribute('aria-label') !== null, 'the progress has a name');
  await page.locator('#findings').waitFor({ timeout: 240_000 });
  await tabTo(page, /^Fix: /);
  await page.keyboard.press('Enter');
  await tabTo(page, /^Copy it for my developer/);
  await page.keyboard.press('Enter');
  await page.getByText('Issue copied.').waitFor();
  check((await page.evaluate(() => navigator.clipboard.readText())).includes('Expected:'), 'from the address to a copied ticket with the keyboard alone');
  await tabTo(page, /^Check again/);
  await page.keyboard.press('Enter');
  await page.waitForURL(/\/audits\/2$/);
  await page.locator('#compared').waitFor({ timeout: 240_000 });
  check(true, 'and on to a second audit and its comparison');

  // ---- something to look at on every page
  const nobody = 'http://127.0.0.1:1/hook'; // alerts that cannot be delivered
  await api('/api/audits/1/monitor', { approved: true, alert_to: 'reader@example.com' });
  for (let i = 0; i < 200; i++) { const s = await api('/api/projects/1/scans'); if (s.length && s.every((x) => x.finished_at)) break; await new Promise((r) => setTimeout(r, 1000)); }
  await fetch(`${B}/api/audits/1/share`, { method: 'PUT', body: '{"shared":true}' });
  // A scan that waits after a deploy, one that was cancelled, and a project that is paused.
  const { name, base_url, journeys, plan } = await api('/api/projects/1');
  await api('/api/projects/1', { name, base_url, journeys, plan, schedule: '30 7 * * 1', timezone: 'Europe/Berlin', deploy_delay: 60, webhook_url: nobody }, 'PUT');
  await api('/api/projects/1/alerts/test', {});
  const waiting = (await api(new URL((await api('/api/projects/1')).deploy_url, B).pathname, { ref: 'v1.4.2' })).scan.id;
  const cancelled = (await api('/api/projects/1/scans', {})).scan.id;
  await api(`/api/scans/${cancelled}/cancel`, {});
  await api('/api/projects', { name: 'Paused shop', base_url, journeys, plan, schedule: '0 6 * * *', timezone: 'Asia/Tokyo' });
  await api('/api/projects/2/pause', {});
  const files = async (slot, name, q = '') => { const r = await fetch(`${B}/api/projects/1/recon/files/${slot}${q}`, { method: 'PUT', body: await readFile(`server/internal/recon/testdata/orders110/${name}`) }); if (!r.ok) throw new Error(await r.text()); };
  await files('orders', 'orders.csv'); await files('tracked-ga4', 'ga4.csv', '?run=1');
  const compared = async (id) => { for (let i = 0; i < 100; i++) { const x = (await api('/api/projects/1/recon')).latest; if (x?.id === id && x.status === 'done') return; await new Promise((r) => setTimeout(r, 200)); } throw new Error(`comparison ${id} did not end`); };
  await compared(1); await files('orders', 'orders.csv', '?run=1'); await compared(2); // the second follows the orders of the first
  for (let i = 0; i < 50 && !mails.length; i++) await new Promise((r) => setTimeout(r, 200));
  // A file that waits to be saved, and one with lines that cannot be read.
  const look = async (slot, text) => { const f = new FormData(); f.set('file', new Blob([text], { type: 'text/csv' }), 'export.csv'); const r = await fetch(`${B}/projects/1/recon/import/${slot}`, { method: 'POST', body: f, redirect: 'manual' }); if (r.status !== 303) throw new Error(`import of ${slot}: ${r.status}`); return r.headers.get('location'); };
  const imported = await look('orders', await readFile('server/internal/recon/testdata/orders110/orders.csv', 'utf8')), refused = await look('tracked-meta', 'order_id,value,time\n1,5,2026-12-01\n2,much,some day\n');
  // A shop and a property that are connected, access to one of them taken back, and a shop that waits to be confirmed.
  await api('/api/projects', { name: 'Connected shop', base_url, journeys, plan, timezone: 'Asia/Ho_Chi_Minh' });
  const { property, ...key } = JSON.parse(await readFile(path.join(data, 'shopify.json'), 'utf8'));
  const connect = async (id, slot, fields, file, confirm = true) => {
    const at = `${B}/projects/${id}/recon/connect/${slot}`, f = new FormData();
    for (const [k, v] of Object.entries(fields)) f.set(k, v);
    if (file) f.set('key', new Blob([file]), 'key.json');
    let r = await fetch(at, { method: 'POST', body: f, redirect: 'manual' });
    if (r.status !== 303) throw new Error(`${at}: ${r.status}`);
    if (!confirm) return;
    const draft = /name="id" value="(\d+)"/.exec(await (await fetch(at)).text())[1];
    r = await fetch(`${at}/confirm`, { method: 'POST', body: new URLSearchParams({ id: draft }), redirect: 'manual' });
    if (r.status !== 303) throw new Error(`${at}/confirm: ${r.status}`);
  };
  const loaded = async (want) => { for (let i = 0; i < 150; i++) { const c = (await api('/api/projects/3/recon')).connections ?? []; if (want.every((s, k) => c[k]?.state === s)) return; await new Promise((r) => setTimeout(r, 200)); } throw new Error(`the connections are not ${want}`); };
  await connect(3, 'orders', key); await connect(3, 'tracked-ga4', { account: property }, await readFile(path.join(data, 'ga4-key.json')));
  await loaded(['working', 'working']);
  await fetch(`${FAKE}/-/ga4?refuse=1`, { method: 'POST' }); await fetch(`${B}/projects/3/recon/connect/tracked-ga4/load`, { method: 'POST', redirect: 'manual' });
  await loaded(['working', 'needs_you']);
  await connect(1, 'orders', key, null, false);
  // The same without a key: a sign-in at Google that waits for a property, and the app that was installed from the shop,
  // connected to one project and asked about a customer.
  const jar = new Map();
  const visit = async (url, init = {}) => { // like a browser, until a page answers
    for (let i = 0; i < 10; i++) {
      const own = url.startsWith(B);
      const r = await fetch(url, { redirect: 'manual', ...init, headers: own ? { cookie: [...jar].map((x) => x.join('=')).join('; ') } : {} });
      if (own) for (const c of r.headers.getSetCookie()) jar.set(...c.split(';')[0].split(/=(.*)/s));
      if (r.status < 300 || r.status >= 400) { if (!r.ok) throw new Error(`${url}: ${r.status}`); return { url, text: await r.text() }; }
      url = new URL(r.headers.get('location'), url).href; init = {};
    }
    throw new Error(`${url} goes on for ever`);
  };
  const allow = async (at) => { const m = /href="([^"]*code=[^"]*)"/.exec(at.text); if (!m) throw new Error(`nothing to allow on ${at.url}`); return visit(new URL(m[1].replaceAll('&amp;', '&'), at.url).href); };
  await allow(await visit(`${B}/projects/2/recon/connect/tracked-ga4/google`, { method: 'POST' }));
  await api('/api/projects', { name: 'Installed shop', base_url, journeys, plan, timezone: 'Asia/Ho_Chi_Minh' });
  await allow(await visit(`${FAKE}/-/open?to=${B}`));
  const found = await visit(`${B}/shopify/link`, { method: 'POST', body: new URLSearchParams({ project: '4' }) });
  await visit(`${B}/projects/4/recon/connect/orders/confirm`, { method: 'POST', body: new URLSearchParams({ id: /name="id" value="(\d+)"/.exec(found.text)[1] }) });
  await visit(`${FAKE}/-/open?to=${B}`);
  const claim = `tagproof_shop=${jar.get('tagproof_shop')}`;
  const hook = await fetch(`${FAKE}/-/hook?to=${B}&topic=customers/data_request&orders=1,2`, { method: 'POST' });
  if (!hook.ok) throw new Error(`data request: ${hook.status}`);
  for (let i = 0; !(await visit(`${B}/projects/4/recon/connect/orders`)).text.includes('id="requests"'); i++) { if (i > 150) throw new Error('the data request is not on the page'); await new Promise((r) => setTimeout(r, 200)); }
  const stop = new URL(/^List-Unsubscribe: <(.+)>$/m.exec(mails[0])[1]).pathname;
  const share = new URL((await api('/api/audits/1')).share_url).pathname;
  // A second workspace, and people: an owner, a viewer, somebody who is invited and somebody who lost their password.
  await api('/api/workspaces', { name: 'North Studio' });
  const send = (at, fields, cookie = '') => fetch(B + at, { method: 'POST', body: new URLSearchParams(fields), headers: { cookie }, redirect: 'manual' });
  const linkIn = async (r, kind) => { const text = await r.text(); const m = new RegExp(`/${kind}/[\\w-]+`).exec(text); if (!m) throw new Error(`no link for ${kind}: ${r.status}`); return m[0]; };
  const invite = async (email, role) => linkIn(await send('/team/invite', { email, role }), 'invite');
  const join = async (email, role) => { const r = await send(await invite(email, role), { name: `The ${role}`, password: 'made up for this test' }); if (r.status !== 303) throw new Error(`joining: ${r.status}`); return /tagproof_session=[^;]+/.exec(r.headers.getSetCookie().join('\n'))[0]; };
  const owner = await join('owner@example.com', 'owner'), viewer = await join('viewer@example.com', 'viewer');
  await send('/team/tokens', { name: 'GitHub Actions', role: 'analyst' }, owner);
  // Somebody looks after a problem and an audit, and wrote down what they found.
  const [first] = (await api('/api/projects/1/incidents')).open;
  for (const [at, about] of [['/projects/1/problems', { problem: first.id }], ['/audits/1', {}]]) {
    for (const [what, fields] of [['assign', { ...about, user: '1' }], ['notes', { ...about, text: 'The theme was updated on Monday.\nAsk the shop which app writes to the cart.' }]]) {
      const r = await send(`${at}/${what}`, fields, owner);
      if (r.status !== 303) throw new Error(`${at}/${what}: ${r.status}`);
    }
  }
  await send('/audits/1/approve', { on: '1' }, owner);
  const invited = await invite('later@example.com', 'analyst'), again = await invite('viewer@example.com', 'viewer').catch(() => '/invite/used');
  const reset = await linkIn(await send('/server/workspaces/reset', { id: '2' }), 'reset');
  const cookies = { '/shopify/link': claim }; // of the pages that somebody with an account opens, or with a shop at hand
  const as = (cookie, name, ...at) => at.map((x) => { const u = `${x}${x.includes('?') ? '&' : '?'}as=${name}`; cookies[u] = cookie; return u; });
  const pages = ['/', '/start', '/about', '/server', '/audits', '/audits/2', '/audits/1/plan', '/projects/new', '/projects/1', '/projects/2', '/projects/1/settings', '/projects/1/recon', '/projects/2/recon', '/projects/2/recon/import/orders', '/projects/2/recon/connect/orders', '/projects/1/recon/connect/orders', '/projects/3/recon', '/projects/3/recon/connect/orders', '/projects/3/recon/connect/tracked-ga4', '/projects/1/recon/connect/tracked-ga4', '/projects/2/recon/connect/tracked-ga4?choose=1', '/projects/4/recon/connect/orders', '/shopify/link', '/shopify/link?none=1', '/shopify', '/oauth/google/back', '/privacy', '/projects/1/recon/import/tracked-ga4', imported, refused, '/projects/1/recon/import', '/recon-runs/1', '/recon-runs/1?group=ga4-missing', '/recon-runs/2', '/recon-runs/1/files/report.html', '/projects/1/upgrade', '/projects/1/baseline', '/projects/1/problems', '/problems', '/projects/1/messages', stop, '/scans/1', '/scans/1?tab=all', `/scans/${waiting}`, `/scans/${cancelled}`, '/audit', '/demo', '/demo/report', '/demo/monitoring', '/demo/orders', `${LOCKED}/login`, share, '/scans/1/files/report.html',
    '/projects/like', `/projects/like?like=1&site=http://127.0.0.1:${SHOP}`, '/projects/new?like=1&site=second.example', '/audits/1/plan?like=1', '/login', '/forgot', invited, again, reset, '/reset/used', '/team', '/account', '/server/workspaces', ...as(owner, 'owner', '/projects/1/problems', '/problems?who=me', '/audits/1', '/', '/team', '/account', '/projects/1'), ...as(viewer, 'viewer', '/', '/audits', '/audits/1', '/projects/1', '/scans/1', '/projects/1/recon', '/projects/1/settings', '/problems', '/projects/1/problems'), ...as(owner, 'owner', '/projects/1?view=client'), '/nope'];
  // 640 × 450 is what a window of 1280 × 900 becomes at 200% zoom.
  const views = [[1280, 900, 'light'], [1280, 900, 'dark'], [640, 450, 'light'], [360, 740, 'dark']];
  const only = process.env.ONLY && new RegExp(process.env.ONLY); // some pages only, while working on them
  for (const at of pages) {
    if (only && !only.test(at)) continue;
    const wrong = new Map();
    const add = (what, view) => wrong.set(what, [...(wrong.get(what) ?? []), view]);
    let wide;
    for (const [width, height, colorScheme] of views) {
      const view = `${width} ${colorScheme}`;
      const c = await browser.newContext({ viewport: { width, height }, colorScheme, reducedMotion: 'reduce' });
      if (cookies[at]) { const [name, value] = cookies[at].split('='); await c.addCookies([{ name, value, url: B }]); }
      const p = await c.newPage();
      await p.goto(new URL(at, B).href);
      // Fonts, pictures and what was folded move the page: nothing is measured before it is still.
      await p.evaluate(async () => {
        for (const d of document.querySelectorAll('details')) d.open = true;
        await document.fonts.ready;
        await Promise.all([...document.images].map((i) => { i.loading = 'eager'; return i.decode().catch(() => {}); }));
        await new Promise((ok) => requestAnimationFrame(() => requestAnimationFrame(ok)));
      });
      if (shots) await p.screenshot({ path: path.join(shots, `${at.replace(/^.*\/r\/\w+/, 'shared').replace(/^.*\/(stop|invite|reset)\/[\w-]+/, '$1').replace(/^http.*\//, '').replace(/file=\w+/, 'file').replace(/\W+/g, '-') || 'home'}-${width}-${colorScheme}.png`), fullPage: true });
      // How bad a problem is must be a word, not only a colour.
      for (const x of await p.evaluate(() => [...document.querySelectorAll('.fcard > summary')].filter((s) => !/\b(Error|Warning|Fix|Improve|Look)\b/.test(s.innerText)).map((s) => s.innerText))) add(`only a colour says how bad it is: ${x}`, view);
      const w = await p.evaluate(() => document.documentElement.scrollWidth);
      if (w > width) add(`${w - width} px too wide`, view);
      const now = await actions(p);
      if (!wide) wide = now; else for (const a of new Set(wide)) if (!now.includes(a)) add(`action lost: ${a}`, view);
      const f = await walk(p);
      for (const x of f.lost) add(`not reached with Tab: ${x}`, view);
      for (const x of f.faint) add(`focus not visible: ${x}`, view);
      for (const x of f.hidden) add(`focus outside the screen: ${x}`, view);
      // The rules run outside the page's own security policy.
      const session = await c.newCDPSession(p);
      const run = async (expression) => { const r = await session.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }); if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description); return r.result.value; };
      await run('window.scrollTo(0, 0);0'); // the menu of a small window stays on top and covers whatever the walk ended under
      await run(`${axe};0`);
      for (const v of await run(`axe.run(document, { runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] }).then((r) => r.violations.map((v) => ({ id: v.id, help: v.help, n: v.nodes.length, at: v.nodes.slice(0, 3).map((n) => n.target.join(' ') + ' ' + (n.any[0]?.message ?? '').slice(0, 130)) })))`)) add(`${v.id}: ${v.help} (${v.n}) ${v.at.join(' | ')}`, view);
      await c.close();
    }
    check(!wrong.size, `${at.replace(LOCKED, '').replace(/\/r\/\w+/, '/r/…').replace(/(stop|invite|reset)\/[\w-]+/, '$1/…')}${[...wrong].map(([w, v]) => `\n    ${w} [${v.join(', ')}]`).join('')}`);
  }
} finally {
  await browser.close();
  await gone(server); await gone(locked); await gone(fake); shop.kill(); post.close();
  await rm(data, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
}
if (problems.length) { console.log(`${problems.length} problems`); process.exit(1); }
