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

/** Ways to send an event that only comes into being while the page closes; `url` and `data` are given. */
const AT_THE_END: Record<string, string> = {
  fetch: `addEventListener('pagehide', () => fetch(url, { method: 'POST', body: data, keepalive: true }))`,
  'beacon kept since the page began': `const send = navigator.sendBeacon.bind(navigator); addEventListener('pagehide', () => send(url, data))`,
  'fetch kept since the page began': `const send = window.fetch; addEventListener('pagehide', () => send(url, { method: 'POST', body: data, keepalive: true }))`,
  'a blob': `addEventListener('pagehide', () => navigator.sendBeacon(url, new Blob([data], { type: 'text/plain' })))`,
  bytes: `addEventListener('pagehide', () => navigator.sendBeacon(url, new TextEncoder().encode(data)))`,
  image: `addEventListener('pagehide', () => { new Image().src = url + '&' + data; })`,
  XMLHttpRequest: `addEventListener('pagehide', () => { const x = new XMLHttpRequest(); x.open('POST', url); x.send(data); })`,
  visibilitychange: `document.addEventListener('visibilitychange', () => navigator.sendBeacon(url, data))`,
  unload: `addEventListener('unload', () => navigator.sendBeacon(url, data))`,
  'a frame': `const f = document.createElement('iframe'); document.documentElement.append(f); const send = f.contentWindow.fetch; addEventListener('pagehide', () => send(url, { method: 'POST', body: data, keepalive: true }))`,
};

let server: http.Server;
let base = '';
let clicks = 0;
/** Tracking requests that got out of the browser, counted where they would arrive. */
const leaked: string[] = [];
let saved = 0;
const pool = new BrowserPool();

beforeAll(async () => {
  server = http.createServer((q, r) => {
    const { pathname } = new URL(q.url!, 'http://x');
    if (pathname === '/g/collect') { leaked.push(q.url!); r.statusCode = 204; return void r.end(); }
    if (pathname === '/gtag/js') { r.setHeader('content-type', 'text/javascript'); return void r.end(TAG); }
    if (pathname === '/save-cart') { saved++; r.statusCode = 204; return void r.end(); }
    r.setHeader('content-type', 'text/html');
    const way = new URL(q.url!, 'http://x').searchParams.get('way');
    if (way) {
      const port = (server.address() as AddressInfo).port;
      const next = q.url!.includes('elsewhere') ? `http://localhost:${port}/thanks` : '/thanks';
      return void r.end(`<script>{ const url = new URL('/g/collect?v=2&tid=G-QUEUE123', location.href).href, data = 'en=add_to_cart&_ee=1';
        ${way === 'unreadable' ? "addEventListener('pagehide', () => navigator.sendBeacon(url, new Blob([new Uint8Array([1, 2, 3])])))" : AT_THE_END[way]};
        addEventListener('pagehide', () => navigator.sendBeacon('/save-cart', '1')); }</script><a id="buy" href="${next}">Buy</a>`);
    }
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
async function visit(steps: object[], device = 'desktop-chrome', more: object = {}) {
  leaked.length = 0; clicks = 0; saved = 0;
  const file = parseJourneys(JSON.stringify({ base_url: base, settle_ms: 300, ...more, journeys: [{ name: 'v', steps }] }), plan);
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
  const { issues, run } = await visit([{ goto: '/', expect: ['view'] }, { click: '#slow', expect: ['cart'] }], 'desktop-chrome', { settle_ms: 1500 });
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

const end = (way: string, more = '') => [{ goto: `/?way=${encodeURIComponent(way)}${more}` }, { click: '#buy', expect: ['cart'] }];
for (const device of ['desktop-chrome', 'iphone']) {
  it(`records and stops an event sent only while the page closes, however it is sent (${device})`, async () => {
    const wrong: Record<string, unknown> = {};
    for (const way of Object.keys(AT_THE_END)) {
      // Current Chromium no longer runs unload handlers: there the event is really not sent.
      const none = way === 'unload' && device === 'desktop-chrome';
      const { issues, sent } = await visit(end(way), device);
      const got = { sent, leaked: leaked.length, issues: issues.filter((i) => !i.startsWith('never_observed')), saved };
      if (JSON.stringify(got) !== JSON.stringify({ sent: none ? [] : ['1 add_to_cart'], leaked: 0, issues: none ? ['missing_event 1'] : [], saved: 1 })) wrong[way] = got;
    }
    expect(wrong).toEqual({});
  }, 60_000); // one visit for every way to send
}

it('records it as well when the next page is on another site', async () => {
  const { issues, sent, run } = await visit(end('fetch', '&elsewhere'));
  expect(run.steps[1].url).toContain('localhost');
  expect([sent, issues.filter((i) => !i.startsWith('never_observed')), leaked]).toEqual([['1 add_to_cart'], [], []]);
});

it('lets it through and still records it when hits may reach the vendors', async () => {
  const { sent } = await visit(end('fetch'), 'desktop-chrome', { block_vendor_requests: false });
  expect(sent).toEqual(['1 add_to_cart']);
  expect(leaked).toHaveLength(1);
});

it('does not call an event missing for certain when what the page sent at the end cannot be read', async () => {
  const { run } = await visit(end('unreadable'));
  const file = parseJourneys(JSON.stringify({ base_url: base, journeys: [{ name: 'v', steps: end('unreadable') }] }), plan);
  const { issues } = evaluate(plan, file, [run]);
  expect(issues.map((i) => `${i.severity} ${i.rule}`)).toEqual(['warning missing_event']);
  expect(issues[0].message).toContain('could not be read');
  expect(leaked).toEqual([]);
});
