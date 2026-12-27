/**
 * A scan of the service opens a site with browsers that stand in our network. Whatever the site does, they reach public
 * addresses only. The public site here is a made-up name; the guard is told that it is at 127.0.0.2, and that this one
 * address is public. The rule about addresses itself is tested in audit.test.ts.
 */
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { firefox, webkit } from 'playwright';
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('node:dns/promises', () => ({ lookup: async (host: string) => {
  const address = { 'shop.example': '127.0.0.2', 'inside.example': '127.0.0.1', localhost: '127.0.0.1' }[host];
  if (!address) throw Object.assign(new Error(`getaddrinfo ENOTFOUND ${host}`), { code: 'ENOTFOUND' });
  return [{ address, family: 4 }];
} }));
vi.mock('node:net', async (original) => {
  const net = await original<typeof import('node:net')>();
  class BlockList extends net.BlockList {
    override check(address: never, type?: never): boolean { return address !== '127.0.0.2' && super.check(address, type); }
  }
  return { ...net, BlockList, default: { ...net, BlockList } };
});
const { scan } = await import('../../src/scan.js');
const { parseJourneys, parsePlan } = await import('../../src/config.js');

const listen = (s: Server, host: string) => new Promise<number>((r) => s.listen(0, host, () => r((s.address() as AddressInfo).port)));
let shop: Server, inside: Server, port = 0, secret = 0;
const reached: string[] = [];
const PAGES: Record<string, string> = {
  '/': '<h1>shop</h1><a id="in" href="/in">in</a><script>window.dataLayer=[];dataLayer.push({event:"ready"})</script>',
  '/parts': '<h1>parts</h1><img src="http://127.0.0.1:SECRET/img"><iframe src="http://localhost:SECRET/frame"></iframe><script>for (const h of ["127.0.0.1","localhost","inside.example","[::1]","2130706433"]) fetch("http://"+h+":SECRET/fetch",{mode:"no-cors"}).catch(()=>{});new WebSocket("ws://127.0.0.1:SECRET/ws")</script>',
  '/flood': '<h1>flood</h1><script>window.dataLayer=[];const x="x".repeat(20000);setInterval(() => { for (let i = 0; i < 200; i++) dataLayer.push({ event: "e" + i, x }); }, 10)</script>',
  '/loop': '<h1>loop</h1><script>setInterval(() => window.open("/"), 20)</script>',
};
beforeAll(async () => {
  inside = createServer((q, r) => { reached.push(`${q.headers.host}${q.url}`); r.writeHead(200, { 'content-type': 'text/html' }).end('<h1>SECRET ADMIN</h1><script>window.dataLayer=[];dataLayer.push({event:"ready"})</script>'); });
  secret = await listen(inside, '127.0.0.1');
  shop = createServer((q, r) => {
    const to = { '/ip': '127.0.0.1', '/in': '127.0.0.1', '/name': 'localhost', '/dns': 'inside.example' }[q.url ?? ''];
    if (to) r.writeHead(302, { location: `http://${to}:${secret}/admin` }).end();
    else if (q.url === '/tls') r.writeHead(302, { location: `https://127.0.0.1:${secret}/admin` }).end();
    else r.writeHead(200, { 'content-type': 'text/html' }).end((PAGES[q.url ?? ''] ?? '<h1>page</h1>').replaceAll('SECRET', String(secret)));
  });
  port = await listen(shop, '127.0.0.2');
});
afterAll(() => { for (const s of [shop, inside]) { s.closeAllConnections(); s.close(); } });
beforeEach(() => { reached.length = 0; });

const plan = parsePlan('name: p\nevents:\n  - id: ready\n    destination: datalayer\n    event: ready\n');
const visit = (steps: string, device: string, base = `http://shop.example:${port}`) =>
  scan(plan, parseJourneys(`base_url: ${base}\nsettle_ms: 300\ndevices: [${device}]\njourneys:\n  - name: J\n    steps:\n${steps}`, plan), { publicOnly: true });

const DEVICES = ['desktop-chrome', ...(existsSync(webkit.executablePath()) ? ['iphone'] : []), ...(existsSync(firefox.executablePath()) ? ['desktop-firefox'] : [])];

