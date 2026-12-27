/**
 * The case in docs/cases/orders-92-of-100.md, from nothing: two files are imported in the browser as anybody would, compared,
 * and what the page says is held against the answers in server/internal/recon/testdata/orders110/README.md.
 *   npm run build && node scripts/case-orders.mjs [--check]      --check: no pictures and no film
 * Needs Go; the film needs ffmpeg.
 */
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { chromium } from 'playwright';

const OUT = 'docs/cases', DATA = 'server/internal/recon/testdata/orders110', B = 'http://127.0.0.1:8094', film = !process.argv.includes('--check');
const dir = await mkdtemp(path.join(os.tmpdir(), 'tp-case-')), bin = path.join(dir, process.platform === 'win32' ? 'server.exe' : 'server');
execFileSync('go', ['build', '-o', bin, './cmd/tagproof-server'], { cwd: 'server', stdio: 'inherit' });
const server = spawn(bin, ['-addr', '127.0.0.1:8094', '-cli', 'dist/cli.js', '-data', path.join(dir, 'data')], { stdio: 'ignore', env: { ...process.env, TAGPROOF_API_TOKEN: '' } });
const browser = await chromium.launch();
try {
  for (let i = 0; !(await fetch(`${B}/healthz`).catch(() => null))?.ok; i++) { if (i > 50) throw new Error('the server does not start'); await new Promise((r) => setTimeout(r, 200)); }
  const SIZE = { width: 1280, height: 720 };
  const context = await browser.newContext({ viewport: SIZE, colorScheme: 'light', ...(film ? { recordVideo: { dir, size: SIZE } } : {}) });
  const page = await context.newPage(), wait = (s) => (film ? page.waitForTimeout(s * 1000) : undefined);
  let text = '';
  const paint = () => page.evaluate((t) => {
    if (!t) return;
    let el = document.querySelector('#say');
    if (!el) { el = document.createElement('p'); el.id = 'say'; el.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:99;margin:0;padding:18px 40px;max-width:none;background:#000;color:#fff;font:700 24px/1.3 "Libre Franklin",Arial,sans-serif'; document.body.append(el); document.body.style.paddingBottom = '90px'; }
    el.textContent = t;
  }, text);
  const say = async (t) => { text = film ? t : ''; await paint(); };
  page.on('load', () => paint().catch(() => {}));
  const to = async (selector) => { if (film) { await page.locator(selector).first().evaluate((e) => window.scrollTo({ top: e.getBoundingClientRect().top + scrollY - 90, behavior: 'smooth' })); await wait(1); } };

  const made = await fetch(`${B}/api/projects`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name: 'Sample shop', base_url: 'https://shop.example', journeys: JOURNEY(), plan: PLAN() }) });
  assert.equal(made.status, 201, await made.text());

  const load = async (slot, file, first, second) => {
    await page.goto(`${B}/projects/1/recon/import/${slot}`);
    await say(first);
    await to('#file');
    await wait(3);
    await page.setInputFiles('#file', path.join(DATA, file));
    await wait(1);
    await page.getByRole('button', { name: 'Upload and look at it' }).click();
    await page.getByRole('button', { name: 'Save this file' }).waitFor();
    await say(second);
    await wait(4);
    await page.getByRole('button', { name: 'Save this file' }).click();
    await page.waitForLoadState();
  };
  await load('orders', 'orders.csv', '1. The orders, as the shop exports them.', 'TagProof shows which column it reads for what. Names and emails are never kept.');
  await load('tracked-ga4', 'ga4.csv', '2. The purchases GA4 recorded for the same days.', '102 purchases, joined to the orders by their id, never by amount or time.');
  await page.goto(`${B}/projects/1/recon/import`);
  await say('3. Compare.');
  await wait(2);
  await page.getByRole('button', { name: 'Compare', exact: true }).click();
  await page.waitForLoadState();
  await wait(2);
  for (let i = 0; i < 60; i++) { await page.goto(`${B}/recon-runs/1`); if (/92/.test(await page.innerText('main'))) break; await new Promise((r) => setTimeout(r, 500)); }

  const said = (await page.innerText('main')).replace(/\s+/g, ' ');
  for (const part of ['92 of 100 orders', '8 not in GA4', '397.44 USD', '2 told more than once']) assert.ok(said.includes(part), `the page does not say ${part}: ${said.slice(0, 1500)}`);
  assert.doesNotMatch(said, /lost revenue|revenue lost/i);
  console.log('The page says what was worked out beforehand: 92 of 100, 8 without a purchase worth 397.44 USD, 2 twice.');
  if (film) {
    await say('110 orders less 10 cancelled, refunded or test: 100 to compare. GA4 has 92 of them.');
    await wait(6);
    await to('.od-t, .hundred');
    await say('Every order is a square. Black: the shop and GA4 agree.');
    await wait(6);
    await page.goto(`${page.url().split('?')[0]}?group=ga4-missing`);
    await say('The 8 orders without a purchase: worth 397.44 USD. The shop has the money, GA4 does not know.');
    await wait(7);
    await context.close();
    const raw = await page.video().path();
    execFileSync('ffmpeg', ['-y', '-loglevel', 'error', '-i', raw, '-c:v', 'libx264', '-crf', '27', '-preset', 'slow', '-pix_fmt', 'yuv420p', '-movflags', '+faststart', '-an', `${OUT}/orders.mp4`]);
    const p = await browser.newPage({ viewport: { width: 1200, height: 900 }, colorScheme: 'light' });
    await p.goto(`${B}/recon-runs/1`);
    await p.waitForTimeout(3000);
    await p.screenshot({ path: `${OUT}/orders.png` });
    console.log(`${OUT}/orders.mp4`, execFileSync('ffprobe', ['-v', 'error', '-show_entries', 'format=duration,size', '-of', 'csv=p=0', `${OUT}/orders.mp4`], { encoding: 'utf8' }).trim());
  }
} finally {
  await browser.close();
  await new Promise((r) => { server.on('exit', r); server.kill(); });
  await rm(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 300 });
}

/** The comparison needs a project, and a project needs a visit: the smallest one there is. */
function JOURNEY() { return 'base_url: https://shop.example\njourneys:\n  - name: Home\n    steps:\n      - name: Open\n        goto: /\n        expect: [ga4.page_view]\n'; }
function PLAN() { return 'name: Sample\nevents:\n  - id: ga4.page_view\n    destination: ga4\n    event: page_view\n'; }
