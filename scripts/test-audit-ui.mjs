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
    assert.ok(await page.locator('.scope').last().evaluate(el => el.getBoundingClientRect().bottom < innerHeight));
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor),
      colorScheme === 'dark' ? 'rgb(17, 21, 27)' : 'rgb(255, 255, 255)');
    await page.click('.priority');
    assert.equal(new URL(page.url()).hash, '#finding-1');
    await page.goto('/demo/report');
    await capture('summary');
    await page.locator('.coverage .areas').waitFor();
    // Every tool on every device is a line; on a phone the lines run down, and nothing leaves the screen.
    const marks = await page.locator('.lines .mk').evaluateAll(els => els.map(e => { const r = e.getBoundingClientRect(); return { left: Math.round(r.left), right: r.right, top: Math.round(r.top) }; }));
    assert.ok(marks.length >= 10 && marks.every(m => m.left >= 0 && m.right <= width + 1), 'a stop is off the screen');
    assert.equal(marks[0].left === marks[1].left, width <= 720, 'the lines run the wrong way');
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
    await first.locator('.ev ul').waitFor();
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