describe.each(DEVICES)('a scan with %s', (device) => {
  it('works on a public site, and its page cannot look around in our network', async () => {
    const r = await visit('      - { goto: /, expect: [ready] }\n      - goto: /parts\n      - wait: 700\n', device);
    expect(r.issues).toEqual([]);
    expect(r.summary.passed).toBe(true);
    expect(reached).toEqual([]);
  }, 60_000);

  it.each([['/ip', '127.0.0.1'], ['/name', 'localhost'], ['/dns', 'inside.example'], ['/tls', '127.0.0.1']])('stops when %s forwards to a private address', async (page, host) => {
    const r = await visit(`      - { goto: ${page}, expect: [ready] }\n      - goto: /\n`, device);
    expect(reached).toEqual([]);
    expect(r.summary.passed).toBe(false);
    expect(r.runs[0].steps).toHaveLength(1);
    expect(r.runs[0].steps[0].error).toContain(`led to ${host} is a private or local address`);
    expect(JSON.stringify(r)).not.toContain('SECRET ADMIN');
  }, 60_000);

  it('does not take a site that is gone for an empty page', async () => {
    for (const base of ['http://gone.example/', `http://shop.example:1/`]) {
      const r = await visit('      - { goto: /, expect: [ready] }\n', device, base);
      expect(r.summary.status, base).toBe('incomplete');
      expect(r.runs[0].steps[0].ok, base).toBe(false);
    }
  }, 60_000);

  it('stops when a click leads there', async () => {
    const r = await visit('      - goto: /\n      - { click: "#in", expect: [ready] }\n', device);
    expect(reached).toEqual([]);
    expect(r.runs[0].steps.map((s) => s.ok)).toEqual([true, false]);
    expect(r.runs[0].steps[1].error).toContain('private or local address');
  }, 60_000);
});

it('refuses a private site before any browser starts', async () => {
  for (const base of [`http://127.0.0.1:${secret}`, `http://inside.example:${secret}`, 'http://[::1]/', 'http://169.254.169.254/']) await expect(visit('      - goto: /\n', 'desktop-chrome', base)).rejects.toThrow(/base_url: .* is a private or local address/);
  await expect(visit('      - goto: /\n', 'desktop-chrome', 'file:///etc/')).rejects.toThrow(/only http and https/);
  expect(reached).toEqual([]);
});

it('opens no file of this computer, however the address is written', async () => {
  const dir = mkdtempSync(path.join(tmpdir(), 'tp-file-')), file = path.join(dir, 'key.html');
  writeFileSync(file, '<title>SECRET KEY</title>');
  const url = pathToFileURL(file).href;
  try {
    for (const to of [url, `/${url}`, ` ${url}`, url.replace('file', 'FILE'), `view-source:${url}`, 'data:text/html,x']) {
      for (const publicOnly of [true, false]) {
        const yaml = `base_url: ${publicOnly ? `http://shop.example:${port}` : `http://127.0.0.1:${port}`}\nsettle_ms: 0\ndevices: [desktop-chrome]\njourneys:\n  - name: J\n    steps:\n      - goto: ${JSON.stringify(to)}\n`;
        const r = await scan(plan, parseJourneys(yaml, plan), { publicOnly });
        expect(r.runs[0].steps[0], to).toMatchObject({ ok: false, error: expect.stringContaining('Only http and https addresses can be opened') });
        expect(JSON.stringify(r)).not.toContain('SECRET KEY');
      }
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
}, 60_000);

it.each([['/loop', 'keeps opening new windows'], ['/flood', 'sends tracking data without stopping']])('ends a visit whose page runs away, in words: %s', async (page, why) => {
  const r = await visit(`      - goto: ${page}\n      - wait: 20000\n`, 'desktop-chrome');
  expect(r.runs[0].steps.at(-1)!.error).toBe(`The page ${why}, so the visit was ended`);
  expect(r.summary.passed).toBe(false);
  expect(JSON.stringify(r).length).toBeLessThan(50 * 1024 * 1024);
}, 60_000);
