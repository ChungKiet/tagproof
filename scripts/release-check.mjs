/**
 * Can this commit be released? It is taken out of git as anybody would get it, installed and built from nothing, and packed and
 * installed as the npm package. Then earlier versions, built the same way, fill a data directory each; the new version starts
 * on it, answers the same about everything that was there, and goes on working; and the earlier version comes back with the
 * copy the upgrade left. Needs Go, git and the network.
 *   node scripts/release-check.mjs [--ref HEAD] [--from 57be405,ae1167a] [--keep] [--out record.md]
 */
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFile, mkdir, mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const args = process.argv.slice(2), option = (name, or) => { const i = args.indexOf(`--${name}`); return i < 0 ? or : args[i + 1]; };
const sha = execFileSync('git', ['rev-parse', option('ref', 'HEAD')], { encoding: 'utf8' }).trim();
const earlier = option('from', '57be405,ae1167a').split(',');
const root = await mkdtemp(path.join(os.tmpdir(), 'tp-release-'));
const PORT = 8098, SHOP = 4204, B = `http://127.0.0.1:${PORT}`, win = process.platform === 'win32', exe = win ? '.exe' : '';
const rows = [], problems = [], children = new Set();
const check = (ok, what, note = '') => { rows.push([ok, what, note]); if (!ok) problems.push(what); console.log(`${ok ? '✓' : '✗'} ${what}${note ? ` (${note})` : ''}`); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const run = (cmd, a, cwd) => execFileSync(cmd, a, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], shell: win && cmd === 'npm', maxBuffer: 1 << 28 });
const up = async (url) => { for (let i = 0; i < 150; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await sleep(200); } throw new Error(`${url} did not start`); };
const gone = (p) => new Promise((r) => { if (p.exitCode !== null || p.signalCode !== null) r(); else { p.on('exit', r); p.kill(); } });
const start = (cmd, a, cwd) => { const p = spawn(cmd, a, { cwd, stdio: ['ignore', 'pipe', 'pipe'], env: { ...process.env, TAGPROOF_API_TOKEN: '' } }); p.said = ''; for (const s of [p.stdout, p.stderr]) s.on('data', (d) => { p.said += d; }); children.add(p); return p; };
const api = async (at, body, method = body === undefined ? 'GET' : 'POST') => { const r = await fetch(B + at, { method, body: body === undefined ? undefined : JSON.stringify(body) }); if (!r.ok) throw new Error(`${method} ${at}: ${r.status} ${await r.text()}`); return r.json(); };
const until = async (what, ask, ok) => { for (let i = 0; i < 400; i++) { const x = await ask(); if (ok(x)) return x; await sleep(1000); } throw new Error(`${what} did not happen`); };

/** A version as it comes out of git, installed and built. */
async function build(ref, name) {
  const dir = path.join(root, name);
  run('git', ['clone', '-q', '--no-hardlinks', process.cwd(), dir]);
  run('git', ['checkout', '-q', ref], dir);
  run('npm', ['ci', '--no-audit', '--no-fund'], dir);
  run('npm', ['run', 'build'], dir);
  run('go', ['build', '-o', path.join(dir, 'dist', `server${exe}`), './cmd/tagproof-server'], path.join(dir, 'server'));
  return dir;
}
const serve = async (dir, data) => { const p = start(path.join(dir, 'dist', `server${exe}`), ['-addr', `127.0.0.1:${PORT}`, '-cli', 'dist/cli.js', '-data', data, '-audit-allow-private'], dir); await up(`${B}/healthz`).catch((e) => { throw new Error(`${e.message}: ${p.said.slice(-600)}`); }); return p; };
const scanned = async (project) => { const { scan } = await api(`/api/projects/${project}/scans`, {}); return until(`the end of scan ${scan.id}`, () => api(`/api/scans/${scan.id}`), (x) => (x.scan ?? x).finished_at); };

/** What was there, in the words of the earlier version: a newer one may say more about it, and never something else. */
async function answers() {
  const out = {};
  for (const p of await api('/api/projects')) {
    out[`/api/projects/${p.id}`] = await api(`/api/projects/${p.id}`);
    out[`/api/projects/${p.id}/incidents`] = await api(`/api/projects/${p.id}/incidents`);
    for (const s of await api(`/api/projects/${p.id}/scans`)) {
      out[`/api/scans/${s.id}`] = await api(`/api/scans/${s.id}`);
      const r = await fetch(`${B}/scans/${s.id}/files/report.html`);
      out[`report of scan ${s.id}`] = `${r.status} ${createHash('sha256').update(Buffer.from(await r.arrayBuffer())).digest('hex')}`;
    }
  }
  for (const a of await api('/api/audits')) out[`/api/audits/${a.id}`] = await api(`/api/audits/${a.id}`);
  return out;
}
/** Where what was said before is not said any more. New fields are no difference. */
function lost(was, is, at = '') {
  if (Array.isArray(was)) return !Array.isArray(is) || is.length !== was.length ? [`${at}: ${was.length} → ${is?.length}`] : was.flatMap((x, i) => lost(x, is[i], `${at}[${i}]`));
  if (was && typeof was === 'object') return is && typeof is === 'object' ? Object.keys(was).flatMap((k) => lost(was[k], is[k], `${at}.${k}`)) : [`${at} is gone`];
  return was === is || was === '' && is === undefined ? [] : [`${at}: ${JSON.stringify(was)} → ${JSON.stringify(is)}`];
}

