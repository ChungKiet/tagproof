/**
 * End-to-end root cause: the demo shop pushes only dataLayer events and a GTM container (run by
 * demo-shop/public/minigtm.js) sends everything. The scan replays each run through the same container
 * (`gtm` option) and must explain every missing, extra and consent-breaking hit with the tag and trigger at fault.
 */
import { readFile } from 'node:fs/promises';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { parseContainer } from '../../src/gtm/container.js';
import { scan } from '../../src/scan.js';
import type { Issue, ScanReport } from '../../src/types.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

type Server = { url: string; close: () => Promise<void> };
const servers: Server[] = [];
const FILES = { broken: 'gtm-container.json', fixed: 'gtm-container.fixed.json' } as const;

async function scanWithGtm(which: keyof typeof FILES): Promise<ScanReport> {
  const server: Server = await startServer({ port: 0, gtm: which });
  servers.push(server);
  const plan = parsePlan(await readFile('examples/demo-shop/tracking-plan.yaml', 'utf8'));
  const journeys = parseJourneys(await readFile('examples/demo-shop/journeys.yaml', 'utf8'), plan);
  journeys.base_url = server.url;
  journeys.settle_ms = 500;
  const gtm = parseContainer(await readFile(`examples/demo-shop/${FILES[which]}`, 'utf8'));
  return scan(plan, journeys, { gtm });
}

let broken: ScanReport;
let fixed: ScanReport;

beforeAll(async () => {
  [broken, fixed] = await Promise.all([scanWithGtm('broken'), scanWithGtm('fixed')]);
}, 180_000);

afterAll(async () => {
  await Promise.all(servers.map((s) => s.close()));
});

const find = (r: ScanReport, rule: string, where: Partial<Record<'device' | 'planEvent' | 'journey', string>> = {}) =>
  r.issues.filter((i) => i.rule === rule && Object.entries(where).every(([k, v]) => (i as unknown as Record<string, unknown>)[k] === v));
const causes = (i: Issue | undefined) => ((i?.details?.causes as string[] | undefined) ?? []).join(' | ');

describe('demo shop run by the fixed container', () => {
  it('passes clean, and every run was replayed through the container', () => {
    expect(fixed.issues).toEqual([]);
    expect(fixed.gtm).toMatchObject({ container: 'GTM-DEMO123', version: '42', simulatedRuns: 3 });
  });

  it('sends the purchase to every vendor from dataLayer data only', () => {
    const run = fixed.runs.find((r) => r.device === 'desktop-chrome' && r.journey.startsWith('Purchase'))!;
    const sent = new Set(run.hits.filter((h) => h.stepIndex === 8).map((h) => `${h.destination}.${h.event}`));
    for (const e of ['ga4.purchase', 'meta.Purchase', 'tiktok.CompletePayment', 'gads.demoPurchase', 'datalayer.purchase']) expect(sent).toContain(e);
  });
});

describe('demo shop run by the broken container: each failure gets its cause', () => {
  const purchase = { journey: 'Purchase with cookies accepted', device: 'desktop-chrome' };

  it('a trigger waiting for the wrong event name', () => {
    const [i] = find(broken, 'missing_event', { ...purchase, planEvent: 'meta.Purchase' });
    expect(causes(i)).toContain('"CE - Purchase (Meta)" waits for event "Purchase", this was "purchase"');
  });

  it('a trigger on the wrong moment (page view instead of the purchase event)', () => {
    const [i] = find(broken, 'missing_event', { ...purchase, planEvent: 'tiktok.CompletePayment' });
    expect(causes(i)).toContain('"PV - order confirmation (old)" listens to gtm.js');
  });

  it('a pixel that only fires on page load misses the consent update', () => {
    const [i] = find(broken, 'missing_event', { ...purchase, planEvent: 'meta.PageView' });
    expect(causes(i)).toContain('"All Pages" listens to gtm.js, this was "consent_update"');
  });

  it('a double count names both tags', () => {
    const [i] = find(broken, 'duplicate_event', { ...purchase, planEvent: 'ga4.purchase' });
    expect(causes(i)).toContain('"GA4 - purchase", "GA4 - purchase (old gtag)"');
    // The old tag's gtag('event') is a Google tag command, not the site's dataLayer purchase.
    expect(find(broken, 'duplicate_event', { ...purchase, planEvent: 'datalayer.purchase' })).toHaveLength(0);
  });

  it('a conversion on every page', () => {
    const [i] = find(broken, 'unexpected_event', { ...purchase, planEvent: 'gads.purchase' });
    expect(causes(i)).toContain('"Google Ads - purchase" fired on "gtm.js" ("All Pages" matched)');
  });

  it('consent: a tag without a consent requirement, a default set too late', () => {
    const meta = find(broken, 'consent_violation', purchase).find((i) => i.message.startsWith('Meta Pixel sent "PageView"'));
    expect(causes(meta)).toContain('"Meta - base code" fired on "gtm.js" ("All Pages" matched) and has no consent requirement');
    expect(causes(meta)).toContain('GTM treated ad_storage, ad_user_data as granted');
    const ads = find(broken, 'consent_violation', purchase).find((i) => i.message.startsWith('Google Ads'));
    expect(causes(ads)).toContain('before any Consent Mode default was set');
  });

  it('a rejected visitor still gets the Meta pixel, because the tag ignores consent', () => {
    const [i] = find(broken, 'unexpected_event', { journey: 'Browse with cookies rejected', planEvent: 'meta.PageView' });
    expect(causes(i)).toContain('has no consent requirement');
  });

  it('no hits are left unexplained by the container', () => {
    expect(find(broken, 'hit_outside_gtm')).toEqual([]);
    expect(find(broken, 'gtm_tag_not_sent')).toEqual([]);
  });
});
