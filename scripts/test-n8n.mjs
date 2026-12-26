// Runs the workflows in n8n/ in a real n8n against a real TagProof server and the demo shop. Shopify, Google and GTM
// are played by a local HTTPS proxy, so nothing leaves this machine and no account is needed. Only the schedule
// triggers are swapped for webhooks, to start each run at will.
// Needs n8n (npm i -g n8n, or N8N_BIN=<path to n8n/bin/n8n>), Go and openssl. Usage: node scripts/test-n8n.mjs
import assert from 'node:assert/strict';
import { execFileSync, execSync, spawn } from 'node:child_process';
import { generateKeyPairSync } from 'node:crypto';
import { cpSync, mkdtempSync, mkdirSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { fileURLToPath } from 'node:url';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..');
const dir = mkdtempSync(path.join(tmpdir(), 'tagproof-n8n-'));
const bin = process.env.N8N_BIN || path.join(execSync('npm root -g').toString().trim(), 'n8n', 'bin', 'n8n');
const [N8N, BROKER, TP, SHOP, PROXY] = [5690, 5691, 8097, 4197, 4720];
const TOKEN = 'n8n-test-token', base = `http://127.0.0.1:${TP}`;
const children = [];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const run = (cmd, args, env = {}, log = 'out.log') => {
  const fd = openSync(path.join(dir, log), 'a');
  const c = spawn(cmd, args, { cwd: root, env: { ...process.env, ...env }, stdio: ['ignore', fd, fd] });
  children.push(c);
  return c;
};
const up = async (url, what) => {
  for (let i = 0; i < 180; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await sleep(1000); }
  throw new Error(`${what} did not start`);
};

// ---- the outside world ----
const world = { gtm: '41', theme: { id: 1, name: 'Old' }, orders: [], ga4: [], meta: {}, sheet: [['Key', 'Status', 'Site', 'Problem', 'Where', 'Found', 'Fixed', 'Report', 'Owner']], shopifyError: null, seen: [] };
const ago = (days, h = 0) => new Date(Date.now() - days * 86400e3 + h * 3600e3).toISOString().slice(0, 19) + 'Z';
const colNo = (s) => [...s].reduce((n, c) => n * 26 + c.charCodeAt(0) - 64, 0) - 1;
function put(range, values) {
  const m = range.split('!').pop().match(/^([A-Z]*)(\d+)/); // "B7", or "2:57" for whole rows
  values.forEach((r, i) => r.forEach((v, j) => { const y = Number(m[2]) - 1 + i, x = Math.max(colNo(m[1]), 0) + j; (world.sheet[y] ??= [])[x] = v ?? ''; }));
}
function answer(host, url, method, headers, body) {
  const u = new URL(url, `https://${host}`), p = decodeURIComponent(u.pathname);
  if (host === 'demo.myshopify.com' && p === '/admin/oauth/access_token') {
    const b = headers['content-type'].includes('json') ? JSON.parse(body) : Object.fromEntries(new URLSearchParams(body));
    return b.client_id === 'cid' && b.client_secret === 'csecret' && b.grant_type === 'client_credentials' ? { access_token: 'shp-token', scope: 'read_orders', expires_in: 86399 } : [400, { error: 'invalid_request', got: b }];
  }
  if (host === 'demo.myshopify.com' && p.endsWith('/graphql.json')) {
    if (headers['x-shopify-access-token'] !== 'shp-token') return [401, {}];
    if (world.shopifyError) return { errors: [{ message: world.shopifyError }] };
    const { variables: v, query } = JSON.parse(body);
    assert.match(query, /orders\(first: 100/);
    const from = v.q.match(/created_at:>='([^']+)'/)[1], all = world.orders.filter((o) => o.createdAt >= from), at = Number(v.cursor || 0);
    return { data: { orders: { pageInfo: { hasNextPage: at + 100 < all.length, endCursor: String(at + 100) }, nodes: all.slice(at, at + 100) } } };
  }
  if (host === 'oauth2.googleapis.com') return { access_token: 'g-token', token_type: 'Bearer', expires_in: 3600 };
  if (host.endsWith('googleapis.com') && headers.authorization !== 'Bearer g-token') return [401, { error: { message: 'no token' } }];
  if (host === 'analyticsdata.googleapis.com') {
    const b = JSON.parse(body);
    assert.equal(b.currencyCode, 'USD');
    return { dimensionHeaders: b.dimensions, metricHeaders: b.metrics, metadata: world.meta, rowCount: world.ga4.length,
      rows: world.ga4.map((r) => ({ dimensionValues: r.slice(0, 2).map((value) => ({ value })), metricValues: r.slice(2).map((value) => ({ value })) })) };
  }
  if (host === 'www.googletagmanager.com') return `var data = {\n"resource": {\n  "version":"${world.gtm}",\n "macros":[]}};`;
  if (host === 'shop.example.com') return `<html><script>var Shopify=Shopify||{};Shopify.theme = ${JSON.stringify({ ...world.theme, role: 'main' })};</script><script>gtm('GTM-DEMO123')</script></html>`;
  if (host === 'sheets.googleapis.com') {
    if (/^\/v4\/spreadsheets\/[^/]+$/.test(p)) return { sheets: [{ properties: { sheetId: 0, title: 'Sheet1', index: 0, gridProperties: { rowCount: 1000, columnCount: 26 } } }] };
    if (p.endsWith('/values:batchUpdate')) { for (const d of JSON.parse(body).data) put(d.range, d.values); return {}; }
    if (p.includes('/values/') && method === 'GET') {
      const m = p.match(/!([A-Z]*)(\d*):([A-Z]*)(\d*)$/), rows = world.sheet.slice(m?.[2] ? m[2] - 1 : 0, m?.[4] ? Number(m[4]) : undefined);
      return { majorDimension: 'ROWS', values: rows.map((r) => Array.from(r, (c) => c ?? '').slice(m?.[1] ? colNo(m[1]) : 0, m?.[3] ? colNo(m[3]) + 1 : undefined)) };
    }
    if (p.endsWith(':append')) { put(`A${world.sheet.length + 1}`, JSON.parse(body).values); return {}; }
    if (p.includes('/values/') && method === 'PUT') { put(p.split('/values/')[1], JSON.parse(body).values); return {}; }
    if (p.endsWith(':batchUpdate')) return {};
  }
  return [404, { error: 'the test does not know this address' }];
}
execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=TagProof test', '-keyout', 'key.pem', '-out', 'cert.pem', '-addext',
  'subjectAltName=DNS:*.googleapis.com,DNS:demo.myshopify.com,DNS:www.googletagmanager.com,DNS:shop.example.com'], { cwd: dir, stdio: 'ignore', env: { ...process.env, MSYS_NO_PATHCONV: '1' } });
