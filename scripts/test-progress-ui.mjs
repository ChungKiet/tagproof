/**
 * Follows one audit in a real browser: progress, reload, a second press, the server stopped and started again in the
 * middle, and a site that cannot be opened. Starts its own server and demo shop.
 *   node scripts/test-progress-ui.mjs [server binary] [screenshot directory]
 */
import { spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { chromium } from 'playwright';

const [bin = 'dist/tagproof-server', shots] = process.argv.slice(2);
const PORT = 8087, SHOP = 4187, B = `http://127.0.0.1:${PORT}`;
const data = await mkdtemp(path.join(os.tmpdir(), 'tp-progress-'));
const env = { ...process.env }; delete env.TAGPROOF_API_TOKEN;
const up = async (url) => { for (let i = 0; i < 100; i++) { try { if ((await fetch(url)).ok) return; } catch { /* not yet */ } await new Promise((r) => setTimeout(r, 200)); } throw new Error(`${url} did not start`); };
const serve = async () => { const p = spawn(path.resolve(bin), ['-addr', `127.0.0.1:${PORT}`, '-cli', 'dist/cli.js', '-data', data, '-public-audit', '-audit-allow-private'], { env, stdio: 'ignore' }); await up(`${B}/healthz`); return p; };
const gone = (p) => new Promise((r) => { if (p.exitCode !== null || p.signalCode !== null) r(); else { p.on('exit', r); p.kill(); } });
const check = (ok, what) => { if (!ok) throw new Error(what); console.log(`✓ ${what}`); };

const shop = spawn(process.execPath, ['demo-shop/server.mjs', '--port', String(SHOP)], { stdio: 'ignore' });
let server = await serve();
const browser = await chromium.launch();
try {
  await up(`http://127.0.0.1:${SHOP}/`);
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const page = await context.newPage();
  const wrong = []; page.on('pageerror', (e) => wrong.push(e.message)); page.on('console', (m) => { if (/Content Security/.test(m.text())) wrong.push(m.text()); });
  const look = async (name) => {
    for (const [width, colorScheme] of [[1280, 'light'], [360, 'dark'], [320, 'light']]) {
      await page.setViewportSize({ width, height: 900 }); await page.emulateMedia({ colorScheme });
      // Right after a change of size the browser can still answer with the width from before, less a scroll bar. Only what stays is wrong.
      const wide = await page.evaluate(async (width) => { const now = () => document.documentElement.scrollWidth; for (let i = 0; i < 20 && (innerWidth !== width || now() > width); i++) await new Promise((r) => setTimeout(r, 50)); return now(); }, width);
      if (wide > width) throw new Error(`${name}: ${wide} px wide on a screen of ${width}`);
      const covered = await page.locator('.parts li').evaluateAll((all) => all.filter((li) => { const a = li.querySelector('.pt').getBoundingClientRect(), b = li.querySelector('b').getBoundingClientRect(); return a.width < 12 || a.right > b.left; }).map((li) => li.innerText));
      if (covered.length) throw new Error(`${name} at ${width} px: a square covers "${covered[0]}"`);
      if (shots) await page.screenshot({ path: path.join(shots, `progress-${name}-${width}.png`), fullPage: true });
    }
    await page.setViewportSize({ width: 1280, height: 900 }); await page.emulateMedia({ colorScheme: 'light' });
  };
  const start = async (p, url) => { await p.goto(`${B}/audits`); await p.locator('form[action="/audits"] input[name=url]').first().fill(url); await p.locator('form[action="/audits"] button[type=submit]').first().click(); await p.waitForURL(/\/audits\/\d+$/); return p.url(); };

  const at = await start(page, `http://127.0.0.1:${SHOP}`);
  const loaded = await page.evaluate(() => (window.__here = performance.timeOrigin));
  await page.locator('.parts .p-now b', { hasText: 'Visit on a' }).first().waitFor({ timeout: 60_000 }).catch(async (e) => { console.log(await page.innerText('main'), wrong); throw e; });
  check(await page.evaluate(() => window.__here) === loaded, 'the page moves on without being loaded again');
  check(await page.locator('.parts .p-ok').count() >= 2 && await page.locator('.parts .p-wait').count() >= 1, 'what is done and what comes next is shown');
  await look('running');
  await page.reload();
  check(page.url() === at && await page.locator('.parts .p-ok').count() >= 2, 'a reload keeps the audit and what it did');
  const second = await context.newPage();
  check(await start(second, `http://127.0.0.1:${SHOP}`) === at, 'a second press while it runs opens the same audit');
  await second.close();

  await gone(server);
  await page.getByText('The server does not answer.').waitFor({ timeout: 30_000 });
  check(page.url() === at, 'a stopped server is said on the page, which stays open');
  await look('lost');
  server = await serve();
  await page.getByText('so this check began again').waitFor({ timeout: 60_000 });
  check(await page.getByText('The server does not answer.').count() === 0, 'the page finds the server again, and the audit runs again by itself');
  await page.locator('#findings').waitFor({ timeout: 240_000 });
  check(page.url().split('#')[0] === at, 'the report comes on the same address');

  await start(page, 'http://127.0.0.1:9');
  await page.getByRole('heading', { name: 'How far it got' }).waitFor({ timeout: 90_000 });
  check(await page.locator('.parts .p-stop', { hasText: 'Open the site' }).count() === 1, 'a site that does not open: where it stopped');
  await look('stopped');
  const failed = page.url();
  await page.getByRole('button', { name: 'Try again' }).focus();
  await page.keyboard.press('Enter');
  await page.waitForURL((u) => /\/audits\/\d+$/.test(u.pathname) && u.href !== failed);
  check(true, 'try again starts a new audit, with the keyboard too');
  check(!wrong.length, `no script errors ${wrong.join(' ')}`);
} catch (e) {
  const open = browser.contexts().flatMap((c) => c.pages());
  for (const p of open) console.log(`✗ ${e.message.split('\n')[0]}\n  on ${p.url()}: ${(await p.innerText('main').catch(() => '')).replace(/\s+/g, ' ').slice(0, 700)}`);
  throw e;
} finally {
  await browser.close();
  await gone(server); shop.kill();
  await rm(data, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
}
