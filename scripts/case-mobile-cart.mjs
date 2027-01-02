/**
 * The case in docs/cases/mobile-cart.md, from nothing: a shop with one mistake is audited, repaired and audited again, by the
 * same command anybody else would use. It stops if the reports do not say what the page says, then takes the pictures and the
 * film from these two runs.
 *   npm run build && node scripts/case-mobile-cart.mjs [--check]      --check: no pictures and no film
 * The film needs ffmpeg.
 */
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { chromium } from 'playwright';
import { startServer } from '../demo-shop/server.mjs';

const PORT = 4311, OUT = 'docs/cases', dir = await mkdtemp(path.join(os.tmpdir(), 'tp-case-'));
const audit = (name, ...more) => new Promise((ok, no) => {
  const p = spawn(process.execPath, ['dist/cli.js', 'audit', `http://127.0.0.1:${PORT}`, '--allow-private', '--stub-libraries', '--out', path.join(dir, name), ...more], { stdio: 'inherit' });
  p.on('exit', (code) => (code === null || code > 1 ? no(new Error(`the audit ended with ${code}`)) : readFile(path.join(dir, name, 'audit.json'), 'utf8').then((s) => ok(JSON.parse(s)), no)));
});

let shop = await startServer({ port: PORT, only: 'mobile-cart' });
const before = await audit('before');
await shop.close();
shop = await startServer({ port: PORT, fixed: true });
const after = await audit('after', '--compare', path.join(dir, 'before', 'audit.json'));
await shop.close();

const errors = (r) => r.findings.filter((f) => f.severity === 'error' && !f.needsLook).map((f) => f.id).sort();
assert.deepEqual(errors(before), ['shop-missing-ga4-add_to_cart', 'shop-missing-meta-add_to_cart']);
for (const f of before.findings.filter((x) => errors(before).includes(x.id))) assert.deepEqual([...new Set(f.seen.map((s) => s.device))], ['phone'], 'only the phone');
assert.deepEqual(errors(after), []);
console.log('The reports say what the case says: 2 problems on the phone before, none after.');