try {
  const t = performance.now();
  const now = await build(sha, 'new');
  check(run('git', ['status', '--porcelain'], now).trim() === '', 'installed and built from a fresh clone, without leftovers', `${((performance.now() - t) / 1000).toFixed(0)} s`);

  // ---- the npm package, in a folder of its own
  const pack = path.join(root, 'pack'); await mkdir(pack);
  const file = JSON.parse(run('npm', ['pack', '--json', '--pack-destination', pack], now))[0];
  const odd = file.files.map((f) => f.path).filter((f) => !/^(dist\/.+\.(js|d\.ts)|package\.json|README\.md|LICENSE)$/.test(f));
  check(!odd.length, 'the npm package holds the scanner and nothing else, also with a server built next to it', odd.slice(0, 5).join(', '));
  await writeFile(path.join(pack, 'package.json'), '{"private":true}');
  run('npm', ['install', '--no-audit', '--no-fund', `./${file.filename}`], pack);
  const cli = path.join(pack, 'node_modules', JSON.parse(await readFile(path.join(now, 'package.json'), 'utf8')).name, 'dist', 'cli.js');
  const shops = [start(process.execPath, ['demo-shop/server.mjs', '--port', String(SHOP)], now), start(process.execPath, ['demo-shop/server.mjs', '--fixed', '--port', String(SHOP + 1)], now)];
  await up(`http://127.0.0.1:${SHOP}/`); await up(`http://127.0.0.1:${SHOP + 1}/`);
  void shops;
  const files = ['-j', path.join(now, 'examples/demo-shop/journeys.yaml'), '-p', path.join(now, 'examples/demo-shop/tracking-plan.yaml')];
  const verdict = (port) => { try { run(process.execPath, [cli, 'run', ...files, '-b', `http://127.0.0.1:${port}`, '-o', path.join(pack, String(port))], pack); return 0; } catch (e) { return e.status; } };
  check(run(process.execPath, [cli, '--version'], pack).includes(JSON.parse(await readFile(path.join(now, 'package.json'), 'utf8')).version), 'the npm package installs alone and starts', `${file.entryCount} files, ${(file.size / 1024).toFixed(0)} KB`);
  const [bad, good] = [verdict(SHOP), verdict(SHOP + 1)];
  check(bad === 1 && good === 0, 'it finds the broken demo shop broken and the repaired one right', `exit ${bad} and ${good}`);

  // ---- a new server with nothing
  const journeys = await readFile(path.join(now, 'examples/demo-shop/journeys.yaml'), 'utf8'), plan = await readFile(path.join(now, 'examples/demo-shop/tracking-plan.yaml'), 'utf8');
  const project = (name) => ({ name, base_url: `http://127.0.0.1:${SHOP}`, journeys, plan, schedule: '30 7 * * 1' });
  let server = await serve(now, path.join(root, 'empty'));
  const first = await scanned((await api('/api/projects', project('First'))).id);
  check((first.scan ?? first).status === 'failed' && first.findings.length > 0, 'a new server with an empty data directory checks a shop', `${first.findings.length} findings`);
  await gone(server);

  // ---- each earlier version, the upgrade and the way back
  for (const from of earlier) {
    const old = await build(from, `old-${from}`), data = path.join(root, `data-${from}`);
    server = await serve(old, data);
    const id = (await api('/api/projects', project('Old shop'))).id;
    await scanned(id);
    const audit = (await api('/api/audits', { url: `http://127.0.0.1:${SHOP}/` })).id;
    await until('the end of the audit', () => api(`/api/audits/${audit}`), (x) => x.finished_at);
    const was = await answers();
    await gone(server);
    const began = performance.now();
    server = await serve(now, data);
    const took = ((performance.now() - began) / 1000).toFixed(1), is = await answers();
    const other = lost(was, is).filter((x) => !/next_run_at/.test(x));
    check(!other.length, `upgrade from ${from}: everything that was there says the same`, other.length ? other.slice(0, 6).join('; ') : `${Object.keys(was).length} answers and files, ready after ${took} s`);
    const again = await scanned(id), sc = again.scan ?? again;
    check(sc.status === 'failed' && !!again.diff && !(again.diff.new ?? []).length && !(again.diff.resolved ?? []).length, `upgrade from ${from}: the next check is compared with the one before the upgrade`, `new ${(again.diff?.new ?? []).length}, gone ${(again.diff?.resolved ?? []).length}, the same ${(again.diff?.persisting ?? []).length}`);
    await gone(server);
    const copies = (await readdir(path.join(data, 'backups')).catch(() => [])).filter((f) => /^version-.*\.db$/.test(f));
    const db = path.join(data, 'tagproof.db');
    if (copies.length) { await copyFile(path.join(data, 'backups', copies.at(-1)), db); for (const x of ['-wal', '-shm']) await rm(db + x, { force: true }); }
    server = await serve(old, data);
    const back = lost(was, await answers()).filter((x) => !/next_run_at/.test(x));
    check(copies.length === 1 && !back.length, `the way back to ${from}: the earlier version answers as before`, back.slice(0, 6).join('; ') || copies.join(', '));
    await gone(server);
  }
} catch (e) {
  check(false, `it stopped: ${e.message.split('\n')[0]}`); console.log(e.stack, String(e.stderr ?? '').slice(-1500));
} finally {
  for (const p of children) await gone(p);
  if (args.includes('--keep')) console.log(root); else await rm(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
}
const out = option('out');
if (out) await writeFile(out, `Commit \`${sha}\`, ${new Date().toISOString().slice(0, 10)}, ${os.platform()} ${os.release()}, Node ${process.version}\n\n| | what | |\n|---|---|---|\n${rows.map(([ok, w, n]) => `| ${ok ? '✓' : '✗'} | ${w} | ${n.replaceAll('|', '/')} |`).join('\n')}\n`);
if (problems.length) { console.log(`${problems.length} problems`); process.exit(1); }
