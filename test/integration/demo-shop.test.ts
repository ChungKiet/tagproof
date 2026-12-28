/**
 * End-to-end: run the real journeys in real browsers against the demo shop.
 * The broken shop must be caught for each planted bug; the fixed shop must come out clean.
 */
import { readFile } from 'node:fs/promises';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { chromium } from 'playwright';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { renderHtml } from '../../src/report/html.js';
import { renderJunit } from '../../src/report/junit.js';
import { scan } from '../../src/scan.js';
import type { ScanReport } from '../../src/types.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

type Server = { url: string; close: () => Promise<void> };
const servers: Server[] = [];

async function scanShop(fixed: boolean): Promise<ScanReport> {
  const server: Server = await startServer({ port: 0, fixed });
  servers.push(server);
  if (fixed) fixedUrl = server.url;
  const plan = parsePlan(await readFile('examples/demo-shop/tracking-plan.yaml', 'utf8'));
  const journeys = parseJourneys(await readFile('examples/demo-shop/journeys.yaml', 'utf8'), plan);
  journeys.base_url = server.url;
  journeys.settle_ms = 500;
  return scan(plan, journeys);
}

let broken: ScanReport;
let fixed: ScanReport;
let fixedUrl = '';

beforeAll(async () => {
  [broken, fixed] = await Promise.all([scanShop(false), scanShop(true)]);
}, 180_000);

afterAll(async () => {
  await Promise.all(servers.map((s) => s.close()));
});

const find = (r: ScanReport, rule: string, where: Partial<{ device: string; planEvent: string; journey: string }> = {}) =>
  r.issues.filter((i) => i.rule === rule && Object.entries(where).every(([k, v]) => (i as unknown as Record<string, unknown>)[k] === v));

// The scanner answers tag libraries with stand-ins that set no cookies. The service loads the real ones, so the repaired shop
// must not even ask for them before the visitor agrees.
describe('the pixels of the demo shop', () => {
  it.each([[false, true, true, true], [true, false, false, true]])('repaired: %s', async (repaired, before, refused, accepted) => {
    const server: Server = await startServer({ port: 0, fixed: repaired });
    servers.push(server);
    const browser = await chromium.launch();
    try {
      const pixels = async (answer?: string) => {
        const context = await browser.newContext();
        const hosts = new Set<string>();
        await context.route((url) => url.hostname !== new URL(server.url).hostname, (route) => {
          if (route.request().resourceType() === 'script') hosts.add(new URL(route.request().url()).hostname);
          return route.abort();
        });
        const page = await context.newPage();
        await page.goto(server.url);
        if (answer) { hosts.clear(); await page.click(answer); await page.reload(); }
        return hosts.has('analytics.tiktok.com') || hosts.has('connect.facebook.net');
      };
      expect([await pixels(), await pixels('#consent-reject'), await pixels('#consent-accept')]).toEqual([before, refused, accepted]);
    } finally { await browser.close(); }
  }, 60_000);
});

describe('where a problem was seen', () => {
  it('is the step, the cookie choice and the time', () => {
    const p = find(broken, 'missing_event').concat(find(broken, 'duplicate_event'));
    expect(p.length).toBeGreaterThan(0);
    for (const i of p) {
      const step = broken.runs.find((r) => r.journey === i.journey && r.device === i.device)!.steps[i.stepIndex!];
      expect(i.where).toMatchObject({ step: step.label, n: i.stepIndex! + 1 });
      expect(i.where!.at).toMatch(/Z$/);
    }
    expect(find(broken, 'consent_violation').map((i) => i.where?.consent).filter((c) => c === 'Accepted')).toEqual([]);
  });
});

describe('a step that cannot run', () => {
  it('is neither a pass nor a tracking error', async () => {
    const plan = parsePlan(await readFile('examples/demo-shop/tracking-plan.yaml', 'utf8'));
    const journeys = parseJourneys(await readFile('examples/demo-shop/journeys.yaml', 'utf8'), plan);
    Object.assign(journeys, { base_url: fixedUrl, settle_ms: 300, devices: ['desktop-chrome'] });
    journeys.journeys = [journeys.journeys[0]];
    journeys.journeys[0].steps[3].click = '#sold-out';
    const r = await scan(plan, journeys);
    expect(r.summary).toMatchObject({ passed: false, status: 'incomplete', stepsNotRun: 7, errors: 1 });
    expect(r.issues.map((i) => i.rule)).toEqual(['step_failed']);
    expect(r.coverage.find((c) => c.planEvent === 'ga4.purchase')).toMatchObject({ observed: 0, notChecked: true });
    expect(renderJunit(r).match(/<skipped/g)).toHaveLength(6);
    expect(renderHtml(r)).toContain('NOT FULLY CHECKED');
    await expect(scan(plan, journeys, { only: 'no such journey' })).rejects.toThrow(/nothing to check/);
  }, 60_000);
});

