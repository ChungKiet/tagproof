/** Pages that run away, by mistake or on purpose: an audit must end soon, close its browsers and say why in plain words. */
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { afterEach, describe, expect, it } from 'vitest';
import { audit } from '../../src/audit/audit.js';
import { launchChromium, watchPage } from '../../src/browser.js';

const servers: Server[] = [];
const serve = async (pages: (path: string) => { type?: string; body?: string; status?: number; location?: string }) => {
  const s = createServer((req, res) => {
    const p = pages(req.url ?? '/');
    res.writeHead(p.status ?? 200, { 'content-type': p.type ?? 'text/html', ...(p.location ? { location: p.location } : {}) });
    res.end(p.body ?? '');
  });
  await new Promise<void>((r) => s.listen(0, '127.0.0.1', r));
  servers.push(s);
  return `http://127.0.0.1:${(s.address() as AddressInfo).port}`;
};
afterEach(() => { for (const s of servers.splice(0)) { s.closeAllConnections(); s.close(); } });

const run = (url: string, settleMs = 300) => audit({ url, allowPrivate: true, settleMs, bannerWaitMs: 300, maxPages: 3, devices: ['desktop-chrome'] });

describe('sites that run away', () => {
  it('opens window after window', async () => {
    await expect(run(await serve(() => ({ body: '<h1>a</h1><script>setInterval(() => window.open("/x"), 20)</script>' })), 8000)).rejects.toThrow(/keeps opening new windows/);
  }, 60_000);

  it('is not a web page, or never arrives at one', async () => {
    await expect(run(await serve(() => ({ type: 'application/json', body: '{}' })))).rejects.toThrow(/did not answer with a web page/);
    await expect(run(await serve(() => ({ status: 302, location: '/' + Math.random() })))).rejects.toThrow(/in circles/);
  }, 60_000);

  it('is a shop behind a password', async () => {
    await expect(run(await serve((p) => (p === '/password' ? { body: '<h1>Opening soon</h1><form method="post" action="/password"><input type="password"></form>' } : { status: 302, location: '/password' })))).rejects.toThrow(/protected by a password/);
  }, 60_000);

  it.each([
    ['script never finishes', '<h1>a</h1><script>setTimeout(() => { for (;;); }, 100)</script>', /stops responding/],
    ['requests never end', '<h1>a</h1><script>setInterval(() => { for (let i = 0; i < 100; i++) new Image().src = "/i?" + Math.random(); }, 5)</script>', /thousands of requests/],
  ])('ends a visit whose %s', async (_name, body, reason) => {
    const url = await serve(() => ({ body }));
    const browser = await launchChromium(false, { contain: true });
    try {
      const context = await browser.newContext();
      const page = await context.newPage();
      const watch = watchPage(context, page, { silentMs: 1500, requests: 500 });
      await page.goto(url);
      await new Promise((r) => setTimeout(r, 1500));
      await expect(page.evaluate('document.title')).rejects.toThrow();
      expect(watch.reason).toMatch(reason);
    } finally { await browser.close(); }
  }, 30_000);

  it('still reports on the site when only one of its other pages is bad', async () => {
    const url = await serve((p) => (p === '/bad'
      ? { body: '<h1>bad</h1><script>setInterval(() => window.open("/x"), 20)</script>' }
      : { body: '<h1>ok</h1><a href="/bad">bad</a><a href="/good">good</a>' }));
    const { report } = await run(url);
    expect(report.pages.visited).toBeGreaterThanOrEqual(2);
    expect(report.limits.join(' ')).toMatch(/refused the audit or did not load/);
  }, 90_000);
});
