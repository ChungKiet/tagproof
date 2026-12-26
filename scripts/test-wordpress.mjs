// Tests the WordPress plugin in a real WordPress (WordPress Playground: PHP compiled to WebAssembly, no Docker)
// against a stand-in TagProof server. Usage: node scripts/test-wordpress.mjs [php] [wordpress]
// Installs @wp-playground/cli into a temporary folder, or uses PLAYGROUND_CLI=<path to its wp-playground.js>.
import assert from 'node:assert/strict';
import { execSync, spawn } from 'node:child_process';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..');
const [php = '8.3', wp = 'latest'] = process.argv.slice(2);
const TOKEN = 'wp-test-token';

// ---- stand-in server: the same answers as server/internal/api ----
const calls = [];
let audit = null, deleted = false;
const api = createServer((req, res) => {
  let body = '';
  req.on('data', (d) => { body += d; }).on('end', () => {
    const url = req.url, auth = req.headers.authorization;
    calls.push({ method: req.method, url, auth, body });
    const send = (code, v) => { res.writeHead(code, { 'content-type': 'application/json' }); res.end(JSON.stringify(v)); };
    if (url.startsWith('/hooks/deploy/')) return send(202, {});
    if (auth !== `Bearer ${TOKEN}`) return send(401, { error: 'missing or wrong API token' });
    if (url === '/api/audits?limit=1') return send(200, []);
    if (req.method === 'POST' && url === '/api/audits') { audit = { id: 7, url: JSON.parse(body).url, status: 'running', progress: 41, stage: 'Checked 3 pages', errors: 0, warnings: 0 }; return send(202, audit); }
    if (url === '/api/audits/7') return send(200, audit);
    if (url === '/api/audits/7/monitor') return !body || JSON.parse(body).approved !== true ? send(400, { error: 'Read the report first' }) : send(201, { id: 3, deploy_url: 'https://public.example/base/hooks/deploy/abc123' });
    if (url === '/api/projects/3') return deleted ? send(404, { error: 'not found' }) : send(200, { id: 3, latest_scan: { status: 'failed', errors: 2 } });
    return send(404, { error: 'not found' });
  });
});
await new Promise((r) => api.listen(0, '127.0.0.1', r));
const server = `http://127.0.0.1:${api.address().port}`;

// ---- WordPress ----
const dir = await mkdtemp(path.join(tmpdir(), 'tagproof-wp-'));
// Lets the test look at the schedule and the stored option.
await mkdir(path.join(dir, 'mu'));
await writeFile(path.join(dir, 'mu', 'tagproof-test.php'), `<?php
add_action( 'admin_init', function () {
	if ( ! isset( $_GET['tagproof_test'] ) ) { return; }
	if ( 'run' === $_GET['tagproof_test'] ) { do_action( 'tagproof_check_after_change' ); }
	wp_send_json( array( 'next' => wp_next_scheduled( 'tagproof_check_after_change' ), 'now' => time(), 'option' => get_option( 'tagproof' ) ) );
} );`);
const port = 9400 + Math.floor(Math.random() * 500);
const args = ['server', `--port=${port}`, `--php=${php}`, `--wp=${wp}`, '--login', '--define-bool', 'WP_DEBUG', 'true', '--define-bool', 'WP_DEBUG_DISPLAY', 'true',
  '--mount-dir', path.join(root, 'wordpress', 'tagproof'), '/wordpress/wp-content/plugins/tagproof', '--mount-dir', path.join(dir, 'mu'), '/wordpress/wp-content/mu-plugins'];
