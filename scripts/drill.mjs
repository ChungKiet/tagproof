/**
 * A drill for whoever runs a server: two clients on it, one of them greedy; the server killed in the middle of a scan; a
 * shop and a data source that do not answer; a backup while it works, brought back on a new server with nothing of the old
 * one but the file and the key; data deleted; and the service ended for one client. Real server, real browsers, a demo shop
 * and a simulated Shopify and GA4 (needs Go).
 *   node scripts/drill.mjs [server binary] [file for the results]
 */
import { execFileSync, spawn } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const [bin = 'dist/tagproof-server', report] = process.argv.slice(2);
const PORT = 8092, SHOP = 4192, exe = path.resolve(bin);
const TOKEN = `drill-${randomBytes(12).toString('hex')}`, KEY = randomBytes(32).toString('base64');
const root = await mkdtemp(path.join(os.tmpdir(), 'tp-drill-'));
const FAKE = `http://127.0.0.1:${SHOP + 1}`;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const up = async (url) => { for (let i = 0; i < 100; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await sleep(200); } throw new Error(`${url} did not start`); };
const gone = (p, how) => new Promise((r) => { if (p.exitCode !== null || p.signalCode !== null) r(); else { p.on('exit', r); p.kill(how); } });
const rows = [], problems = [], children = new Set();
const check = (ok, what, note = '') => { rows.push([ok, what, note]); if (!ok) problems.push(what); console.log(`${ok ? '✓' : '✗'} ${what}${note ? ` (${note})` : ''}`); };
const seconds = (from) => `${((performance.now() - from) / 1000).toFixed(1)} s`;

/** A server on a data directory of its own. */
class Server {
  constructor(name, port, key = KEY) { this.data = path.join(root, name); this.port = port; this.at = `http://127.0.0.1:${port}`; this.key = key; this.said = ''; }
  async start() {
    this.p = spawn(exe, ['-addr', `127.0.0.1:${this.port}`, '-cli', 'dist/cli.js', '-data', this.data, '-audit-allow-private', '-recon-allow-private', '-public-url', 'https://tagproof.example', '-workers', '2', '-audit-workers', '2'],
      { env: { ...process.env, TAGPROOF_API_TOKEN: TOKEN, TAGPROOF_SECRET_KEY: this.key, TAGPROOF_TEST_SHOPIFY: FAKE, TAGPROOF_TEST_GOOGLE: FAKE }, stdio: ['ignore', 'pipe', 'pipe'] });
    children.add(this.p);
    for (const s of [this.p.stdout, this.p.stderr]) s.on('data', (d) => { this.said += d; });
    await up(`${this.at}/healthz`);
  }
  ask(at, { ws = 1, method = 'GET', body, token = TOKEN } = {}) {
    return fetch(this.at + at, { method, body: body === undefined || typeof body === 'string' ? body : JSON.stringify(body), headers: { authorization: `Bearer ${token}`, ...(token === TOKEN && ws ? { 'x-tagproof-workspace': String(ws) } : {}) } });
  }
  async api(at, ws = 1, body, method = body === undefined ? 'GET' : 'POST') {
    const r = await this.ask(at, { ws, method, body });
    if (!r.ok) throw new Error(`${method} ${at}: ${r.status} ${await r.text()}`);
    return r.status === 204 ? null : r.json();
  }
  /** Sends a form of a page, as whoever holds the token of the server. */
  form(at, ws, fields) {
    return fetch(this.at + at, { method: 'POST', body: fields instanceof FormData ? fields : new URLSearchParams(fields), redirect: 'manual', headers: { authorization: `Basic ${Buffer.from(`:${TOKEN}`).toString('base64')}`, cookie: `tagproof_workspace=${ws}` } });
  }
  async until(what, ask, ok, tries = 300) {
    for (let i = 0; i < tries; i++) { const x = await ask(); if (ok(x)) return x; await sleep(1000); }
    throw new Error(`${what} did not happen`);
  }
  finished(kind, id, ws) { return this.until(`the end of ${kind} ${id}`, () => this.api(`/api/${kind}/${id}`, ws), (x) => (x.finished_at ?? x.scan?.finished_at)); }
}

