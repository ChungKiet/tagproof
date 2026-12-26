/** The built extension in a real Chromium, on the demo shop with broken tracking. */
import { execFileSync } from 'node:child_process';
import { cp, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { chromium, type BrowserContext, type Page } from 'playwright';
import { afterAll, beforeAll, expect, it } from 'vitest';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

let ctx: BrowserContext, dir: string, shop: { url: string; close: () => Promise<void> };
const errors: string[] = [];

beforeAll(async () => {
  dir = await mkdtemp(path.join(tmpdir(), 'tagproof-ext-'));
  execFileSync(process.execPath, ['node_modules/typescript/bin/tsc', '-p', 'tsconfig.json']);
  execFileSync(process.execPath, ['scripts/build-extension.mjs']);
  await cp('build/extension', path.join(dir, 'ext'), { recursive: true });
  // Chrome's permission question cannot be answered by a test: grant the demo shop at install.
  const file = path.join(dir, 'ext', 'manifest.json');
  const manifest = JSON.parse(await readFile(file, 'utf8'));
  manifest.host_permissions.push('*://127.0.0.1/*');
  await writeFile(file, JSON.stringify(manifest));
  shop = await startServer({ port: 0 });
  ctx = await chromium.launchPersistentContext(path.join(dir, 'profile'), {
    channel: 'chromium', args: [`--disable-extensions-except=${path.join(dir, 'ext')}`, `--load-extension=${path.join(dir, 'ext')}`],
  });
  await ctx.route((u) => u.hostname !== '127.0.0.1' && u.protocol !== 'chrome-extension:', (r) => r.fulfill({ status: 204, body: '' }));
}, 120_000);
afterAll(async () => { await ctx?.close(); await shop?.close(); await rm(dir, { recursive: true, force: true }).catch(() => undefined); });

it('shows what a page sends, and what is wrong, while it is used', async () => {
  const worker = ctx.serviceWorkers()[0] ?? await ctx.waitForEvent('serviceworker');
  const id = new URL(worker.url()).host;
  const page: Page = await ctx.newPage();
  await page.goto(shop.url);
  // What clicking the toolbar icon stores.
  const tab = await worker.evaluate(async (url) => {
    const chrome = (globalThis as any).chrome;
    const [t] = await chrome.tabs.query({ url: `${url}/*` });
    await chrome.storage.session.set({ [`tab-${t.id}`]: { url: t.url, host: '127.0.0.1', origins: ['*://127.0.0.1/*'], on: false, load: 0, hits: [] } });
    return t.id as number;
  }, shop.url);

  const panel = await ctx.newPage();
  panel.on('pageerror', (e) => errors.push(e.message));
  panel.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
  await panel.setViewportSize({ width: 360, height: 900 });
  await panel.goto(`chrome-extension://${id}/panel.html?tab=${tab}`);
  await panel.getByText('Check what this site sends').waitFor();
  await panel.locator('#command', { hasText: 'audit 127.0.0.1' }).waitFor({ state: 'attached' });
  await panel.getByRole('button', { name: 'Start checking' }).click();

  await panel.locator('.hit .event', { hasText: 'page_view' }).first().waitFor();
  await page.locator('#consent-accept').click();
  await page.locator('[data-testid=product-p1]').click();
  await panel.locator('.hit .event', { hasText: 'view_item' }).first().waitFor();
  await panel.locator('.hit .event', { hasText: 'ViewContent' }).first().waitFor();
  await page.locator('[data-testid^=add-to-cart]:visible').first().click();
  await panel.locator('.hit .event', { hasText: 'add_to_cart' }).first().waitFor();
  await expect.poll(() => panel.locator('#findings b').allTextContents()).toContain('GA4 "view_item" sends its value as text');
  const first = panel.locator('details.hit').first();
  await first.locator('summary').click();
  await first.getByText('account').waitFor();
  if (process.env.SHOTS) await panel.screenshot({ path: path.join(process.env.SHOTS, 'extension.png'), fullPage: true });

  await panel.locator('footer details summary').click();
  await panel.fill('#server', 'not an address');
  expect(await panel.locator('#open-audit').isVisible()).toBe(false);
  await panel.fill('#server', `${shop.url}/`);
  const [opened] = await Promise.all([ctx.waitForEvent('page'), panel.getByRole('button', { name: 'Audit this site' }).click()]);
  await expect.poll(() => opened.url()).toBe(`${shop.url}/audits?url=${encodeURIComponent(shop.url)}`);

  await panel.getByRole('button', { name: 'Clear' }).click();
  await panel.getByText('Waiting for tracking requests').waitFor();
  expect(errors).toEqual([]);
}, 90_000);