const tls = https.createServer({ key: readFileSync(path.join(dir, 'key.pem')), cert: readFileSync(path.join(dir, 'cert.pem')) }, (req, res) => {
  let body = '';
  req.on('data', (d) => { body += d; }).on('end', () => {
    let a;
    try { a = answer(req.headers.host.replace(/:443$/, ''), req.url, req.method, req.headers, body); } catch (e) { a = [500, { error: String(e) }]; }
    const [code, v] = Array.isArray(a) ? a : [200, a];
    world.seen.push(`${code} ${req.method} ${req.headers.host}${req.url.split('?')[0]}`);
    res.writeHead(code, { 'content-type': typeof v === 'string' ? 'text/html' : 'application/json' });
    res.end(typeof v === 'string' ? v : JSON.stringify(v));
  });
}).listen(0, '127.0.0.1');
const proxy = http.createServer((_, res) => { res.writeHead(502); res.end(); }).on('connect', (_, sock) => {
  const s = net.connect(tls.address().port, '127.0.0.1', () => { sock.write('HTTP/1.1 200 OK\r\n\r\n'); s.pipe(sock).pipe(s); });
  s.on('error', () => sock.destroy()); sock.on('error', () => s.destroy());
}).listen(PROXY, '127.0.0.1');

// ---- alerts of TagProof ----
const alerts = [];
const hook = http.createServer((req, res) => { let b = ''; req.on('data', (d) => { b += d; }).on('end', () => { alerts.push(JSON.parse(b)); res.end(); }); }).listen(0, '127.0.0.1');

const api = async (method, p, body, type = 'application/json') => {
  const r = await fetch(base + p, { method, headers: { authorization: `Bearer ${TOKEN}`, 'content-type': type }, body: body && JSON.stringify(body) });
  const t = await r.text();
  assert.ok(r.ok, `${method} ${p}: ${r.status} ${t}`);
  return t ? JSON.parse(t) : null;
};
const scanned = async (id) => {
  for (let i = 0; i < 150; i++) { const s = await api('GET', `/api/projects/${id}/scans`); if (s.length && s.every((x) => !['queued', 'running'].includes(x.status))) return s; await sleep(2000); }
  throw new Error('the scan did not finish');
};
const start = async (flow) => {
  const r = await fetch(`http://127.0.0.1:${N8N}/webhook/test-${flow}`, { method: 'POST' }), t = await r.text();
  let v; try { v = JSON.parse(t); } catch { v = t; }
  return { ok: r.ok, v };
};
const lastError = async () => {
  await sleep(1500);
  const db = new DatabaseSync(path.join(dir, '.n8n', 'database.sqlite'), { readOnly: true });
  const row = db.prepare('SELECT d.data FROM execution_data d JOIN execution_entity e ON e.id = d.executionId ORDER BY e.id DESC LIMIT 1').get();
  db.close();
  return row.data;
};
const pass = (t) => console.log(`✓ ${t}`);

