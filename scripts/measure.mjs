/**
 * How fast is the service, what does it take, and does it still find the same? The same four demo shops, checked and audited
 * again and again by a real server with real browsers, with one worker and with more. Run it before and after a change:
 *   node scripts/measure.mjs [server binary] [--workers 1,2,4] [--rounds 3] [--audits 4] [--out now.json] [--against before.json]
 *                            [--price 20]   what the machine costs in a month, to say what a check costs
 * Use --rounds 0 for an audit-only run on the same four shops.
 * It fails if a run did not come to a result, if two runs of one shop found different things, or if --against found others.
 */
import { execFileSync, spawn } from 'node:child_process';
import { mkdtemp, readFile, readdir, rm, stat, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const args = process.argv.slice(2), option = (name, or) => { const i = args.indexOf(`--${name}`); return i < 0 ? or : args.splice(i, 2)[1]; };
const counts = option('workers', '1,2,4').split(',').map(Number), rounds = Number(option('rounds', 3)), audits = Number(option('audits', 4));
const out = option('out'), against = option('against'), price = Number(option('price', 0));
const exe = path.resolve(args[0] ?? 'dist/tagproof-server');
const PORT = 8096, SHOP = 4196, B = `http://127.0.0.1:${PORT}`;
const SHOPS = [['broken'], ['fixed', '--fixed'], ['gtm-broken', '--gtm', 'broken'], ['gtm-fixed', '--gtm', 'fixed']];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const up = async (url) => { for (let i = 0; i < 100; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await sleep(200); } throw new Error(`${url} did not start`); };
const gone = (p) => new Promise((r) => { if (p.exitCode !== null || p.signalCode !== null) r(); else { p.on('exit', r); p.kill(); } });
const api = async (at, body) => { const r = await fetch(B + at, body === undefined ? {} : { method: 'POST', body: JSON.stringify(body) }); if (!r.ok) throw new Error(`${at}: ${r.status} ${await r.text()}`); return r.json(); };
const problems = [], check = (ok, what) => { if (!ok) problems.push(what); console.log(`${ok ? '✓' : '✗'} ${what}`); };
const middle = (list, q = 50) => list.sort((a, b) => a - b)[Math.ceil(list.length * q / 100) - 1];
const size = async (dir) => { let n = 0; for (const e of await readdir(dir, { recursive: true, withFileTypes: true }).catch(() => [])) if (e.isFile()) n += (await stat(path.join(e.parentPath ?? e.path, e.name))).size; return n; };
/** The most memory a process ever held, in bytes. The runs are measured by the server itself, with their browsers. */
const peak = async (pid) => process.platform === 'win32'
  ? Number(execFileSync('powershell', ['-NoProfile', '-Command', `(Get-Process -Id ${pid}).PeakWorkingSet64`]))
  : Number(/VmHWM:\s+(\d+)/.exec(await readFile(`/proc/${pid}/status`, 'utf8'))?.[1] ?? 0) * 1024;

const shops = SHOPS.map(([, ...how], i) => spawn(process.execPath, ['demo-shop/server.mjs', ...how, '--port', String(SHOP + i)], { stdio: 'ignore' }));
const journeys = await readFile('examples/demo-shop/journeys.yaml', 'utf8'), plan = await readFile('examples/demo-shop/tracking-plan.yaml', 'utf8');
const result = { at: new Date().toISOString(), machine: `${os.cpus()[0].model.trim()}, ${os.cpus().length} threads, ${Math.round(os.totalmem() / 2 ** 30)} GB, ${os.platform()} ${os.release()}`, rounds, runs: [], found: {} };
/** What a run found, without what differs each time (numbers of orders, ids, times). */
const note = (what, found) => { found.findings = found.findings.map((f) => f.replace(/ORD-\d+/g, 'ORD')).sort(); const s = JSON.stringify(found); (result.found[what] ??= {})[s] = (result.found[what][s] ?? 0) + 1; };

try {
  for (let i = 0; i < shops.length; i++) await up(`http://127.0.0.1:${SHOP + i}/`);
  for (const workers of counts) {
    const data = await mkdtemp(path.join(os.tmpdir(), 'tp-measure-'));
    const server = spawn(exe, ['-addr', `127.0.0.1:${PORT}`, '-cli', 'dist/cli.js', '-data', data, '-audit-allow-private', '-workers', String(workers), '-audit-workers', String(workers)], { env: { ...process.env, TAGPROOF_API_TOKEN: '' }, stdio: 'ignore' });
    try {
      await up(`${B}/healthz`);
      let measuring = true; const pages = [];
      const reader = (async () => { while (measuring) { const t = performance.now(); const r = await fetch(`${B}/`); await r.arrayBuffer(); if (r.status !== 200) problems.push(`the list of projects answered ${r.status}`); pages.push(performance.now() - t); await sleep(500); } })();
      // Every shop twice, so that there is always something that waits.
      const projects = [];
      for (let i = 0; i < SHOPS.length * 2; i++) projects.push((await api('/api/projects', { name: `${SHOPS[i % SHOPS.length][0]} ${i}`, base_url: `http://127.0.0.1:${SHOP + i % SHOPS.length}`, journeys, plan })).id);
      const line = async (kind, start, finished) => {
        const t = performance.now(), ids = await start();
        while (!(await finished(ids))) await sleep(1000);
        const wall = (performance.now() - t) / 1000, k = (await api('/api/health?days=1')).runs.find((x) => x.kind === kind);
        return { kind, workers, n: ids.length, done: k.done, wall, hour: ids.length / wall * 3600, wait: k.wait, took: k.took, cpu: k.cpu, memory: k.memory_max_bytes, ends: k.ends };
      };
      if (rounds > 0) {
        const scans = [];
        let scan;
        for (let r = 0, t = performance.now(); r < rounds; r++) {
          scan = await line('scan', async () => { const ids = []; for (const p of projects) ids.push((await api(`/api/projects/${p}/scans`, {})).scan.id); return ids; },
            async (ids) => (await Promise.all(ids.map((id) => api(`/api/scans/${id}`)))).every((s) => (s.scan ?? s).finished_at));
          scans.push(...projects);
          scan.wall = (performance.now() - t) / 1000;
        }
        scan.n = scans.length; scan.hour = scan.n / scan.wall * 3600;
        for (const [i, p] of projects.entries()) for (const s of await api(`/api/projects/${p}/scans`)) {
          const d = await api(`/api/scans/${s.id}`);
          note(`check of ${SHOPS[i % SHOPS.length][0]}`, { status: s.status, runs: (d.scan ?? d).runs, findings: (d.issues ?? d.findings ?? []).map((f) => [f.severity, f.rule, f.journey, f.device, f.message.replace(/127\.0\.0\.1:\d+/g, 'shop')].join(' | ')).sort() });
        }
        scan.disk = await size(path.join(data, 'reports')) / scan.n;
        result.runs.push(scan);
      }
      if (audits) {
        const audit = await line('audit', async () => { const ids = []; for (let i = 0; i < audits; i++) ids.push((await api('/api/audits', { url: `http://127.0.0.1:${SHOP + i % SHOPS.length}/` })).id); return ids; },
          async (ids) => (await Promise.all(ids.map((id) => api(`/api/audits/${id}`)))).every((a) => a.finished_at));
        for (const [i, a] of (await api('/api/audits')).sort((x, y) => x.id - y.id).entries()) {
          const d = await api(`/api/audits/${a.id}`);
          note(`audit of ${SHOPS[i % SHOPS.length][0]}`, { status: a.status, areas: (d.areas ?? []).map((x) => `${x.area}: ${x.status}`), findings: (d.findings ?? []).map((f) => `${f.severity} | ${f.title}`.replace(/127\.0\.0\.1:\d+/g, 'shop')).sort() });
        }
        audit.disk = await size(path.join(data, 'audits')) / audits;
        result.runs.push(audit);
      }
      measuring = false; await reader;
      const own = { kind: 'server', workers, pages: { n: pages.length, p50: middle(pages), p95: middle(pages, 95) }, memory: await peak(server.pid) };
      result.runs.push(own);
      for (const x of result.runs.filter((y) => y.workers === workers && y.kind !== 'server')) {
        console.log(`${workers} at a time, ${x.kind}: ${x.n} in ${x.wall.toFixed(0)} s (${x.hour.toFixed(0)} an hour), took p50 ${x.took.median_seconds.toFixed(1)} p95 ${x.took.p95_seconds.toFixed(1)} s, waited p50 ${x.wait.median_seconds.toFixed(0)} p95 ${x.wait.p95_seconds.toFixed(0)} s, `
          + `CPU ${x.cpu.median_seconds.toFixed(1)} s, at most ${(x.memory / 2 ** 20).toFixed(0)} MB each, ${(x.disk / 2 ** 20).toFixed(1)} MB on disk${price ? `, ${(price / 730 / x.hour * 1000).toFixed(2)} for 1000 at full load` : ''}`);
        check(x.done === x.n, `${workers} at a time: every ${x.kind} came to a result (${x.done} of ${x.n}${x.done === x.n ? '' : `, ${JSON.stringify(x.ends)}`})`);
      }
      console.log(`${workers} at a time, list of projects meanwhile: p50 ${own.pages.p50.toFixed(0)} p95 ${own.pages.p95.toFixed(0)} ms; the server itself held at most ${(own.memory / 2 ** 20).toFixed(0)} MB`);
    } finally {
      await gone(server);
      await rm(data, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
    }
  }
  for (const [what, seen] of Object.entries(result.found)) check(Object.keys(seen).length === 1, `every ${what} found the same (${JSON.parse(Object.keys(seen)[0]).findings.length} findings)`);
  if (against) {
    const was = JSON.parse(await readFile(against, 'utf8'));
    for (const [what, seen] of Object.entries(was.found)) check(JSON.stringify(Object.keys(seen).sort()) === JSON.stringify(Object.keys(result.found[what] ?? {}).sort()), `${what}: the same as before`);
    for (const x of was.runs.filter((y) => y.took)) {
      const now = result.runs.find((y) => y.kind === x.kind && y.workers === x.workers); if (!now) continue;
      const by = (a, b) => `${a.toFixed(1)} → ${b.toFixed(1)} (${b < a ? '' : '+'}${((b / a - 1) * 100).toFixed(0)}%)`;
      console.log(`${x.workers} at a time, ${x.kind}: p50 ${by(x.took.median_seconds, now.took.median_seconds)} s, p95 ${by(x.took.p95_seconds, now.took.p95_seconds)} s, CPU ${by(x.cpu.median_seconds, now.cpu.median_seconds)} s, an hour ${by(x.hour, now.hour)}, memory ${by(x.memory / 2 ** 20, now.memory / 2 ** 20)} MB`);
    }
  }
  if (out) await writeFile(out, JSON.stringify(result, null, 1));
} finally {
  for (const s of shops) await gone(s);
}
if (problems.length) { console.log(`${problems.length} problems`); process.exit(1); }