let cli = process.env.PLAYGROUND_CLI;
if (!cli) {
  execSync('npm init -y && npm install --no-audit --no-fund @wp-playground/cli@3.1.72', { cwd: dir, stdio: 'ignore' });
  cli = path.join(dir, 'node_modules', '@wp-playground', 'cli', 'wp-playground.js');
}
const proc = spawn(process.execPath, [cli, ...args], { cwd: dir });
let log = '';
proc.stdout.on('data', (d) => { log += d; }); proc.stderr.on('data', (d) => { log += d; });
const site = `http://127.0.0.1:${port}`;
let browser;
try {
  for (let i = 0; ; i++) {
    if (proc.exitCode !== null || i > 240) throw new Error(`WordPress did not start:\n${log}`);
    if (await fetch(site, { redirect: 'manual' }).then((r) => r.status < 500, () => false)) break;
    await new Promise((r) => setTimeout(r, 1000));
  }
  browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1200, height: 900 } });
  page.setDefaultTimeout(60_000);
  page.setDefaultNavigationTimeout(60_000);
  const noPhpErrors = async () => { const t = await page.content(); assert(!/<b>(Warning|Notice|Deprecated|Fatal error|Parse error)<\/b>/.test(t), t.match(/<b>(Warning|Notice|Deprecated|Fatal error|Parse error)<\/b>.{0,300}/s)?.[0]); };
  const tool = async () => { await page.goto(`${site}/wp-admin/tools.php?page=tagproof`); await noPhpErrors(); };
  const click = async (name) => { await Promise.all([page.waitForURL(/page=tagproof/), page.getByRole('button', { name, exact: true }).click()]); await page.waitForLoadState(); await noPhpErrors(); };
  const inside = async (q = '1') => { await page.goto(`${site}/wp-admin/?tagproof_test=${q}`); return JSON.parse(await page.locator('body').innerText()); };
  const sees = async (text) => { await page.getByText(text).first().waitFor(); };

  await page.goto(`${site}/wp-admin/plugins.php`);
  await page.locator('tr[data-slug^="tagproof"] .activate a').click();
  await page.getByText('Check my shop').waitFor();
  await tool();
  await sees('Server address');
  assert.equal(calls.length, 0, 'nothing is contacted before the server is set');

  await page.fill('#tagproof-server', server); await page.fill('#tagproof-token', 'wrong'); await click('Save');
  await sees('refused the access token');
  await page.fill('#tagproof-token', TOKEN); await click('Save');
  await sees('Connected.');
  assert(!(await page.content()).includes(TOKEN), 'the token must not be shown again');

  await click('Check my shop');
  await sees('Checked 3 pages');
  assert.equal(audit.url.replace(/\/$/, ''), site);
  Object.assign(audit, { status: 'done', errors: 1, warnings: 0, can_monitor: true, findings: [{ severity: 'error', title: '<img src=x onerror=alert(1)> runs before consent', impact: 'i', fix: 'Wait for consent' }] });
  await sees('1 to fix, 0 to improve'); // by itself
  await sees('<img src=x onerror=alert(1)> runs before consent');
  if (process.env.SHOTS) await page.screenshot({ path: path.join(process.env.SHOTS, 'wordpress.png'), fullPage: true });

  assert.equal((await inside()).option.deploy, '');
  await tool();
  await page.getByLabel('I have read the full report').check();
  await click('Check every day and after changes');
  await sees('The last check found 2 problems.');
  assert.equal((await inside()).option.deploy, '/hooks/deploy/abc123');
  assert.equal((await inside()).next, false);

  await page.goto(`${site}/wp-admin/plugins.php`);
  const other = page.locator('tr[data-slug]:not([data-slug^="tagproof"]) .activate a').first();
  if (await other.count()) {
    await other.click(); await page.waitForLoadState();
    const s = await inside();
    assert(s.next - s.now > 200 && s.next - s.now <= 300, `one check about five minutes later: ${JSON.stringify(s)}`);
    await inside('run');
    const hook = calls.filter((c) => c.url.startsWith('/hooks/'));
    assert.equal(hook.length, 1);
    assert.match(hook[0].body, /"ref":"plugin on: /);
    assert.equal(hook[0].auth, undefined, 'the hook does not get the token');
  } else console.log('no second plugin in this WordPress: change detection not tested');

  // Another server never receives the old token.
  const before = calls.length;
  await tool();
  await page.fill('#tagproof-server', server.replace('127.0.0.1', 'localhost')); await click('Save');
  await sees('Type the access token of the server too.');
  assert(calls.slice(before).every((c) => c.url !== '/api/audits?limit=1'));
  await page.fill('#tagproof-token', TOKEN); await page.fill('#tagproof-server', server); await click('Save');
  await click('Check my shop'); Object.assign(audit, { status: 'error', message: 'The site asks visitors to prove they are human.' });
  await sees('prove they are human');

  // Forms without a valid nonce are refused.
  const r = await page.request.post(`${site}/wp-admin/admin-post.php`, { form: { action: 'tagproof_audit', _wpnonce: 'x' } });
  assert.equal(r.status(), 403);
  console.log(`WordPress plugin: all checks passed (PHP ${php}, WordPress ${wp})`);
} catch (e) {
  console.error(log.slice(-2000));
  if (process.env.GITHUB_ACTIONS) console.log(`::error::${`${e.message}\n--- WordPress\n${log.slice(-1500)}`.replace(/%/g, '%25').replace(/\r?\n/g, '%0A')}`);
  console.error('calls:', calls.slice(-5));
  throw e;
} finally {
  await browser?.close();
  proc.kill();
  api.close();
  await rm(dir, { recursive: true, force: true }).catch(() => undefined);
}
process.exit(0);
