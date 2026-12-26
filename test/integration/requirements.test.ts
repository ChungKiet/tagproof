/** The verdict of whole scans, and orders only when they are allowed. The shop counts the orders it gets. */
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { spawn } from 'node:child_process';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';
import { draftPlan, type PlanChoices } from '../../src/audit/plan-draft.js';
import type { AuditReport } from '../../src/audit/types.js';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { renderHtml } from '../../src/report/html.js';
import { renderJunit } from '../../src/report/junit.js';
import { renderMarkdown } from '../../src/report/markdown.js';
import { scan, type ScanOptions } from '../../src/scan.js';

let server: Server, base = '', orders = 0;
const ga = (event: string) => `<script>new Image().src='https://www.google-analytics.com/g/collect?v=2&tid=G-A1&cid=1.1&en=${event}'</script>`;
const PAGES: Record<string, string> = {
  '/': ga('page_view'), '/silent': 'nothing is sent here', '/checkout': `${ga('begin_checkout')}<form method="post" action="/order"><button>Pay now</button></form><form method="post" action="/answer"><button>Pay here</button></form>`,
  '/covered': '<form method="post" action="/order"><button>Pay now</button></form><div style="position:fixed;inset:0;background:#fff8">Newsletter</div>',
  '/thanks': `<script>if(!sessionStorage.o){sessionStorage.o=1;new Image().src='https://www.google-analytics.com/g/collect?v=2&tid=G-A1&cid=1.1&en=purchase&ep.transaction_id=T1&epn.value=5&cu=EUR&pr1=idA~nmShirt~pr5~qt1'}</script>`,
};
beforeAll(async () => {
  server = createServer((q, r) => {
    if (q.method === 'POST') {
      orders++;
      if (q.url === '/order') return void r.writeHead(303, { location: '/thanks' }).end();
      return void r.writeHead(200, { 'content-type': 'text/html' }).end(PAGES['/thanks']);
    }
    r.writeHead(200, { 'content-type': 'text/html' }).end(`<!doctype html><link rel="icon" href="data:,">${PAGES[q.url!] ?? ''}`);
  });
  await new Promise<void>((ok) => server.listen(0, '127.0.0.1', ok));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
afterAll(() => server.close());
beforeEach(() => { orders = 0; });

const step = (role: string, action: object) => ({ name: role, role, action, ok: true, url: '', hits: [], trackers: [] });
/** An audit whose visits got as far as said. */
const audited = (visits: Record<string, string | false>) => ({ origin: base, tools: [], visits: Object.entries(visits).map(([device, checkout]) => ({ name: 'Visits the site', device, steps: [step('home', { goto: '/' }), ...(checkout ? [step('checkout', { goto: checkout })] : [])] })) }) as unknown as AuditReport;
function made(visits: Record<string, string | false>, choices: PlanChoices) {
  const { result, errors } = draftPlan(audited(visits), { consent: 'none', ...choices });
  expect(errors).toEqual([]);
  const plan = parsePlan(result!.plan);
  return { plan, journeys: { ...parseJourneys(result!.journeys, plan), settle_ms: 100, late_events_ms: 400, vendor_scripts: 'stub' as const }, result: result! };
}
const check = (visits: Record<string, string | false>, choices: PlanChoices, opts: ScanOptions = {}) => { const m = made(visits, choices); return scan(m.plan, m.journeys, opts); };
const table = (r: Awaited<ReturnType<typeof scan>>) => r.coverage.flatMap((c) => (c.devices ?? []).map((d) => `${c.planEvent.replace('ga4.', '')} ${d.device} ${d.status}`));

describe('the verdict on requirements', () => {
  it('is not a pass when the required step was never reached (audit up to the home page)', async () => {
    const r = await check({ computer: false }, { actions: ['begin_checkout'] });
    expect(r.summary).toMatchObject({ passed: false, status: 'incomplete', errors: 0, stepsNotRun: 0, requirementsNotChecked: 1 });
    expect(table(r)).toEqual(['begin_checkout desktop-chrome not_checked']);
    for (const text of [renderHtml(r), renderMarkdown(r)]) expect(text).toMatch(/not fully checked: 1 required event was not checked/i);
    expect(renderJunit(r)).toContain('name="ga4.begin_checkout [desktop-chrome]"><skipped');
  }, 60_000);

  it('is not a pass when only one of two requirements could be checked', async () => {
    const r = await check({ computer: false }, { actions: ['page_view', 'begin_checkout'] });
    expect(r.summary).toMatchObject({ passed: false, status: 'incomplete', errors: 0 });
    expect(table(r)).toEqual(['page_view desktop-chrome sent', 'begin_checkout desktop-chrome not_checked']);
  }, 60_000);

  it('is not a pass when the computer is right and the phone does not get to the checkout', async () => {
    const both = { computer: '/checkout', phone: false } as const;
    const r = await check(both, { actions: ['begin_checkout'] });
    expect(r.summary).toMatchObject({ passed: false, status: 'incomplete', errors: 0 });
    expect(table(r)).toEqual(['begin_checkout desktop-chrome sent', 'begin_checkout android not_checked']);
    // The person can say that the computer is enough.
    expect((await check(both, { actions: ['begin_checkout'], devices: ['computer'] })).summary).toMatchObject({ passed: true, status: 'passed' });
  }, 60_000);

  it('fails when the step was reached and the event did not come', async () => {
    const r = await check({ computer: '/silent', phone: false }, { actions: ['begin_checkout'] });
    expect(r.summary).toMatchObject({ passed: false, status: 'failed', errors: 1, requirementsNotChecked: 1 });
    expect(table(r)).toEqual(['begin_checkout desktop-chrome missing', 'begin_checkout android not_checked']);
  }, 60_000);

  it('leaves an event that is only for reference a warning', async () => {
    const plan = parsePlan('name: p\nevents: [{id: a, destination: ga4, event: page_view}, {id: b, destination: ga4, event: scroll}]');
    const r = await scan(plan, parseJourneys(JSON.stringify({ base_url: base, settle_ms: 100, journeys: [{ name: 'j', steps: [{ goto: '/', expect: ['a'] }] }] }), plan));
    expect([r.summary.status, r.issues.map((i) => i.rule)]).toEqual(['passed', ['never_observed']]);
  }, 60_000);
});

describe('orders', () => {
  const buy = (button: string): PlanChoices => ({ actions: ['begin_checkout'], purchase: { test: true, by: 'the owner', steps: [{ do: 'press', name: button }] } });

  it('are left out without permission, and that is not a pass', async () => {
    const r = await check({ computer: '/checkout' }, buy('Pay now'));
    expect(orders).toBe(0);
    expect(r.summary).toMatchObject({ status: 'incomplete', errors: 0 });
    expect(r.ordersNotPlaced).toEqual([{ journey: 'Test order', device: 'desktop-chrome', reason: 'no order was allowed in this run' }]);
    expect(table(r)).toEqual(['begin_checkout desktop-chrome sent', 'purchase desktop-chrome not_checked']);
  }, 60_000);

  it('are placed once when allowed, also when the run asks for more devices', async () => {
    const r = await check({ computer: '/checkout' }, buy('Pay now'), { allowOrders: true, devices: ['desktop-chrome', 'android'] });
    expect(orders).toBe(1);
    expect(r.issues.filter((i) => i.severity === 'error')).toEqual([]);
    expect(r.runs.filter((x) => x.journey === 'Test order').map((x) => x.device)).toEqual(['desktop-chrome']);
    expect(r.summary.status).toBe('passed');
  }, 60_000);

  it('are not sent again by reloading a page that answers the form itself', async () => {
    const r = await check({ computer: '/checkout' }, buy('Pay here'), { allowOrders: true });
    expect(orders).toBe(1);
    expect(r.issues.find((i) => i.rule === 'step_failed')!.message).toContain('a second time');
    expect(r.summary.status).toBe('incomplete');
  }, 60_000);

  // Files of the form as it was before `places_order` existed.
  const old = (button: string) => { const m = made({ computer: '/checkout' }, buy(button)); const text = m.result.journeys.replace(/^ +places_order: .*\n/gm, ''); expect(text).not.toContain('places_order'); return { ...m, journeys: { ...m.journeys, journeys: parseJourneys(text, m.plan).journeys } }; };

  it('are not placed by files from before journeys said so, with or without permission', async () => {
    const m = old('Pay now');
    for (const allowOrders of [false, true]) {
      const r = await scan(m.plan, m.journeys, { allowOrders });
      expect([orders, r.summary.status, r.summary.errors]).toEqual([0, 'incomplete', 0]);
      expect(r.issues.map((i) => i.message).join()).toContain('nobody has confirmed');
    }
    // A person says what it is.
    m.journeys.journeys.at(-1)!.places_order = true;
    await scan(m.plan, m.journeys, { allowOrders: true });
    expect(orders).toBe(1);
  }, 90_000);

  it('are one for the whole run, however many journeys place one', async () => {
    const m = made({ computer: '/checkout' }, buy('Pay now'));
    m.journeys.journeys.push({ ...m.journeys.journeys.at(-1)!, name: 'Another order' }, { ...m.journeys.journeys.at(-1)!, name: 'A third', devices: ['android'] });
    expect((await scan(m.plan, m.journeys)).ordersNotPlaced).toHaveLength(3);
    expect(orders).toBe(0);
    const r = await scan(m.plan, m.journeys, { allowOrders: true, devices: ['desktop-chrome', 'android'] });
    expect(orders).toBe(1);
    expect(r.summary).toMatchObject({ passed: false, status: 'incomplete' });
    expect(r.ordersNotPlaced!.map((x) => [x.journey, x.reason])).toEqual(['Another order', 'A third'].map((n) => [n, 'one run places one order at most, and "Test order" has placed it']));
    // The other one gets its turn in a run of its own.
    await scan(m.plan, m.journeys, { allowOrders: true, only: 'A third' });
    expect(orders).toBe(2);
  }, 90_000);

  it('are not placed a second time by a later click, or by a click that already went through', async () => {
    const m = made({ computer: '/checkout' }, buy('Pay now'));
    const j = m.journeys.journeys.at(-1)!;
    const again = { ...m.journeys, journeys: [{ ...j, steps: [...j.steps, { goto: '/checkout', expect: [], expect_none: [] }, { click: 'text=Pay here', expect: [], expect_none: [] }] }] };
    const r = await scan(m.plan, again, { allowOrders: true });
    expect(orders).toBe(1);
    expect(r.issues.find((i) => i.rule === 'step_failed')!.message).toContain('a second one');
    // Under a popup the click never arrived, so it is made once more, and that is one order.
    orders = 0;
    const covered = { ...m.journeys, click_through_overlays: true, journeys: [{ ...j, steps: j.steps.map((s) => (s.goto === '/checkout' ? { ...s, goto: '/covered' } : s)) }] };
    await scan(m.plan, covered, { allowOrders: true });
    expect(orders).toBe(1);
  }, 90_000);

  it('need --allow-orders on the command line, which fails on what is not checked', async () => {
    const dir = await mkdtemp(path.join(os.tmpdir(), 'tagproof-orders-'));
    try {
      const { result } = made({ computer: '/checkout' }, buy('Pay now'));
      await writeFile(path.join(dir, 'j.yaml'), result.journeys.replace('settle_ms: 5500', 'settle_ms: 200'));
      await writeFile(path.join(dir, 'p.yaml'), result.plan);
      const cli = (...more: string[]) => new Promise<{ code: number | null; text: string }>((done) => {
        const p = spawn(process.execPath, ['dist/cli.js', 'run', '-j', path.join(dir, 'j.yaml'), '-p', path.join(dir, 'p.yaml'), '-o', dir, ...more]);
        let text = ''; p.stdout.on('data', (d) => (text += d)); p.stderr.on('data', (d) => (text += d));
        p.on('exit', (code) => done({ code, text }));
      });
      const no = await cli();
      expect([no.code, orders]).toEqual([1, 0]);
      expect(no.text).toContain('NOT FULLY CHECKED · 1 required event was not checked, 1 visit that places an order was left out');
      expect(JSON.parse(await readFile(path.join(dir, 'report.json'), 'utf8')).summary).toMatchObject({ status: 'incomplete', passed: false });
      const yes = await cli('--allow-orders');
      expect([yes.code, orders]).toEqual([0, 1]);
    } finally { await rm(dir, { recursive: true, force: true }); }
  }, 120_000);
});
