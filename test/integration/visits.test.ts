/** Two visits at the same time find what one after the other finds, and an order is always alone. */
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { scan, type ScanOptions } from '../../src/scan.js';

let server: Server, base = '';
const ga = (event: string) => `<script>new Image().src='https://www.google-analytics.com/g/collect?v=2&tid=G-A1&cid=1.1&en=${event}'</script>`;
// The second page forgets its event on phones and sends a cookie of this visitor along, which no other visit may see.
const PAGES: Record<string, string> = {
  '/': `${ga('page_view')}<script>document.cookie='who='+Math.random()+';path=/'</script>`,
  '/second': `<script>if(!/Mobile/.test(navigator.userAgent))new Image().src='https://www.google-analytics.com/g/collect?v=2&tid=G-A1&cid=1.1&en=view_item'</script>`,
  '/buy': ga('purchase'),
};
beforeAll(async () => {
  server = createServer((q, r) => { r.writeHead(200, { 'content-type': 'text/html' }).end(`<!doctype html><link rel="icon" href="data:,">${PAGES[q.url!] ?? ''}`); });
  await new Promise<void>((ok) => server.listen(0, '127.0.0.1', ok));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
afterAll(() => server.close());

const plan = parsePlan('name: p\nevents: [{id: page, destination: ga4, event: page_view}, {id: item, destination: ga4, event: view_item}]');
const visit = (name: string, more = {}) => ({ name, steps: [{ goto: '/', expect: ['page'] }, { goto: '/second', expect: ['item'] }], ...more });
const files = () => parseJourneys(JSON.stringify({ base_url: base, settle_ms: 700, late_events_ms: 300, devices: ['desktop-chrome', 'iphone'], journeys: [visit('A'), { name: 'Order', places_order: true, steps: [{ goto: '/buy' }] }, visit('B')] }), plan);
const run = async (opts: ScanOptions) => {
  const r = await scan(plan, files(), { allowOrders: true, ...opts });
  const times = r.runs.map((x) => ({ name: `${x.journey} ${x.device}`, from: x.steps[0].at!, to: x.steps.at(-1)!.at! + x.steps.at(-1)!.durationMs }));
  const together = times.map((a) => times.filter((b) => b !== a && b.from < a.to && a.from < b.to).map((b) => b.name));
  return { names: times.map((t) => t.name), together, issues: r.issues.map((i) => [i.rule, i.journey, i.device, i.stepIndex, i.message]), coverage: r.coverage };
};

describe('visits at the same time', () => {
  it('give the same report in the same order, and the order is placed alone', async () => {
    const one = await run({ visitsAtOnce: 1 }), two = await run({});
    expect(one.together.flat()).toEqual([]);
    expect(two.together).toEqual([['A iphone'], ['A desktop-chrome'], [], ['B iphone'], ['B desktop-chrome']]);
    expect(one.names).toEqual(['A desktop-chrome', 'A iphone', 'Order desktop-chrome', 'B desktop-chrome', 'B iphone']);
    expect({ ...two, together: [] }).toEqual({ ...one, together: [] });
    expect(one.issues.filter((i) => i[0] === 'missing_event').map((i) => `${i[1]} ${i[2]}`)).toEqual(['A iphone', 'B iphone']);
  }, 120_000);

  it('end together when a browser cannot be started', async () => {
    const broken = { ...files(), devices: ['desktop-chrome', 'no such device'] };
    await expect(scan(plan, broken, { allowOrders: true })).rejects.toThrow(/no such device/i);
  }, 60_000);
});
