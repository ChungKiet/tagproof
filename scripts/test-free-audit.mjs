// Pass the extracted static demo built with --audit-origin https://audit.example.invalid.
// All navigation, including cross-origin status checks, is handled inside Playwright.
import { chromium } from 'playwright';
import assert from 'node:assert/strict';
import path from 'node:path';
import { readFile } from 'node:fs/promises';

const root = path.resolve(process.argv[2]);
const site = 'https://pages.example.invalid';
const backend = 'https://audit.example.invalid';
const browser = await chromium.launch();
try {
  for (const width of [320, 1280]) {
    const page = await browser.newPage({ viewport: { width, height: 850 } });
    page.setDefaultTimeout(8000);
    const errors = [];
    let ready = false;
    let checks = 0;
    page.on('pageerror', e => errors.push(e.message));
    await page.route('**/*', async route => {
      const url = new URL(route.request().url());
      if (url.href === backend + '/audit/status') {
        checks++;
        if (!ready) return route.abort();
        return route.fulfill({ json: { freeAudit: true }, headers: { 'Access-Control-Allow-Origin': '*' } });
      }
      if (url.href === backend + '/audit') return route.fulfill({ contentType: 'text/html', body: '<h1>Audit form</h1>' });
      assert.equal(url.origin, site);
      const file = path.join(root, url.pathname === '/' ? 'index.html' : url.pathname);
      assert.ok(file.startsWith(root + path.sep));
      return route.fulfill({ path: file });
    });
    await page.goto(site);
    await page.waitForFunction(() => document.readyState === 'complete');
    const button = page.getByRole('button', { name: 'Try Free Website Audit' });
    assert.ok(await button.isDisabled());
    assert.ok(checks > 0);
    await page.getByText('Request Live Demo', { exact: true }).first().click();
    assert.ok(await page.locator('#live').isVisible());
    await page.locator('#live a').click();
    ready = true;
    await page.reload();
    await page.waitForSelector('#free-audit:enabled');
    await page.evaluate(() => document.fonts.ready);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), 0);
    ready = false;
    await button.click();
    await page.waitForSelector('#free-audit:disabled');
    assert.equal(new URL(page.url()).origin, site);
    ready = true;
    await page.reload();
    await button.click();
    await page.waitForURL(backend + '/audit');
    assert.deepEqual(errors, []);
    console.log(width, 'offline, live fallback, online, lost connection and recovery passed');
    await page.close();
  }
} finally { await browser.close(); }
