/**
 * Makes an account in a real browser: the form, the mail, the link, the first check, and the end of the account. Starts its
 * own server and an inbox that keeps what it is sent. No other site is opened: shop.example does not exist.
 *   node scripts/test-signup-ui.mjs [server binary] [screenshot directory] [axe.min.js]
 */
import { spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { createServer } from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { chromium } from 'playwright';

const [bin = 'dist/tagproof-server', shots, axeFile] = process.argv.slice(2);
const PORT = 8089, MAIL = 2589, B = `http://127.0.0.1:${PORT}`, PASSWORD = 'four plain words here';
const check = (ok, what) => { if (!ok) throw new Error(what); console.log(`✓ ${what}`); };
const until = async (what, f, ms = 60_000) => { for (const end = Date.now() + ms; Date.now() < end;) { const v = await f(); if (v) return v; await new Promise((r) => setTimeout(r, 200)); } throw new Error(`waited in vain: ${what}`); };

const mails = [];
const inbox = createServer((c) => {
  let buf = '', body = null; c.on('error', () => undefined); c.write('220 inbox\r\n');
  c.on('data', (d) => { buf += d; for (let i; (i = buf.indexOf('\r\n')) >= 0;) { const l = buf.slice(0, i); buf = buf.slice(i + 2);
    if (body !== null) { if (l === '.') { mails.push(body.replace(/=\n/g, '').replace(/=3D/g, '=')); body = null; c.write('250 ok\r\n'); } else body += `${l}\n`; continue; }
    if (/^DATA/i.test(l)) { body = ''; c.write('354 go\r\n'); } else if (/^QUIT/i.test(l)) { c.write('221 bye\r\n'); c.end(); } else c.write('250 ok\r\n'); } });
}).listen(MAIL, '127.0.0.1');

const data = await mkdtemp(path.join(os.tmpdir(), 'tp-signup-'));
const env = { ...process.env, TAGPROOF_API_TOKEN: 'only-for-this-test', TAGPROOF_SMTP_HOST: '127.0.0.1', TAGPROOF_SMTP_PORT: String(MAIL), TAGPROOF_SMTP_FROM: 'tagproof@example.com' };
const server = spawn(path.resolve(bin), ['-addr', `127.0.0.1:${PORT}`, '-cli', 'dist/cli.js', '-data', data, '-public-audit', '-signup'], { env, stdio: 'ignore' });
const browser = await chromium.launch();
try {
  await until('server', () => fetch(`${B}/healthz`).then((r) => r.ok, () => false), 20_000);
  const page = await (await browser.newContext()).newPage();
  const look = async (name) => {
    for (const [width, colorScheme] of [[1280, 'light'], [1280, 'dark'], [360, 'dark'], [320, 'light']]) {
      await page.setViewportSize({ width, height: 860 }); await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
      const wide = await page.evaluate(async (w) => { const now = () => document.documentElement.scrollWidth; for (let i = 0; i < 20 && (innerWidth !== w || now() > w); i++) await new Promise((r) => setTimeout(r, 50)); return now(); }, width);
      if (wide > width) throw new Error(`${name}: ${wide} px wide on a screen of ${width}`);
      const low = await page.locator('main :is(input:not([type=hidden],[type=checkbox]), .btn):visible').evaluateAll((all) => all.filter((e) => e.getBoundingClientRect().height < 40).map((e) => `${e.id || e.innerText} ${Math.round(e.getBoundingClientRect().height)}`));
      if (low.length) throw new Error(`${name} at ${width} px: too low to touch: ${low}`);
      if (axeFile) {
        await page.evaluate(await readFile(axeFile, 'utf8'));
        const bad = await page.evaluate(async () => (await globalThis.axe.run(document, { runOnly: ['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa'] })).violations.map((v) => `${v.id}: ${v.nodes[0].html}`));
        if (bad.length) throw new Error(`${name} at ${width} px ${colorScheme}: ${bad.join('\n')}`);
      }
      if (shots) await page.screenshot({ path: path.join(shots, `signup-${name}-${width}-${colorScheme}.png`), fullPage: true });
    }
    await page.setViewportSize({ width: 1280, height: 860 }); await page.emulateMedia({ colorScheme: 'light', reducedMotion: 'reduce' });
  };

  await page.goto(B);
  await page.getByRole('link', { name: 'Sign up' }).click();
  await page.fill('#email', 'ann@shop.example'); await page.fill('#site', 'my shop'); await page.keyboard.press('Enter');
  await page.getByText('is not a web address').waitFor();
  check(await page.locator('.plate .email.given').count() === 1 && await page.locator('.plate .site.given').count() === 0, 'only what is right fills its film');
  await page.fill('#site', '127.0.0.1'); await page.keyboard.press('Enter');
  await page.getByText('Only sites on the public internet').waitFor();
  check(await page.inputValue('#email') === 'ann@shop.example', 'a wrong address of the site is said next to it, and nothing typed is lost');
  await look('form');
  await page.fill('#site', 'shop.example'); await page.keyboard.press('Enter');
  await page.getByRole('heading', { name: 'Look into your inbox' }).waitFor();
  await look('sent');
  await page.getByRole('button', { name: 'Check the address' }).click();
  await page.getByRole('heading', { name: 'Create an account' }).waitFor();
  check(await page.inputValue('#email') === 'ann@shop.example' && /shop\.example/.test(await page.inputValue('#site')), 'the way back from the inbox keeps what was typed');
  const mail = await until('mail', () => mails[0]);
  const link = /http:\/\/127\.0\.0\.1:\d+\/signup\/[\w.-]+/.exec(mail)[0];
  check(!mail.includes('shop.example/'), 'a mail with a link arrives');
  await page.goto(link);
  await page.fill('#password', 'four '); await page.keyboard.press('Enter');
  await page.getByText('Use at least 10 characters').waitFor();
  check((await page.locator('.plate .password strong').innerText()) === '5 of 10 characters', 'the film of the password rises with what is typed');
  await page.getByRole('button', { name: 'Show password' }).click();
  check(await page.getAttribute('#password', 'type') === 'text' && await page.getByRole('button', { name: 'Hide password' }).innerText() === 'Hide', 'the password can be shown');
  await look('password');
  await page.fill('#password', PASSWORD); await page.keyboard.press('Enter');
  await page.waitForURL(/\/audits\/1\/ready/);
  await page.getByRole('heading', { name: 'Your account is ready' }).waitFor();
  check(await page.locator('.plate.complete .fl.given').count() === 3, 'all three films are in register once the account is there');
  await look('ready');
  await page.getByRole('link', { name: 'Watch the check' }).click();
  await page.waitForURL(/\/audits\/1$/);
  check(await page.getByText('shop.example').count() > 0, 'the password opens a workspace of their own, and the first check is there');
  await until('the first check', async () => { await page.goto(`${B}/audits/1`); return await page.locator('[data-live]').count() === 0; });
  await look('first');
  await page.goto(`${B}/audits/1/ready`);
  check(new URL(page.url()).pathname === '/audits/1', 'once the check is over, its result opens instead');
  await page.goto(`${B}/account`); await page.getByText('Delete the account').click();
  await look('account');
  await page.fill('#bye', PASSWORD); await page.keyboard.press('Enter');
  await page.getByText('Your account is deleted').waitFor();
  await look('deleted');
  await page.goto(`${B}/audits/1`);
  check(new URL(page.url()).pathname === '/login', 'after deleting the account nothing opens any more');
  await page.goto(`${B}/signup/x.y`);
  await page.getByRole('heading', { name: 'This link no longer works' }).waitFor();
  await look('over');
} finally {
  await browser.close(); inbox.close();
  await new Promise((r) => { if (server.exitCode !== null) r(); else { server.on('exit', r); server.kill(); } });
  await rm(data, { recursive: true, force: true, maxRetries: 10, retryDelay: 500 }).catch(() => undefined);
}
process.exit(0);