describe('fixed demo shop', () => {
  it('passes with no errors and no warnings', () => {
    expect(fixed.issues).toEqual([]);
    expect(fixed.summary.passed).toBe(true);
    expect(fixed.runs.every((r) => r.steps.every((s) => s.ok))).toBe(true);
  });

  it('observes every event in the plan', () => {
    expect(fixed.coverage.filter((c) => c.observed === 0)).toEqual([]);
  });
});

describe('broken demo shop: each planted bug is caught', () => {
  it('runs every step', () => {
    expect(broken.runs.every((r) => r.steps.every((s) => s.ok))).toBe(true);
    expect(broken.summary.passed).toBe(false);
  });

  it('mobile-only: add_to_cart is missing on iPhone but present on desktop', () => {
    expect(find(broken, 'missing_event', { device: 'iphone', planEvent: 'ga4.add_to_cart' })).toHaveLength(1);
    expect(find(broken, 'missing_event', { device: 'desktop-chrome', planEvent: 'ga4.add_to_cart' })).toHaveLength(0);
  });

  it('purchase is sent twice, and again on reload', () => {
    expect(find(broken, 'duplicate_event', { planEvent: 'ga4.purchase' }).length).toBeGreaterThan(0);
    expect(find(broken, 'unexpected_event', { planEvent: 'ga4.purchase' }).length).toBeGreaterThan(0);
    expect(find(broken, 'duplicate_transaction', { planEvent: 'ga4.purchase' })[0].message).toMatch(/sent 4 times .*GA4 normally keeps one purchase per transaction_id/);
  });

  it('GA4 purchase value includes shipping, and one ad tool reports another amount', () => {
    const [issue] = find(broken, 'value_mismatch', { device: 'desktop-chrome', planEvent: 'ga4.purchase' });
    expect(issue.details).toMatchObject({ sent: 29, shown: 24 });
    expect(find(broken, 'cross_tool_mismatch').length).toBeGreaterThan(0);
  });

  it('view_item has a text value and items without price', () => {
    expect(find(broken, 'wrong_type', { planEvent: 'ga4.view_item' }).length).toBeGreaterThan(0);
    expect(find(broken, 'item_missing_field', { planEvent: 'ga4.view_item' }).length).toBeGreaterThan(0);
  });

  it('Meta purchase has no currency and no event id', () => {
    expect(find(broken, 'missing_param', { planEvent: 'meta.Purchase' }).length).toBeGreaterThan(0);
    expect(find(broken, 'missing_event_id', { planEvent: 'meta.Purchase' }).length).toBeGreaterThan(0);
  });

  it('the customer email leaks to every tag through the page URL', () => {
    const leaks = find(broken, 'pii_leak');
    expect(new Set(leaks.map((l) => l.message.split(' ')[0]))).toEqual(new Set(['GA4', 'Meta', 'TikTok', 'Google']));
    expect(leaks.every((l) => !l.message.includes('jane.doe@example.com'))).toBe(true);
  });

  it('TikTok advanced matching sends the raw email instead of a hash', () => {
    const leaks = find(broken, 'pii_leak').filter((l) => l.details?.field === 'context.user.email');
    expect(leaks.map((l) => l.device).sort()).toEqual(['desktop-chrome', 'iphone']);
  });

  it('the Google Ads conversion has no transaction_id', () => {
    const missing = find(broken, 'missing_param', { planEvent: 'gads.purchase' });
    expect(missing.length).toBeGreaterThan(0);
    expect(missing.every((m) => m.message.includes('"transaction_id"'))).toBe(true);
  });

  it('tags ignore the cookie banner, including after a rejection', () => {
    const rejected = find(broken, 'consent_violation', { journey: 'Browse with cookies rejected' });
    expect(rejected.some((i) => i.message.startsWith('Meta Pixel') && i.message.includes('rejected'))).toBe(true);
    expect(rejected.some((i) => i.message.startsWith('GA4') && i.message.includes('without Consent Mode'))).toBe(true);
  });
});
