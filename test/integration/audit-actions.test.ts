import { createServer } from 'node:http';
import { expect, it } from 'vitest';
import { audit } from '../../src/audit/audit.js';
import { renderAuditHtml, renderAuditMarkdown } from '../../src/audit/report.js';

it('checks clicks in isolation, without following signup or sending forms', async () => {
  const received: string[] = [];
  const server = createServer((req, res) => {
    if (req.method !== 'GET' || req.url === '/register') received.push(req.method + ' ' + req.url);
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
    res.end(`<!doctype html><html><body>
      <a href="/register" onclick="fetch('/signup',{method:'POST'})">Start free</a>
      <a href="#demo" onclick="fetch('https://www.google-analytics.com/g/collect?v=2&tid=G-TEST123&en=demo_click')">Try Interactive Demo</a>
      <button type="button" onclick="window.dataLayer.push({event:'live_demo_open'})">Request a live demo</button>
      <button type="button" hidden>Book now</button><button type="button">Contact Alice@example.com</button>
      <form action="/unsafe" method="post"><button type="button">Get a quote</button></form>
      <script>window.dataLayer=window.dataLayer||[]</script>
      </body></html>`);
  });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const addr = server.address();
    if (!addr || typeof addr === 'string') throw Error('test server');
    const { report } = await audit({ url: 'http://127.0.0.1:' + addr.port, allowPrivate: true, stubLibraries: true,
      maxPages: 0, devices: ['desktop-chrome', 'android'], bannerWaitMs: 100, settleMs: 350 });
    expect(received).toEqual([]);
    const profile = report.profile!;
    expect(profile.type).toBe('Software / SaaS');
    expect(profile.buttons).toHaveLength(6);
    for (const device of ['computer', 'phone']) {
      const statuses = profile.buttons.filter(b => b.device === device).map(b => [b.kind, b.status]);
      expect(statuses).toEqual([['signup', 'unseen'], ['demo', 'seen'], ['request', 'review']]);
    }
    expect(report.findings.map(f => f.id)).not.toContain('no-tracking');
    expect(JSON.stringify(profile)).not.toContain('Alice');
    expect(report.limits.join(' ')).not.toContain('test order');
    for (const text of [renderAuditHtml(report), renderAuditMarkdown(report).replaceAll('\\_', '_')]) {
      expect(text).toContain('Software / SaaS');
      expect(text).toContain('GA4 · demo_click');
      expect(text).toContain('signup_click');
    }
  } finally {
    server.closeAllConnections();
    server.close();
  }
}, 60_000);