try {
  // ---- start everything ----
  const server = path.join(dir, process.platform === 'win32' ? 'server.exe' : 'server');
  execFileSync('go', ['build', '-o', server, './cmd/tagproof-server'], { cwd: path.join(root, 'server'), stdio: 'inherit' });
  run(server, ['-addr', `127.0.0.1:${TP}`, '-data', path.join(dir, 'data'), '-cli', path.join(root, 'dist', 'cli.js'), '-audit-allow-private'], { TAGPROOF_API_TOKEN: TOKEN }, 'server.log');
  let shop = run('node', ['demo-shop/server.mjs', '--fixed', '--port', String(SHOP)]);
  await up(`${base}/healthz`, 'TagProof'); await up(`http://127.0.0.1:${SHOP}/`, 'the demo shop');
  const ex = (f) => readFileSync(path.join(root, 'examples', 'demo-shop', f), 'utf8');
  const project = await api('POST', '/api/projects', { name: 'Demo shop', base_url: `http://127.0.0.1:${SHOP}`, journeys: ex('journeys.yaml'), plan: ex('tracking-plan.yaml'), webhook_url: `http://127.0.0.1:${hook.address().port}/` });

  const { privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048, privateKeyEncoding: { type: 'pkcs8', format: 'pem' }, publicKeyEncoding: { type: 'spki', format: 'pem' } });
  writeFileSync(path.join(dir, 'credentials.json'), JSON.stringify([
    { id: 'tagproof-token', name: 'TagProof token', type: 'httpHeaderAuth', data: { name: 'Authorization', value: `Bearer ${TOKEN}` } },
    { id: 'shopify-app', name: 'Shopify app', type: 'httpCustomAuth', data: { json: JSON.stringify({ body: { client_id: 'cid', client_secret: 'csecret' } }) } },
    { id: 'google-service', name: 'Google service account', type: 'googleApi', data: { email: 'test@example.iam.gserviceaccount.com', privateKey, httpNode: true, scopes: 'https://www.googleapis.com/auth/analytics.readonly' } },
  ]));
  const flows = { orders: '1-orders-vs-ga4.json', change: '2-scan-after-change.json', sheet: '3-errors-to-google-sheets.json' };
  const mine = { tagproof_url: `${base}/`, project_id: project.id, shop: 'demo.myshopify.com', site: 'https://shop.example.com/', sheet_url: 'https://docs.google.com/spreadsheets/d/abcdefghijklmnopqrstuvwxyz123456/edit' };
  writeFileSync(path.join(dir, 'workflows.json'), JSON.stringify(Object.entries(flows).map(([k, f]) => {
    const w = JSON.parse(readFileSync(path.join(root, 'n8n', f), 'utf8'));
    for (const n of w.nodes) {
      if (n.type.endsWith('.scheduleTrigger')) Object.assign(n, { type: 'n8n-nodes-base.webhook', typeVersion: 2, webhookId: `test-${k}`, parameters: { httpMethod: 'POST', path: `test-${k}`, responseMode: 'lastNode', responseData: 'allEntries', options: {} } });
      if (n.name === 'Settings') for (const a of n.parameters.assignments.assignments) if (a.name in mine) a.value = mine[a.name];
    }
    return { ...w, id: `tagproof-${k}` };
  })));
  const env = { N8N_USER_FOLDER: dir, N8N_PORT: String(N8N), N8N_LISTEN_ADDRESS: '127.0.0.1', N8N_RUNNERS_BROKER_PORT: String(BROKER), N8N_DIAGNOSTICS_ENABLED: 'false', N8N_VERSION_NOTIFICATIONS_ENABLED: 'false', N8N_TEMPLATES_ENABLED: 'false',
    EXECUTIONS_DATA_SAVE_ON_ERROR: 'all', HTTPS_PROXY: `http://127.0.0.1:${PROXY}`, HTTP_PROXY: '', NO_PROXY: '127.0.0.1,localhost', NODE_EXTRA_CA_CERTS: path.join(dir, 'cert.pem') };
  const n8n = (...a) => execFileSync('node', [bin, ...a], { env: { ...process.env, ...env }, cwd: dir, stdio: ['ignore', 'pipe', 'pipe'] });
  n8n('import:credentials', '--input=credentials.json'); n8n('import:workflow', '--input=workflows.json');
  for (const k of Object.keys(flows)) n8n('publish:workflow', `--id=tagproof-${k}`);
  run('node', [bin, 'start'], env, 'n8n.log');
  await up(`http://127.0.0.1:${N8N}/healthz/readiness`, 'n8n'); await sleep(3000);
  pass('n8n takes the three workflows');

  // ---- 1: orders vs GA4 ----
  const order = (n, value, x = {}) => ({ name: `#${n}`, legacyResourceId: String(5500000000000 + n), confirmationNumber: `C${n}X`, createdAt: ago(20 - (n % 15)), cancelledAt: null, test: false, sourceName: 'web', displayFinancialStatus: 'PAID',
    totalPriceSet: { shopMoney: { amount: value.toFixed(2), currencyCode: 'USD' } }, subtotalPriceSet: { shopMoney: { amount: (value - 5).toFixed(2) } }, ...x });
  world.orders = Array.from({ length: 230 }, (_, i) => order(2000 + i, 50));                       // three pages
  world.orders.push(order(2230, 70, { sourceName: 'pos' }), order(2231, 80, { createdAt: ago(0, -2) }), order(2232, 90, { test: true }), order(2233, 60, { cancelledAt: ago(5), displayFinancialStatus: 'REFUNDED' }));
  const g = (id, n = 1, v = 50 * n, at = ago(10)) => [String(id), at.slice(0, 10).replaceAll('-', ''), String(n), String(v)];
  world.ga4 = world.orders.slice(0, 230).map((o, i) => g(i % 2 ? o.legacyResourceId : 2000 + i, 1, 50, o.createdAt));   // two tags, two kinds of id
  world.ga4.splice(0, 3);                                                                          // 2000-2002 never arrive
  world.ga4[0] = g(5500000002003, 2);                                                              // counted twice
  world.ga4[1] = g(2004, 1, 5000);                                                                 // wrong value
  world.ga4.push(g(2005), g('C2231X'), g(1500), g('TEST-1', 1, 1));                                // twice with two ids; too new; an old order; an unknown id
  let r = await start('orders');
  assert.ok(r.ok, JSON.stringify(r.v) + (await lastError()).slice(-3000));
  const res = r.v[0], text = res.problems.join('\n');
  console.log(`  ${res.text}`);
  assert.equal(res.orders, 230); assert.equal(res.orders_left_out, 4 - 1);
  assert.match(text, /no purchase for 3 of 230 orders/); assert.match(text, /received 2 orders more than once/); assert.match(text, /different value for 1 order, compared with the order total;/); assert.match(text, /1 purchase whose transaction id matches no order \(e\.g\. •••T-1\)/);
  pass('orders vs GA4: missing, twice (also with two kinds of id) and wrong value; the till, new, old and test orders left out');

  world.meta = { subjectToThresholding: true }; r = await start('orders'); assert.match(r.v[0].text, /hidden a few purchases/);
  world.meta = { dataLossFromOtherRow: true }; r = await start('orders'); assert.ok(!r.ok); assert.match(await lastError(), /GA4 did not return every purchase/); world.meta = {};
  const ga4 = world.ga4;
  world.ga4 = [g('abc'), g('def')]; r = await start('orders'); assert.ok(!r.ok); assert.match(await lastError(), /none carries an order number of this shop/); world.ga4 = ga4;
  world.shopifyError = 'Access denied'; r = await start('orders'); assert.ok(!r.ok); assert.match(await lastError(), /Shopify refused the orders/); world.shopifyError = null;
  pass('orders vs GA4: stops with a clear message instead of a false alarm');

  // ---- 2: scan after a change ----
  const before = (await api('GET', `/api/projects/${project.id}/scans`)).length;
  await start('change'); await start('change');
  assert.equal((await api('GET', `/api/projects/${project.id}/scans`)).length, before, 'nothing changed, nothing to scan');
  await api('POST', `/api/projects/${project.id}/scans`); await scanned(project.id);                 // a clean baseline
  shop.kill(); await sleep(500);
  shop = run('node', ['demo-shop/server.mjs', '--port', String(SHOP)]); await up(`http://127.0.0.1:${SHOP}/`, 'the broken demo shop');
  world.gtm = '42'; await start('change'); world.gtm = '41'; await start('change'); world.gtm = '42'; await start('change');
  assert.equal((await api('GET', `/api/projects/${project.id}/scans`)).length, before + 1, 'one sight of a version is not enough');
  world.theme = { id: 2, name: 'Summer' }; r = await start('change');
  assert.match(r.v[0]?.text || '', /GTM-DEMO123 version 42 \(was 41\)/, JSON.stringify(r.v));
  r = await start('change'); assert.match(r.v[0]?.text || '', /Shopify theme "Summer" \(was "Old"\)/, JSON.stringify(r.v));
  await start('change');
  const scans = await scanned(project.id);
  assert.ok(scans.some((s) => s.trigger === 'deploy' && /version 42/.test(s.trigger_ref)));
  const alarm = alerts.find((a) => a.kind === 'new_errors');
  assert.match(alarm.after, /GTM-DEMO123 version 42 \(was 41\)/); assert.match(alarm.text, /First scan after: GTM-DEMO123 version 42/);
  pass('scan after a change: once per change, and the alert names it');

  // ---- 3: errors to a sheet ----
  r = await start('sheet'); assert.ok(r.ok, JSON.stringify(r.v) + world.seen.slice(-8).join('\n') + (await lastError()).slice(-3000));
  const rows = () => world.sheet.slice(1).map((x) => Object.fromEntries(world.sheet[0].map((h, i) => [h, x[i] ?? ''])));
  const n = rows().length;
  assert.ok(n > 5 && rows().every((x) => x.Status === 'To fix' && x.Site === 'Demo shop' && x.Problem && x.Report.startsWith(base)), JSON.stringify(rows().slice(0, 2)));
  assert.equal(new Set(rows().map((x) => x.Key)).size, n);
  world.sheet[1][8] = 'Anna'; world.sheet[2][1] = 'Ignored';
  await start('sheet'); assert.equal(rows().length, n, 'a second run adds nothing');
  shop.kill(); await sleep(500);
  shop = run('node', ['demo-shop/server.mjs', '--fixed', '--port', String(SHOP)]); await up(`http://127.0.0.1:${SHOP}/`, 'the fixed demo shop');
  await api('POST', `/api/projects/${project.id}/scans`); assert.equal((await scanned(project.id))[0].status, 'passed');
  await fetch(`http://127.0.0.1:${N8N}/webhook/tagproof-alert`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(alerts.at(-1)) });
  for (let i = 0; i < 30 && rows().some((x) => x.Status === 'To fix'); i++) await sleep(1000);
  assert.ok(rows().every((x, i) => (i === 1 ? x.Status === 'Ignored' : x.Status === 'Fixed' && x.Fixed)), JSON.stringify(rows().map((x) => x.Status)));
  assert.equal(rows()[0].Owner, 'Anna');
  shop.kill(); await sleep(500);
  const failed = await (async () => { await api('POST', `/api/projects/${project.id}/scans`); return (await scanned(project.id))[0]; })(); // the shop is down
  world.sheet[1][1] = 'To fix'; world.sheet[1][6] = ''; await start('sheet');
  console.log(`  shop down: scan ${failed.status}`);
  if (failed.status === 'failed') assert.equal(rows()[0].Status, 'To fix', 'a visit that broke off proves no fix');
  shop = run('node', ['demo-shop/server.mjs', '--port', String(SHOP)]); await up(`http://127.0.0.1:${SHOP}/`, 'the broken demo shop');
  await api('POST', `/api/projects/${project.id}/scans`); await scanned(project.id); await start('sheet');
  assert.ok(rows().slice(2, n).some((x) => x.Status === 'Broken again' && !x.Fixed)); assert.equal(rows()[1].Status, 'Ignored');
  pass('errors to a sheet: added once, fixed, broken again; Ignored rows and own columns left alone');
  assert.ok(!world.seen.some((x) => x.startsWith('404') || x.startsWith('500')), world.seen.filter((x) => /^(404|500)/.test(x)).join('\n'));
  console.log('n8n workflows: all checks passed');
} catch (e) {
  console.error(e); console.error('logs:', dir); process.exitCode = 1;
  cpSync(path.join(dir, 'n8n.log'), path.join(tmpdir(), 'tagproof-n8n.log'), { force: true });
} finally {
  for (const c of children) c.kill();
  tls.close(); proxy.close(); hook.close(); tls.closeAllConnections();
  await sleep(2000);
  if (!process.exitCode) rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 });
  process.exit();
}
