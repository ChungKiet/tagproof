// Takes the pictures in docs/images again, all but the extension's, from real runs on the demo shop:
//   npm run demo:report && node scripts/docs-images.mjs       (needs Go for the service and the reconciliation)
//   node scripts/docs-images.mjs service                      only the pages of the service
import { execFile, spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { promisify } from 'node:util';
import { chromium } from 'playwright';
import { startServer } from '../demo-shop/server.mjs';

const run = promisify(execFile);
const dir = await mkdtemp(path.join(tmpdir(), 'tagproof-images-'));
const exe = process.platform === 'win32' ? '.exe' : '';
const out = 'docs/images';
const browser = await chromium.launch();

/** One picture of a report file, from `from` (a selector or a text) down. */
async function report(name, file, [width, height], from) {
  const page = await browser.newPage({ viewport: { width, height } });
  await page.goto(pathToFileURL(path.resolve(file)).href);
  if (from) await page.locator(from).first().evaluate((el) => window.scrollTo(0, el.getBoundingClientRect().top + scrollY - 24));
  await page.screenshot({ path: `${out}/${name}.png` });
  await page.close();
  console.log(`${name}.png`);
}

/** Only one element of a report. */
async function part(name, file, width, selector) {
  const page = await browser.newPage({ viewport: { width, height: 900 } });
  await page.goto(pathToFileURL(path.resolve(file)).href);
  const box = await page.locator(selector).first().evaluate((el) => { const r = el.getBoundingClientRect(); return { y: r.top + scrollY, height: r.height }; });
  await page.screenshot({ path: `${out}/${name}.png`, fullPage: true, clip: { x: 0, y: Math.max(0, box.y - 6), width, height: box.height + 12 } });
  await page.close();
  console.log(`${name}.png`);
}

async function service() {
  const token = 'docs-images';
  const url = 'http://127.0.0.1:8095';
  const bin = path.join(dir, `tagproof-server${exe}`);
  await run('go', ['build', '-o', bin, './cmd/tagproof-server'], { cwd: 'server' });
  const server = spawn(bin, ['-addr', '127.0.0.1:8095', '-cli', 'dist/cli.js', '-data', path.join(dir, 'data'), '-audit-allow-private'], { env: { ...process.env, TAGPROOF_API_TOKEN: token }, stdio: 'ignore' });
  let shop = await startServer({ port: 4183, fixed: true });
  const staging = await startServer({ port: 4184, fixed: true });
  try {
    const api = async (method, to, body) => {
      const r = await fetch(url + to, { method, headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' }, body: body && JSON.stringify(body) });
      if (!r.ok) throw new Error(`${method} ${to}: ${r.status} ${await r.text()}`);
      return r.json();
    };
    for (let i = 0; !(await fetch(`${url}/healthz`).catch(() => null))?.ok; i++) { if (i > 50) throw new Error('the server does not start'); await new Promise((r) => setTimeout(r, 200)); }
    const until = async (to, get) => { for (let i = 0; i < 300; i++) { const s = get(await api('GET', to)); if (!['queued', 'running'].includes(s)) return s; await new Promise((r) => setTimeout(r, 1000)); } throw new Error(`${to} takes too long`); };
    const files = { journeys: await readFile('examples/demo-shop/journeys.yaml', 'utf8'), plan: await readFile('examples/demo-shop/tracking-plan.yaml', 'utf8') };
    const project = (name, base) => api('POST', '/api/projects', { name, base_url: base, schedule: '0 * * * *', ...files });
    const scan = async (id, ref) => { const { scan: s } = await api('POST', `/api/projects/${id}/scans`, { ref }); await until(`/api/scans/${s.id}`, (x) => x.scan.status); return s.id; };

    const test = await project('Demo shop staging', staging.url);
    await scan(test.id);
    const prod = await project('Demo shop production', shop.url);
    await scan(prod.id);
    await scan(prod.id, 'v1.4.1');
    // The release that breaks the tracking.
    await shop.close();
    shop = await startServer({ port: 4183 });
    const broken = await scan(prod.id, 'v1.4.2');
    const audit = await api('POST', '/api/audits', { url: `${shop.url}/` });
    await until(`/api/audits/${audit.id}`, (x) => x.status);

    const page = await (await browser.newContext({ viewport: { width: 1360, height: 860 }, deviceScaleFactor: 1.5, colorScheme: 'light' })).newPage();
    const shot = async (name, to) => { await page.goto(url + to); await page.waitForTimeout(4000); await page.screenshot({ path: `${out}/${name}.png` }); console.log(`${name}.png`); };
    await shot('server-login', '/login');
    await page.fill('input[type=password]', token);
    await page.press('input[type=password]', 'Enter');
    await page.waitForURL((u) => u.pathname !== '/login');
    await shot('server-overview', await page.evaluate(() => [...document.querySelectorAll('a')].find((a) => a.textContent.trim().toLowerCase().includes('projects'))?.getAttribute('href') ?? '/'));
    await shot('server-project', `/projects/${prod.id}`);
    await shot('server-client', `/projects/${prod.id}?view=client`);
    await shot('server-scan-diff', `/scans/${broken}`);
    await shot('server-audit', `/audits/${audit.id}`);
  } finally {
    server.kill();
    await shop.close();
    await staging.close();
  }
}

try {
  if (process.argv[2] !== 'service') {
    await report('report-summary', 'reports/broken/report.html', [1280, 900]);
    await report('report-timeline', 'reports/broken/report.html', [1280, 900], 'text=/Start checkout/');
    await report('gtm-audit', 'reports/gtm-broken/gtm-report.html', [1280, 900]);
    await report('gtm-findings', 'reports/gtm-broken/gtm-report.html', [1280, 900], 'h2:has-text("Findings")');
    await report('gtm-root-cause', 'reports/gtm-mode-broken/report.html', [1400, 1000]);
    await report('crawl-audit', 'reports/crawl-broken/crawl-report.html', [1400, 1150]);
    await run('go', ['run', './cmd/tagproof-recon', 'demo', '--out', path.join(dir, 'recon')], { cwd: 'server', maxBuffer: 1 << 26 });
    const recon = path.join(dir, 'recon', 'report.html');
    await report('recon-summary', recon, [1080, 1090]);
    await report('recon-segments', recon, [1080, 376], 'h2:has-text("By browser"), h3:has-text("By browser")');
    await part('recon-incident', recon, 1080, 'figure.chart:has-text("purchase / begin_checkout")');
  }
  await service();
} finally {
  await browser.close();
  await new Promise((r) => setTimeout(r, 1000)); // the service lets go of its database
  await rm(dir, { recursive: true, force: true }).catch(() => {});
}
