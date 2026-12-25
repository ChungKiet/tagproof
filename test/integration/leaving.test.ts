import http from 'node:http';
import type { AddressInfo } from 'node:net';
import { afterAll, beforeAll, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { evaluate } from '../../src/rules/index.js';
import { BrowserPool, runJourney } from '../../src/runner.js';

/** Like GA4: events wait up to five seconds for company, and what is left goes out while the page closes. */
const TAG = `
  const queue = []; let timer;
  const flush = (closing) => { clearTimeout(timer); timer = 0; if (!queue.length) return;
    const url = '/g/collect?v=2&tid=G-QUEUE123', body = queue.splice(0).join('\\n');
    if (closing === 'beacon') navigator.sendBeacon(url, body); else fetch(url, { method: 'POST', body, keepalive: true }); };
  window.track = (name) => { dataLayer.push({ event: name }); queue.push('en=' + name + '&_ee=1&dl=' + encodeURIComponent(location.href)); timer = timer || setTimeout(flush, 5000); };
  addEventListener('pagehide', () => { queue.push('en=user_engagement'); flush(location.search ? 'beacon' : ''); });
  track('view_item');`;

let server: http.Server;
let base = '';
let clicks = 0;
/** Tracking requests that got out of the browser. */
const leaked: string[] = [];
const pool = new BrowserPool();

beforeAll(async () => {
  server = http.createServer((q, r) => {
    const { pathname } = new URL(q.url!, 'http://x');
    if (pathname === '/g/collect') { leaked.push(q.url!); r.statusCode = 204; return void r.end(); }
    if (pathname === '/gtag/js') { r.setHeader('content-type', 'text/javascript'); return void r.end(TAG); }
    r.setHeader('content-type', 'text/html');
    if (pathname === '/thanks') { clicks++; return void r.end('<h1>Thank you</h1>'); }
    if (pathname === '/file') { r.setHeader('content-disposition', 'attachment; filename="a.txt"'); return void r.end('a'); }
    r.end(`<script>window.dataLayer = [];</script><script src="/gtag/js?id=G-QUEUE123"></script>
      <a id="buy" href="/thanks" onclick="track('add_to_cart')">Buy</a>
      <a id="slow" href="#" onclick="track('add_to_cart'); setTimeout(() => location.href = '/thanks', 300)">Buy</a>
      <a id="file" href="/file">Size chart</a>`);
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
afterAll(async () => { await pool.close(); server.close(); });

const plan = parsePlan('name: t\nreport_unplanned: false\nevents:\n  - { id: view, destination: ga4, event: view_item }\n  - { id: cart, destination: ga4, event: add_to_cart }\n');
async function visit(steps: object[], device = 'desktop-chrome') {
  leaked.length = 0; clicks = 0;
  const file = parseJourneys(JSON.stringify({ base_url: base, settle_ms: 300, journeys: [{ name: 'v', steps }] }), plan);
  const run = await runJourney(file, file.journeys[0], device, pool, { plan });
  return { run, issues: evaluate(plan, file, [run]).issues.map((i) => `${i.rule} ${i.stepIndex}`), sent: run.hits.filter((h) => h.destination === 'ga4').map((h) => `${h.stepIndex} ${h.event}`) };
}

for (const device of ['desktop-chrome', 'iphone']) {
  it(`sees an event of a click that opens the next page, clicks once and lets nothing out (${device})`, async () => {
    const { issues, sent, run } = await visit([{ goto: '/', expect: ['view'] }, { click: '#buy', expect: ['cart'] }], device);
    expect(issues).toEqual([]);
    expect(sent).toEqual(['0 view_item', '1 add_to_cart']);
    expect(run.steps[1].url).toContain('/thanks');
    expect(clicks).toBe(1);
    expect(leaked).toEqual([]);
  });
}

it('waits for a page change that a script starts a little later', async () => {
  const { issues, run } = await visit([{ goto: '/', expect: ['view'] }, { click: '#slow', expect: ['cart'] }]);
  expect(issues).toEqual([]);
  expect(run.steps[1].url).toContain('/thanks');
});

it('gives events still in the queue to the step they happened in, not to the page opened next', async () => {
  const { sent } = await visit([{ goto: '/' }, { goto: '/thanks' }]);
  expect(sent).toEqual(['0 view_item']);
  expect(leaked).toEqual([]);
});

it('drops what a closing page sends by beacon, and goes on after a download', async () => {
  const { run } = await visit([{ goto: '/?beacon' }, { click: '#file' }, { goto: '/thanks' }]);
  expect(run.steps.map((s) => s.ok)).toEqual([true, true, true]);
  expect(leaked).toEqual([]);
});
