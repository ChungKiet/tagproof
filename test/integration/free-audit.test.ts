import { createServer, type Server } from 'node:http';
import { chromium } from 'playwright';
import { expect, test } from 'vitest';
import { noTags } from '../fixtures/stores.js';
import { audit } from '../../src/audit/audit.js';
import { restrictNavigation } from '../../src/browser.js';

test('free audits can still visit an approved store on both devices', async () => {
  const store = await noTags();
  try {
    const { report } = await audit({
      url: store.url, sameOrigin: true, allowPrivate: true, stubLibraries: true,
      settleMs: 350, bannerWaitMs: 600, maxPages: 3,
    });
    expect(report.origin).toBe(new URL(store.url).origin);
    expect(report.devices).toHaveLength(2);
    expect(report.visits.every(visit => visit.steps[0]?.ok)).toBe(true);
    expect(report.visits.every(visit => visit.steps.every(step => !step.screenshot))).toBe(true);
  } finally { await store.close(); }
}, 90000);

async function listen(server: Server) {
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('No local port');
  return 'http://127.0.0.1:' + address.port;
}

test('free audit stays on the approved storefront through redirects', async () => {
  let visits = 0;
  const other = createServer((_req, res) => { visits++; res.end('other'); });
  const destination = await listen(other);
  const shop = createServer((req, res) => {
    if (req.url === '/ok') return res.end('approved');
    res.writeHead(302, { Location: req.url === '/external' ? destination : '/ok' });
    res.end();
  });
  const origin = await listen(shop);
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext({ serviceWorkers: 'block' });
    await context.route('**/*', route => route.continue());
    const page = await context.newPage();
    await restrictNavigation(page, origin);
    await page.goto(origin, { timeout: 5000 });
    expect(await page.textContent('body')).toBe('approved');
    await expect(page.goto(origin + '/external', { timeout: 5000 })).rejects.toThrow(/BLOCKED_BY_CLIENT|ERR_FAILED|ERR_ABORTED/);
    expect(visits).toBe(0);
  } finally {
    await browser.close();
    shop.close();
    other.close();
  }
});
