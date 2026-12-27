/**
 * Far more work at once than a server can do: every shop checked at the same moment, two of them on a site that never answers,
 * more audits than may wait, and the server killed in the middle. It must say how long it takes, keep answering, bring every
 * run to an end, leave no browser behind and then work as always. Real server, real browsers.
 *   node scripts/overload.mjs [server binary] [--shops 40] [--workers 2] [--out record.md]
 */
import { execFileSync, spawn } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';

const args = process.argv.slice(2), option = (name, or) => { const i = args.indexOf(`--${name}`); return i < 0 ? or : args.splice(i, 2)[1]; };
const many = Number(option('shops', 40)), workers = Number(option('workers', 2)), out = option('out');
const exe = path.resolve(args[0] ?? 'dist/tagproof-server'), PORT = 8100, SHOP = 4208, B = `http://127.0.0.1:${PORT}`, LIMIT = 60;
/** What the pages may take while all this goes on, from docs/performance.md. */
const PAGE_MS = 500;
const rows = [], problems = [];
const check = (ok, what, note = '') => { rows.push([ok, what, note]); if (!ok) problems.push(what); console.log(`${ok ? '✓' : '✗'} ${what}${note ? ` (${note})` : ''}`); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const up = async (url) => { for (let i = 0; i < 100; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await sleep(200); } throw new Error(`${url} did not start`); };
const gone = (p, how) => new Promise((r) => { if (p.exitCode !== null || p.signalCode !== null) r(); else { p.on('exit', r); p.kill(how); } });
const ask = (at, body, method = body === undefined ? 'GET' : 'POST') => fetch(B + at, { method, body: body === undefined ? undefined : JSON.stringify(body) });
const api = async (...a) => { const r = await ask(...a); if (!r.ok) throw new Error(`${a[0]}: ${r.status} ${await r.text()}`); return r.status === 204 ? null : r.json(); };
const middle = (list, q) => list.sort((a, b) => a - b)[Math.ceil(list.length * q / 100) - 1];
const seconds = (from) => `${((performance.now() - from) / 1000).toFixed(0)} s`;
/** The scanners and their browsers on this machine, by the command lines of all processes. */
const browsers = () => (process.platform === 'win32'
  ? execFileSync('powershell', ['-NoProfile', '-Command', 'Get-CimInstance Win32_Process | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" }'], { encoding: 'utf8', maxBuffer: 1 << 26 })
  : execFileSync('ps', ['-eo', 'pid,args'], { encoding: 'utf8', maxBuffer: 1 << 26 })).split('\n').map((l) => l.trim()).filter((l) => /ms-playwright|cli\.js["']? (run|audit)/.test(l) && !/powershell/i.test(l));

const before = new Set(browsers().map((l) => l.split(' ')[0]));
const data = await mkdtemp(path.join(os.tmpdir(), 'tp-overload-'));
const shop = spawn(process.execPath, ['demo-shop/server.mjs', '--fixed', '--port', String(SHOP)], { stdio: 'ignore' });
const mute = http.createServer(() => { /* takes the call and never answers */ }).listen(SHOP + 1, '127.0.0.1');
const start = async () => { const p = spawn(exe, ['-addr', `127.0.0.1:${PORT}`, '-cli', 'dist/cli.js', '-data', data, '-audit-allow-private', '-workers', String(workers), '-scan-timeout', `${LIMIT}s`], { env: { ...process.env, TAGPROOF_API_TOKEN: '' }, stdio: 'ignore' }); await up(`${B}/healthz`); return p; };
const journeys = `base_url: http://127.0.0.1:4208\ndevices: [desktop-chrome]\nsettle_ms: 600\nvendor_scripts: stub\njourneys:\n  - name: Home page\n    steps:\n      - { name: Open home page, goto: /, expect: [ga4.page_view] }\n`;
const plan = `name: One page\nconsent: { required: true, allow_ga4_cookieless_pings: true }\nevents:\n  - { id: ga4.page_view, destination: ga4, event: page_view }\n`;
let server, measuring = true;
try {
  await up(`http://127.0.0.1:${SHOP}/`);
  server = await start();
  const limits = await fetch(`${B}/server/workspaces/save`, { method: 'POST', body: new URLSearchParams({ id: '1', max_running: '0', max_waiting: '10' }), redirect: 'manual' });
  if (limits.status !== 303) throw new Error(`limits: ${limits.status}`);
  const shops = [];
  for (let i = 0; i < many; i++) {
    const silent = i === 1 || i === many - 2;
    shops.push({ silent, id: (await api('/api/projects', { name: `Shop ${i}${silent ? ' (silent)' : ''}`, base_url: `http://127.0.0.1:${SHOP + (silent ? 1 : 0)}`, journeys, plan })).id });
  }

  // ---- everything at once
  const t = performance.now();
  await Promise.all(shops.map(async (s) => { s.scan = (await api(`/api/projects/${s.id}/scans`, {})).scan.id; }));
  const again = await Promise.all(shops.slice(-5).map((s) => api(`/api/projects/${s.id}/scans`, {})));
  check(new Set(shops.map((s) => s.scan)).size === many && again.every((a, i) => a.scan.id === shops.at(i - 5).scan), `${many} checks started at the same moment all wait; pressing again starts none twice`, `taken in ${seconds(t)}`);
  const audits = []; let refused;
  for (let i = 0; i < 60 && !refused; i++) { const r = await ask('/api/audits', { url: `http://127.0.0.1:${SHOP}/?n=${i}` }); if (r.ok) audits.push((await r.json()).id); else refused = { status: r.status, text: (await r.json()).error }; }
  check(refused?.status === 429 && /Try again/.test(refused.text), 'more audits than may wait are refused with a reason', `${audits.length} taken, then ${refused?.status}: ${refused?.text}`);
  for (const id of audits.slice(1)) await api(`/api/audits/${id}`, undefined, 'DELETE');
  const page = await (await ask(`/scans/${Math.max(...shops.map((s) => s.scan))}`)).text(), told = /At most (\d+) scans come before this one, about (\d+) minutes?/.exec(page);
  check(!!told && Number(told[1]) >= many - 1 - 3 * workers, 'whoever waits reads how many come first and how long that takes', told?.[0]);

  // ---- meanwhile people look at pages
  const took = []; let down = false, wrong = 0;
  const reader = (async () => { for (let i = 0; measuring; i++) {
    const at = ['/', `/projects/${shops[i % many].id}`, `/scans/${shops[i % many].scan}`, '/server'][i % 4], from = performance.now();
    try { const r = await ask(at); await r.arrayBuffer(); if (!down) { took.push(performance.now() - from); if (r.status !== 200) wrong++; } } catch { if (!down) wrong++; }
    await sleep(250);
  } })();
  const state = async () => (await api('/api/health?days=1'));
  await sleep(20_000);

  // ---- and the server is killed
  down = true; await gone(server, 'SIGKILL');
  const back = performance.now(); server = await start(); down = false;
  const ready = seconds(back);
  let ended = 0, still = performance.now();
  for (;;) {
    const list = await Promise.all(shops.map(async (s) => { const x = await api(`/api/scans/${s.scan}`); return x.scan ?? x; }));
    const n = list.filter((s) => s.finished_at).length;
    if (n > ended) { ended = n; still = performance.now(); }
    if (n === many) { shops.forEach((s, i) => { s.end = list[i]; }); break; }
    if (performance.now() - still > 4 * LIMIT * 1000) break; // nothing ends any more
    await sleep(2000);
  }
  check(ended === many, 'every check came to an end, also over a killed server', `${ended} of ${many} in ${seconds(t)}, ready again after ${ready}`);
  const good = shops.filter((s) => !s.silent), silent = shops.filter((s) => s.silent);
  check(good.every((s) => s.end?.status === 'passed'), 'the shops that answer have their right result', `${good.filter((s) => s.end?.status === 'passed').length} of ${good.length} passed`);
  check(silent.every((s) => s.end && s.end.status !== 'passed'), 'the sites that never answer are not called right, and do not hold up the others', silent.map((s) => `${s.end?.status} after ${((new Date(s.end?.finished_at) - new Date(s.end?.started_at)) / 1000).toFixed(0)} s`).join('; '));
  for (let i = 0; i < 300 && !(await api(`/api/audits/${audits[0]}`)).finished_at; i++) await sleep(1000);
  const audit = await api(`/api/audits/${audits[0]}`);
  check(audit.status === 'done', 'the audit in between has its report', audit.status);
  measuring = false; await reader;
  const p95 = middle(took, 95);
  check(!wrong && p95 <= PAGE_MS, `pages answer meanwhile, 95 of 100 within ${PAGE_MS} ms`, `${took.length} pages, p50 ${middle(took, 50).toFixed(0)} p95 ${p95.toFixed(0)} most ${took.at(-1).toFixed(0)} ms, ${wrong} wrong`);

  // ---- afterwards
  const h = await state();
  check(!(h.running ?? []).length && !(h.waiting ?? []).some((w) => w.n), 'nothing runs and nothing waits any more', JSON.stringify([h.running, h.waiting]));
  await sleep(3000);
  const rest = browsers().filter((l) => !before.has(l.split(' ')[0]));
  check(!rest.length, 'no scanner and no browser is left', rest.length ? rest.map((l) => l.slice(0, 120)).join('; ') : 'by the command lines of all processes');
  const now = performance.now(), one = (await api(`/api/projects/${shops[0].id}/scans`, {})).scan.id;
  let first; for (let i = 0; i < LIMIT; i++) { const x = await api(`/api/scans/${one}`), s = x.scan ?? x; if (s.started_at && !first) first = new Date(s.started_at) - new Date(s.queued_at); if (s.finished_at) { check(s.status === 'passed' && first < 5000, 'the next check begins at once and is right', `began after ${(first / 1000).toFixed(1)} s, done after ${seconds(now)}`); break; } await sleep(1000); }
  if (first === undefined) check(false, 'the next check begins at once and is right', 'it did not begin');
} catch (e) {
  check(false, `it stopped: ${e.message}`); console.log(e.stack);
} finally {
  measuring = false;
  if (server) await gone(server);
  await gone(shop); mute.closeAllConnections(); mute.close();
  await rm(data, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
}
if (out) await writeFile(out, `| | what | |\n|---|---|---|\n${rows.map(([ok, w, n]) => `| ${ok ? '✓' : '✗'} | ${w} | ${String(n).replaceAll('|', '/')} |`).join('\n')}\n`);
if (problems.length) { console.log(`${problems.length} problems`); process.exit(1); }
