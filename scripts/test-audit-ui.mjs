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
    await page.getByRole('button', { name: 'Check my shop' }).click();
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
    // The answer and the start of the picture are on the first screen.
    assert.ok(await page.locator('h1').evaluate(el => el.getBoundingClientRect().bottom < innerHeight * .6));
    assert.ok(await page.locator('.told').evaluate(el => el.getBoundingClientRect().bottom < innerHeight));
    assert.match(await page.locator('.pr:visible').innerText(), /not checked/);
    assert.equal(await page.evaluate(() => getComputedStyle(document.body).backgroundColor),
      colorScheme === 'dark' ? 'rgb(23, 23, 23)' : 'rgb(255, 255, 255)');
    // A square leads to its point, which opens, without a script.
    await page.locator('.pr:visible a[href="#finding-4"]').last().click();
    assert.equal(new URL(page.url()).hash, '#finding-4');
    await page.locator('.point:has(#finding-4)[open]').waitFor();
    assert.ok(await page.locator('.point:has(#finding-4) h4').evaluate(el => { const r = el.getBoundingClientRect(); return r.top >= 0 && r.bottom < innerHeight; }), 'the point is off the screen');
    await page.evaluate(() => document.querySelectorAll('details').forEach(el => { el.open = true; }));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, 'an open part is too wide');
    await page.goto('/demo/report');
    await capture('summary');
    // A square for every step on every device; on a phone the steps run down, and nothing leaves the screen.
    const marks = await page.locator('.pr:visible .ptw').evaluateAll(els => els.map(e => { const r = e.getBoundingClientRect(); return { left: Math.round(r.left), right: r.right, top: Math.round(r.top) }; }));
    assert.ok(marks.length === 14 && marks.every(m => m.left >= 0 && m.right <= width + 1), 'a square is off the screen');
    assert.equal(marks[0].left === marks[2].left, width <= 760, 'the steps run the wrong way');
    // One by one: the tools of a square come apart, and go back together.
    await page.getByRole('button', { name: 'One by one' }).click();
    assert.equal(await page.locator('[data-apart=yes]').count(), 1);
    await capture('apart');
    await page.getByRole('button', { name: 'All together' }).click();
    assert.equal(await page.locator('[data-apart=yes]').count(), 0);
    const cards = page.locator('.rcard');
    assert.ok(await cards.count() > 1);
    // A square leads to its finding, and one finding is open at a time.
    await page.locator('.pr:visible [data-find]').last().click();
    await page.locator('#f-shop-missing-ga4-add_to_cart[open]').waitFor();
    assert.equal(await page.locator('.rcard[open]').count(), 1);
    await capture('issues');
    const first = cards.first();
    await first.locator(':scope > summary').click();
    await first.locator('.ev-r summary').focus();
    await page.keyboard.press('Enter');
    await first.locator('.ev-r ul').waitFor();
    const copy = first.locator('.ticket-tools button.btn');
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