/** What a server answers about the things of a workspace, and every file it hands out, as address → hash. */
async function answers(server, ws, skip = []) {
  const out = new Map();
  const take = async (at) => { const r = await server.ask(at, { ws }); const b = Buffer.from(await r.arrayBuffer()); out.set(at, `${r.status} ${createHash('sha256').update(b).digest('hex')}`); return r.ok && /json/.test(r.headers.get('content-type') ?? '') ? JSON.parse(b) : null; };
  const { projects = [] } = { projects: await server.api('/api/projects', ws) };
  for (const p of projects.filter((x) => !skip.includes(x.id))) {
    for (const what of ['', '/scans', '/incidents', '/trend', '/baseline', '/plan-versions', '/recon', '/messages']) await take(`/api/projects/${p.id}${what}`);
    for (const s of await server.api(`/api/projects/${p.id}/scans`, ws)) {
      await take(`/api/scans/${s.id}`);
      const dir = await fetch(`${server.at}/scans/${s.id}/files/report.html`, { headers: { authorization: `Basic ${Buffer.from(`:${TOKEN}`).toString('base64')}` } });
      out.set(`/scans/${s.id}/files/report.html`, `${dir.status} ${createHash('sha256').update(Buffer.from(await dir.arrayBuffer())).digest('hex')}`);
    }
    for (const r of await server.api(`/api/projects/${p.id}/recon/runs`, ws)) await take(`/api/recon-runs/${r.id}`);
  }
  for (const a of await server.api('/api/audits', ws)) {
    const full = await take(`/api/audits/${a.id}`);
    for (const f of full.files ?? []) await take(`/api/audits/${a.id}/files/${f}`);
  }
  return out;
}
const differs = (a, b) => [...a].filter(([at, x]) => b.get(at) !== x).map(([at]) => at);

/** The files below a directory that hold one of these texts. */
async function holding(dir, texts, skip = /(^|[\\/])backups[\\/]/) {
  const found = [];
  for (const e of await readdir(dir, { recursive: true, withFileTypes: true })) {
    const f = path.join(e.parentPath ?? e.path, e.name);
    if (!e.isFile() || skip.test(path.relative(dir, f))) continue;
    const b = await readFile(f);
    for (const t of texts) if (b.includes(t)) found.push(`${path.relative(dir, f)}: ${t}`);
  }
  return found;
}

const demo = (args) => { const p = spawn(process.execPath, ['demo-shop/server.mjs', ...args, '--port', String(SHOP)], { stdio: 'ignore' }); children.add(p); return p; };
let shop = demo([]);
const simulated = path.join(root, process.platform === 'win32' ? 'fakeapi.exe' : 'fakeapi');
execFileSync('go', ['build', '-o', simulated, './internal/pull/fakeapi/run'], { cwd: 'server', stdio: 'inherit' });
const fake = spawn(simulated, ['-addr', `127.0.0.1:${SHOP + 1}`, '-keys', root], { stdio: 'ignore' }); children.add(fake);
const a = new Server('old', PORT), SITE = `http://127.0.0.1:${SHOP}`;