if (!process.argv.includes('--check')) {
  const browser = await chromium.launch();
  const file = (name) => pathToFileURL(path.join(dir, name, 'audit.html')).href;
  for (const name of ['before', 'after']) {
    const p = await browser.newPage({ viewport: { width: 1200, height: 900 }, colorScheme: 'light' });
    await p.goto(file(name));
    await p.locator('.sheet').first().screenshot({ path: `${OUT}/mobile-cart-${name}.png` });
    await p.close();
  }

  // ---- the film: the two buttons as a visitor uses them, with what leaves the browser beside them; then the two reports
  const SIZE = { width: 1280, height: 720 };
  const context = await browser.newContext({ viewport: SIZE, colorScheme: 'light', recordVideo: { dir, size: SIZE } });
  const page = await context.newPage(), wait = (s) => page.waitForTimeout(s * 1000);
  const hits = [];
  await context.route(/google-analytics|googletagmanager|facebook|tiktok|doubleclick|googleadservices/, (r) => r.fulfill({ status: 200, contentType: 'text/javascript', body: '' }));
  page.on('request', (r) => {
    const u = new URL(r.url()), tool = /google-analytics/.test(u.host) ? 'GA4' : /facebook/.test(u.host) ? 'Meta Pixel' : '';
    if (!tool) return;
    const names = [u.searchParams.get('en') ?? u.searchParams.get('ev'), ...(r.postData() ?? '').split('\n').map((l) => new URLSearchParams(l).get('en'))].filter(Boolean);
    for (const name of names) hits.push([tool, name]);
  });
  const say = (text) => page.evaluate((t) => {
    let el = document.querySelector('#say');
    if (!el) { el = document.createElement('p'); el.id = 'say'; el.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:99;margin:0;padding:20px 40px;max-width:none;background:#000;color:#fff;font:700 25px/1.3 "Libre Franklin",Arial,sans-serif'; document.body.append(el); }
    el.textContent = t;
  }, text);
  const stage = async (title, width, height, scale) => {
    await page.goto(shop.url + '/robots.txt'); // an empty page of the same address, so that the frame shares nothing else
    await page.setContent(`<style>body{margin:0;background:#EDEDED;font:18px/1.5 Arial,sans-serif}h1{font-size:34px;margin:0 0 20px}.shop{position:absolute;left:40px;top:36px;width:${width * scale}px;height:${height * scale}px;border:2px solid #000;overflow:hidden;background:#fff}iframe{border:0;width:${width}px;height:${height}px;transform:scale(${scale});transform-origin:0 0}.told{position:absolute;left:${width * scale + 100}px;top:36px;right:40px}li{font:700 24px/1.9 Consolas,monospace;list-style:none}ul{padding:0;margin:0}.none{color:#D3200B;font-weight:700;font-size:26px}</style>
      <div class="shop"><iframe src="/product.html?id=p1"></iframe></div><div class="told"><h1>${title}</h1><p>What the browser sends when the button is pressed:</p><ul></ul></div>`);
    const frame = page.frameLocator('iframe');
    await frame.locator('h1').first().waitFor();
    const yes = frame.locator('#consent-accept, [data-testid=consent-accept]');
    if (await yes.count()) await yes.first().click();
    return frame;
  };
  const press = async (frame, button) => {
    await wait(2.5);
    hits.length = 0;
    await frame.locator(`[data-testid=${button}]`).hover();
    await wait(1);
    await frame.locator(`[data-testid=${button}]`).click();
    await wait(1.5);
    const cart = hits.filter(([, n]) => /add_?to_?cart/i.test(n)).map((h) => h.join('  '));
    await page.evaluate((list) => { const ul = document.querySelector('ul'); if (list.length) ul.innerHTML = list.map((x) => `<li>${x}</li>`).join(''); else ul.outerHTML = '<p class="none">Nothing. GA4 and Meta were not told.</p>'; }, cart);
    return cart;
  };

  shop = await startServer({ port: PORT, only: 'mobile-cart' });
  let f = await stage('On a computer', 900, 760, 0.72);
  await say('A demo shop. On a computer, "Add to cart" is told to GA4 and Meta.');
  assert.equal((await press(f, 'add-to-cart')).length, 2, 'the computer tells both tools');
  await wait(4);
  f = await stage('On a phone', 390, 760, 0.72);
  await say('A phone shows another button. The mug goes into the cart as before.');
  assert.equal((await press(f, 'add-to-cart-mobile')).length, 0, 'the phone tells nobody');
  await say('Nobody notices: the shop works, the order comes in, only the reports are short.');
  await wait(5);
  await shop.close();

  const sheet = async (name) => { await page.goto(file(name)); await page.evaluate(() => { document.documentElement.style.zoom = '0.72'; const t = document.querySelector('.sheet'); window.scrollTo(0, t.getBoundingClientRect().top + scrollY); }); };
  await page.goto(file('before'));
  await say('TagProof visits the shop from its address alone: tagproof audit shop.example.com');
  await wait(4.5);
  await sheet('before');
  await say('A black square: every tool was told, once. The empty one with the ring: on the phone, nobody was.');
  await wait(7);
  await page.evaluate(() => { document.documentElement.style.zoom = '0.9'; const p = document.querySelector('#finding-1'); p.closest('details').open = true; p.scrollIntoView(); });
  await say('Each problem says what it means and how to repair it.');
  await wait(6);
  await page.goto(shop.url.replace(/.*/, 'about:blank'));
  await page.setContent(`<style>body{margin:0;padding:70px 60px;font:22px/1.6 Consolas,monospace}h1{font:900 44px/1 Arial,sans-serif;margin:0 0 36px}p{margin:0;padding:8px 14px;white-space:pre}.a{background:#EDEDED;font-weight:700}.d{color:#D3200B;text-decoration:line-through}</style><h1>The repair</h1><p>// the button in the page</p><p>$('[data-testid=add-to-cart]').onclick = () =&gt; add(true);</p><p style="margin-top:20px">// the button at the bottom of a phone</p><p class="d">$('[data-testid=add-to-cart-mobile]').onclick = () =&gt; add(false);</p><p class="a">$('[data-testid=add-to-cart-mobile]').onclick = () =&gt; add(true);</p>`);
  await say('One line: the second button now runs the same tracking as the first.');
  await wait(6);
  await sheet('after');
  await say('Checked again, same product and pages: the square is black. No order was placed, so Purchase stays unchecked.');
  await wait(7);
  await context.close();
  await browser.close();
  const raw = await page.video().path();
  execFileSync('ffmpeg', ['-y', '-loglevel', 'error', '-i', raw, '-c:v', 'libx264', '-crf', '27', '-preset', 'slow', '-pix_fmt', 'yuv420p', '-movflags', '+faststart', '-an', `${OUT}/mobile-cart.mp4`]);
  console.log(`${OUT}/mobile-cart.mp4`, execFileSync('ffprobe', ['-v', 'error', '-show_entries', 'format=duration,size', '-of', 'csv=p=0', `${OUT}/mobile-cart.mp4`], { encoding: 'utf8' }).trim());
}
await rm(dir, { recursive: true, force: true });
