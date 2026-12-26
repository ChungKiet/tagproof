// Start a local server with -public-audit, then run node scripts/test-audit-ui.mjs http://127.0.0.1:8080
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { chromium } from 'playwright';

const baseURL = process.argv[2] || 'http://127.0.0.1:8080';
const output = process.argv[3];
if (output) await mkdir(output, { recursive: true });
const browser = await chromium.launch();
try {
  for (const width of [1440, 360, 320]) for (const colorScheme of ['light', 'dark']) {
    const page = await browser.newPage({ baseURL, colorScheme, viewport: { width, height: width > 720 ? 900 : 800 } });
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.setDefaultTimeout(5000);
    // Exercise both paths without touching the user's clipboard.
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { value: { async writeText(text) {
        if (window.blockCopy) throw new Error('Blocked');
        window.copiedText = text;
      } } });
    });
    const capture = async name => {
      await page.evaluate(() => document.fonts.ready);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, name);
      if (output && width !== 320) await page.screenshot({ path: output + '/' + name + '-' + width + '-' + colorScheme + '.png' });
    };
    for (const path of ['/', '/start', '/audit']) {
      assert.equal((await page.goto(path)).status(), 200);
      await capture(path.slice(1) || 'projects');
      if (path === '/' && width >= 1100) {
        const toggle = page.locator('.rail-toggle');
        await toggle.click();
        await page.reload();
        assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
        await toggle.click();
        assert.equal(await toggle.getAttribute('aria-expanded'), 'true');
      }
    }
    await page.fill('#audit-url', 'bad url');
    await page.getByRole('button', { name: 'Check my site' }).click();
    await page.locator('#audit-err').waitFor();
    assert.equal(await page.inputValue('#audit-url'), 'bad url');
    await page.goto('/projects/new');
    await capture('setup');
    const name = await page.locator('#name').boundingBox();
    const submit = await page.locator('[name=and_scan]').boundingBox();
    if (width <= 720) assert.ok(name.y < submit.y && name.y < 800);
    await page.click('.setup-nav a[href="#review"]');
    assert.ok(await page.locator('#review').evaluate(el => el.getBoundingClientRect().top < innerHeight));
    await page.goto('/demo/orders');
    await capture('orders');
    assert.match(await page.locator('.lede').innerText(), /Simulated data/);
    assert.doesNotMatch(await page.locator('body').innerText(), /Missing revenue:|Real orders/);
    await page.goto('/audit/example');
    await capture('example');
    assert.ok(await page.locator('.verdict .scope').last().evaluate(el => el.getBoundingClientRect().bottom < innerHeight));
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor),
      colorScheme === 'dark' ? 'rgb(11, 11, 14)' : 'rgb(244, 243, 238)');
    await page.click('.priority');
    assert.equal(new URL(page.url()).hash, '#finding-1');
    await page.goto('/demo/report');
    await capture('summary');
    await page.click('.coverage summary');
    await page.locator('.coverage .areas').waitFor();
    await page.click('.audit-jump');
    await capture('issues');
    const cards = page.locator('.audit-issues > details:visible');
    const total = await cards.count();
    assert.ok(total > 1);
    await page.click('[data-kind=look]');
    assert.ok(await cards.count() > 0);
    assert.equal(await cards.count(), await page.locator('.audit-issues > .look').count());
    await page.fill('.issue-search input', 'missing-search-term-000');
    assert.equal(await cards.count(), 0);
    await page.click('.clear-issues');
    assert.equal(await cards.count(), total);
    await page.fill('.issue-search input', 'G-DEMO12345');
    assert.ok(await cards.count() > 0 && await cards.count() < total);
    await page.click('.audit-jump');
    const first = cards.first();
    await first.locator('.ev summary').focus();
    await page.keyboard.press('Enter');
    assert.ok(await first.locator('.ev ul').isVisible());
    const copy = first.locator('.ticket-tools button');
    await copy.click();
    const issue = await page.evaluate(() => window.copiedText);
    for (const part of ['Expected:', 'Actual:', 'Steps to repeat:', 'How to fix:', 'Close when:']) assert.ok(issue.includes(part), part);
    assert.doesNotMatch(issue, /@[a-z]/i);
    await page.evaluate(() => { window.blockCopy = true; });
    await copy.click();
    assert.equal(await first.locator('textarea').inputValue(), issue);
    const override = colorScheme === 'dark' ? 'light' : 'dark';
    await page.context().addCookies([{ name: 'tagproof_theme', value: override, url: baseURL }]);
    await page.goto('/audit/example');
    assert.equal(await page.locator('html').getAttribute('data-theme'), override);
    assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme), override);
    assert.deepEqual(errors, []);
    await page.context().close();
    console.log(width, colorScheme, 'passed');
  }
} finally {
  await browser.close();
}
