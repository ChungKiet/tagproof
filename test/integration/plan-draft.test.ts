/** Requirements chosen in a form, run against the demo shop with and without its bugs. */
import { afterAll, describe, expect, it } from 'vitest';
import { audit } from '../../src/audit/audit.js';
import { draftPlan } from '../../src/audit/plan-draft.js';
import type { AuditReport } from '../../src/audit/types.js';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { scan } from '../../src/scan.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

const open: { close: () => Promise<void> }[] = [];
afterAll(async () => { await Promise.all(open.map((s) => s.close())); });

async function visit(fixed: boolean): Promise<AuditReport> {
  const shop = await startServer({ port: 0, fixed });
  open.push(shop);
  const { report } = await audit({ url: shop.url, product: '/product.html?id=p2', allowPrivate: true, stubLibraries: true, settleMs: 350, bannerWaitMs: 1000, maxPages: 0 });
  return JSON.parse(JSON.stringify(report)); // as the server reads it
}

async function check(report: AuditReport, id: string, only?: string) {
  const { result, errors } = draftPlan(report, {
    measurement_id: id, actions: ['page_view', 'view_item', 'add_to_cart', 'begin_checkout'], value: true, currency: 'USD', items: true, once: true, consent: 'cookieless',
    purchase: { test: true, by: 'the owner', steps: [{ do: 'type', name: 'Email', value: 'jane.doe@example.com' }, { do: 'type', name: 'Full name', value: 'Jane Doe' }, { do: 'press', name: 'Place order' }] },
  });
  expect(errors).toEqual([]);
  const plan = parsePlan(result!.plan);
  const out = await scan(plan, { ...parseJourneys(result!.journeys, plan), settle_ms: 350, late_events_ms: 1200, vendor_scripts: 'stub', other_tools: false }, { only, allowOrders: true });
  return { out, rules: [...new Set(out.issues.filter((i) => i.severity === 'error').map((i) => `${i.rule}${i.planEvent ? ` ${i.planEvent}` : ''}`))].sort() };
}

describe('a plan made without YAML', () => {
  it('passes the repaired shop, test order included, and only for the right GA4 property', async () => {
    const report = await visit(true);
    expect(report.product).toEqual({ path: '/product.html?id=p2', chosen: true });
    const { out, rules } = await check(report, 'G-DEMO12345');
    expect(out.runs.flatMap((r) => r.steps.filter((s) => !s.ok).map((s) => `${s.label}: ${s.error}`))).toEqual([]);
    expect(rules).toEqual([]);
    expect(out.runs.filter((r) => r.hits.some((h) => h.destination === 'ga4' && h.event === 'purchase')).map((r) => r.journey)).toEqual(['Test order']);

    const other = await check(report, 'G-OTHER9999', 'on a computer');
    expect(other.rules).toContain('missing_event ga4.view_item');
    expect(other.out.issues.find((i) => i.rule === 'missing_event')!.message).toContain('It was sent to G-DEMO12345 instead');
  }, 240_000);

  it('blocks the shop with bugs, for what was required', async () => {
    const { rules } = await check(await visit(false), 'G-DEMO12345', 'Test order');
    expect(rules).toEqual(expect.arrayContaining(['duplicate_event ga4.purchase', 'duplicate_transaction ga4.purchase', 'unexpected_event ga4.purchase']));
  }, 240_000);
});