try {
  await up(`${SITE}/`); await a.start();

  // ---- two clients, one of them greedy
  const ACME = (await a.api('/api/workspaces', 0, { name: 'Acme drill' })).id;
  let r = await a.form('/server/workspaces/save', 1, { id: String(ACME), max_running: '1', max_waiting: '2' });
  if (r.status !== 303) throw new Error(`limits: ${r.status}`);
  const codes = [];
  for (let i = 0; i < 5; i++) codes.push((await a.ask('/api/audits', { ws: ACME, method: 'POST', body: { url: `${SITE}/?ask=${i}` } })).status);
  const over = await a.ask('/api/audits', { ws: ACME, method: 'POST', body: { url: `${SITE}/?ask=9` } });
  check(codes.filter((c) => c === 202).length <= 3 && over.status === 429, 'a client who asks for more than its limit is told so', `answers ${codes.join(', ')}, ${over.status}: ${(await over.json()).error}`);
  const mine = await a.api('/api/audits', 1, { url: SITE });
  await a.until('the start of the audit of the other client', () => a.api(`/api/audits/${mine.id}`, 1), (x) => x.status !== 'queued');
  const theirs = await a.api('/api/audits', ACME);
  check(theirs.filter((x) => x.status === 'running').length <= 1 && theirs.some((x) => x.status === 'queued'), 'and the other client does not wait behind it', `${theirs.filter((x) => x.status === 'queued').length} audits of the first still wait`);
  await a.finished('audits', mine.id, 1);
  const first = theirs.map((x) => x.id).sort((x, y) => x - y);
  for (const id of first) await a.finished('audits', id, ACME);

  // ---- something of every kind for both
  const shops = {};
  for (const [ws, audit, mark] of [[1, mine.id, 'NORTHMARK'], [ACME, first[0], 'ACMEMARK']]) {
    const p = await a.api(`/api/audits/${audit}/monitor`, ws, { approved: true });
    const id = shops[ws] = p.id ?? p.project?.id;
    await a.until('the first scan', () => a.api(`/api/projects/${id}/scans`, ws), (s) => s.length && s.every((x) => x.finished_at));
    const day = new Date(Date.now() - 86_400_000).toISOString().slice(0, 10);
    for (const slot of ['orders', 'tracked-ga4']) {
      const put = await a.ask(`/api/projects/${id}/recon/files/${slot}`, { ws, method: 'PUT', body: `order_id,created_at,total,currency\n${mark}-1,${day}T10:00:00Z,10,USD\n${slot === 'orders' ? `${mark}-2,${day}T11:00:00Z,20,USD\n` : ''}` });
      if (!put.ok) throw new Error(await put.text());
    }
    const run = await a.api(`/api/projects/${id}/recon/runs`, ws, {});
    await a.until('the comparison', () => a.api(`/api/projects/${id}/recon/runs`, ws), (x) => x.length && x.every((y) => y.status === 'done' || y.status === 'error'));
    const open = (await a.api(`/api/projects/${id}/incidents`, ws)).open[0];
    await a.api(`/api/projects/${id}/incidents/${open.id}/notes`, ws, { text: `${mark} note` });
    void run;
  }
  const north = shops[1], acme = shops[ACME];

  // ---- a source that says no, and comes back
  const full = await a.api(`/api/projects/${north}`, 1);
  const linked = await a.api('/api/projects', 1, { name: 'Connected shop', base_url: full.base_url, journeys: full.journeys, plan: full.plan });
  const { property, ...key } = JSON.parse(await readFile(path.join(root, 'shopify.json'), 'utf8'));
  const connect = async (slot, fields, file) => {
    const at = `/projects/${linked.id}/recon/connect/${slot}`, f = new FormData();
    for (const [k, v] of Object.entries(fields)) f.set(k, v);
    if (file) f.set('key', new Blob([file]), 'key.json');
    if ((r = await a.form(at, 1, f)).status !== 303) throw new Error(`${at}: ${r.status}`);
    const page = await (await fetch(a.at + at, { headers: { authorization: `Basic ${Buffer.from(`:${TOKEN}`).toString('base64')}` } })).text();
    if ((r = await a.form(`${at}/confirm`, 1, { id: /name="id" value="(\d+)"/.exec(page)[1] })).status !== 303) throw new Error(`${at}/confirm: ${r.status}`);
  };
  const states = async (s = a) => ((await s.api(`/api/projects/${linked.id}/recon`, 1)).connections ?? []).map((c) => c.state).join(', ');
  await connect('orders', key); await connect('tracked-ga4', { account: property }, await readFile(path.join(root, 'ga4-key.json')));
  await a.until('both sources', () => states(), (s) => s === 'working, working', 60);
  await fetch(`${FAKE}/-/ga4?refuse=1`, { method: 'POST' });
  await a.form(`/projects/${linked.id}/recon/connect/tracked-ga4/load`, 1, {});
  const refused = await a.until('a refused source', () => states(), (s) => s === 'working, needs_you', 60);
  const says = ((await a.api(`/api/projects/${linked.id}/recon`, 1)).connections ?? [])[1];
  check(refused !== '' && !!says.message, 'a source that takes the access back is named, and the other one goes on', says.message);
  await fetch(`${FAKE}/-/ga4?refuse=0`, { method: 'POST' });
  await a.form(`/projects/${linked.id}/recon/connect/tracked-ga4/load`, 1, {});
  await a.until('the source again', () => states(), (s) => s === 'working, working', 60);
  check(true, 'and it works again when the access is back');

  // ---- a shop that is down
  const before = (await a.api(`/api/projects/${north}/incidents`, 1)).open.length;
  await gone(shop);
  let scan = (await a.api(`/api/projects/${north}/scans`, 1, {})).scan.id;
  let t = performance.now();
  await a.finished('scans', scan, 1);
  let now = await a.api(`/api/projects/${north}/incidents`, 1);
  check(now.open.length >= before && !now.ended.some((x) => x.end_scan === scan), 'a shop that does not answer counts as not checked: no problem is called fixed', `${before} open before, ${now.open.length} after, ${seconds(t)}`);
  shop = demo([]); await up(`${SITE}/`);

  // ---- the server is killed in the middle of a scan
  scan = (await a.api(`/api/projects/${north}/scans`, 1, {})).scan.id;
  await a.until('the start of the scan', () => a.api(`/api/scans/${scan}`, 1), (x) => (x.status ?? x.scan?.status) === 'running', 60);
  await sleep(4000);
  await gone(a.p, 'SIGKILL');
  t = performance.now();
  await a.start();
  const back = seconds(t);
  const again = await a.finished('scans', scan, 1);
  const status = again.status ?? again.scan?.status;
  const stuck = (await Promise.all([1, ACME].map(async (ws) => (await Promise.all((await a.api('/api/projects', ws)).map((p) => a.api(`/api/projects/${p.id}/scans`, ws)))).flat()))).flat().filter((s) => !s.finished_at);
  check(['passed', 'failed', 'done'].includes(status) && !stuck.length, 'the server killed during a scan: the scan is done after the start, nothing hangs', `answers again after ${back}, the scan has its result after ${seconds(t)}, result ${status}`);

  // ---- a backup while it works, brought back somewhere else
  const busy = await a.api('/api/projects', 1, { name: 'Busy shop', base_url: full.base_url, journeys: full.journeys, plan: full.plan });
  const running = (await a.api(`/api/projects/${busy.id}/scans`, 1, {})).scan.id;
  await a.until('the start of the scan', () => a.api(`/api/scans/${running}`, 1), (x) => (x.status ?? x.scan?.status) === 'running', 60);
  const file = path.join(root, 'backup.tar.gz');
  t = performance.now();
  execFileSync(exe, ['backup', '-data', a.data, file], { encoding: 'utf8' });
  const made = seconds(t);
  const was = [await answers(a, 1, [busy.id]), await answers(a, ACME)];
  t = performance.now();
  const said = execFileSync(exe, ['check-backup', file], { encoding: 'utf8' }).trim().split('\n').pop();
  const checked = seconds(t);
  const b = new Server('new', PORT + 1);
  t = performance.now();
  execFileSync(exe, ['restore', '-data', b.data, file], { encoding: 'utf8' });
  const restored = seconds(t);
  await b.start();
  const ready = seconds(t);
  const is = [await answers(b, 1, [busy.id]), await answers(b, ACME)];
  const wrong = [...differs(was[0], is[0]), ...differs(was[1], is[1])];
  check(!wrong.length && was[0].size > 20 && was[1].size > 20, 'the restored server gives the same answers and files for both clients', wrong.length ? `different: ${wrong.slice(0, 8).join(', ')}` : `${was[0].size + was[1].size} compared; ${(await readFile(file)).length >> 10} KB; backup ${made}, check ${checked}, restore ${restored}, ready ${ready}; ${said}`);
  await b.finished('scans', running, 1);
  check(true, 'what ran during the backup is done on the restored server');
  await b.form(`/projects/${linked.id}/recon/connect/orders/load`, 1, {});
  await sleep(3000);
  check(await b.until('the sources', () => states(b), (s) => s === 'working, working', 60) !== '', 'the stored keys open there with the key kept apart');
  await gone(b.p);
  const c = new Server('nokey', PORT + 2, randomBytes(32).toString('base64'));
  execFileSync(exe, ['restore', '-data', c.data, file]);
  let started = true;
  await Promise.race([c.start(), new Promise((_, no) => c.p?.on('exit', no))]).catch(() => { started = false; });
  if (started) await c.form(`/projects/${linked.id}/recon/connect/orders/load`, 1, {});
  await sleep(3000);
  const without = started ? await states(c) : 'the server refuses to start';
  check(!/^working/.test(without), 'with another key they do not, and that is said', without);
  await gone(c.p);
  let refusal = '';
  try { execFileSync(exe, ['restore', '-data', b.data, file], { stdio: 'pipe' }); } catch (e) { refusal = String(e.stderr).trim().split('\n').pop(); }
  check(refusal !== '', 'a restore over existing data is refused', refusal.replaceAll(root, '…'));

  // ---- deletion, and the end of the service for one client
  await a.finished('scans', running, 1);
  const kept = await answers(a, 1);
  const token = (await a.form('/team/tokens', ACME, { name: 'drill', role: 'owner' }).then((x) => x.text()).then((x) => /value="(tp_[^"]+|[A-Za-z0-9_-]{20,})" aria-label/.exec(x)))?.[1];
  const works = token ? (await a.ask('/api/projects', { token })).status : 0;
  check((await holding(a.data, ['ACMEMARK'])).length > 0, 'before: files and database hold the orders of the client');
  const share = (await a.api(`/api/audits/${first[0]}/share`, ACME, { shared: true }, 'PUT')).share_url;
  t = performance.now();
  r = await a.form('/server/workspaces/delete', 1, { id: String(ACME), name: 'Acme drill' });
  const took = seconds(t);
  await sleep(1500);
  const left = await holding(a.data, ['ACMEMARK']);
  const folders = [`reports`, `audits`].flatMap((d) => (d === 'audits' ? first : []).map((id) => path.join(a.data, d, String(id)))).filter((d) => existsSync(d));
  const after = [(await a.ask(`/api/projects/${acme}`, { ws: 1 })).status, works === 200 ? (await a.ask('/api/projects', { token })).status : 'no token', (await fetch(a.at + new URL(share).pathname)).status];
  check(r.status === 303 && !left.length && !folders.length, 'the service ended for one client: none of its orders, notes or reports is on the disk', left.length ? left.slice(0, 5).join('; ') : `in ${took}`);
  check(after[0] === 404 && after[1] === 401 && after[2] >= 404, 'its project, API token and share link stopped', after.join(', '));
  const changed = differs(kept, await answers(a, 1));
  check(!changed.length, 'and the other client has everything as before', changed.length ? changed.slice(0, 5).join(', ') : `${kept.size} answers and files compared`);
  await a.api(`/api/projects/${north}?audits=1`, 1, undefined, 'DELETE');
  await sleep(1500);
  const rest = await holding(a.data, ['NORTHMARK']);
  check(!rest.length, 'a deleted project leaves none of its orders and notes on the disk', rest.slice(0, 5).join('; '));

  // ---- the logs
  const secrets = { 'the token of the server': TOKEN, 'the key': KEY, 'a share link': new URL(share).pathname.split('/')[2], 'an API token': token, 'the secret of the shop': key.client_secret ?? key.secret, 'an order': 'MARK-1' };
  const told = Object.entries(secrets).filter(([, v]) => v && (a.said + b.said + c.said).includes(v)).map(([k]) => k);
  check(!told.length && !!token, 'the log of the servers holds no secret and no order', told.join(', ') || `${(a.said + b.said + c.said).split('\n').length} lines read`);
} catch (e) {
  check(false, `the drill stopped: ${e.message.split('\n')[0]}`); console.log(e.stack); console.log(a.said.split('\n').slice(-15).join('\n'));
} finally {
  for (const p of children) await gone(p);
  await rm(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
}
if (report) await writeFile(report, `| | what | |\n|---|---|---|\n${rows.map(([ok, w, n]) => `| ${ok ? '✓' : '✗'} | ${w} | ${n} |`).join('\n')}\n`);
if (problems.length) { console.log(`${problems.length} problems`); process.exit(1); }
