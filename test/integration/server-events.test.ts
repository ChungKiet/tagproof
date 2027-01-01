/**
 * End-to-end for server-side events: the demo shop's backend sends Meta CAPI, GA4 MP and TikTok Events API
 * calls to a TagProof sink while the journeys run, and the scan pairs them with what the browser sent.
 */
import { readFile } from 'node:fs/promises';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { scan } from '../../src/scan.js';
import { metaPurchases } from '../../src/report/meta.js';
import { renderHtml } from '../../src/report/html.js';
import { ServerSink } from '../../src/server/sink.js';
import type { ScanReport } from '../../src/types.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

type Server = { url: string; close: () => Promise<void> };
const closers: (() => Promise<void>)[] = [];

async function scanShop(fixed: boolean): Promise<ScanReport> {
  const sink = new ServerSink();
  const sinkUrl = await sink.start(0);
  const shop: Server = await startServer({ port: 0, fixed, serverEvents: sinkUrl });
  closers.push(() => sink.close(), shop.close);
  const plan = parsePlan(await readFile('examples/demo-shop/tracking-plan.yaml', 'utf8'));
  const journeys = parseJourneys(await readFile('examples/demo-shop/journeys.yaml', 'utf8'), plan);
  journeys.base_url = shop.url;
  journeys.settle_ms = 500;
  return scan(plan, journeys, { devices: ['desktop-chrome'], server: { sink, waitMs: 400 } });
}

let broken: ScanReport;
let fixed: ScanReport;

beforeAll(async () => {
  [broken, fixed] = await Promise.all([scanShop(false), scanShop(true)]);
}, 180_000);

afterAll(async () => {
  await Promise.all(closers.map((c) => c()));
});

const rules = (r: ScanReport, journey = 'Purchase with cookies accepted') =>
  new Set(r.issues.filter((i) => i.journey === journey && i.rule.startsWith('server_')).map((i) => i.rule));

describe('server-side events, fixed shop', () => {
  it('receives the backend events and finds nothing wrong', () => {
    expect(fixed.issues).toEqual([]);
    const purchase = fixed.runs.find((r) => r.journey === 'Purchase with cookies accepted')!;
    expect(purchase.serverHits?.map((s) => `${s.destination}:${s.event}`).sort()).toEqual(['meta:Purchase', 'meta:ViewContent', 'tiktok:CompletePayment']);
    expect(fixed.runs.find((r) => r.journey === 'Browse with cookies rejected')!.serverHits).toEqual([]);
    expect(fixed.server).toMatchObject({ events: 3, unknownRequests: [] });
  });
});

it('reports one matching Meta purchase only after the shop fix', () => {
  const proof = (r: ScanReport) => {
    const run = r.runs.find((x) => x.journey === 'Purchase with cookies accepted')!;
    return metaPurchases(run.hits, run.serverHits);
  };
  // The broken confirmation page sends Purchase again on reload.
  expect(proof(broken)).toMatchObject({ browser: 2, server: 2, paired: 0, missingId: 2, unmatched: 2 });
  expect(proof(fixed)).toMatchObject({ paired: 1, different: 0, unknown: 0, repeated: 0 });
  expect(renderHtml(fixed)).toContain('One-to-one ID pairs <b>1</b>');
  expect(renderHtml(broken)).toContain('One-to-one ID pairs <b>0</b>');
});

describe('server-side events, broken shop', () => {
  it('catches every seeded backend bug', () => {
    expect([...rules(broken)].sort()).toEqual([
      'server_bad_timestamp',       // CAPI event_time in ms, MP timestamp_micros in ms
      'server_dedup_id_mismatch',   // CAPI ViewContent makes its own id
      'server_dedup_missing_id',    // pixel Purchase has no eid, so the CAPI copy cannot pair
      'server_double_count',        // purchase sent by gtag and MP
      'server_event_name_mismatch', // Events API "Purchase" vs pixel "CompletePayment"
      'server_identity_mismatch',   // MP uses its own client_id
      'server_match_keys',          // CAPI never forwards fbp
      'server_unhashed_pii',        // CAPI em not hashed
      'server_value_mismatch',      // CAPI value = subtotal
    ]);
    expect(rules(broken, 'Browse with cookies rejected')).toContain('server_consent_violation');
  });

  it('puts server events on the step that caused them', () => {
    const run = broken.runs.find((r) => r.journey === 'Purchase with cookies accepted')!;
    const placeOrder = run.steps.findIndex((s) => s.label === 'Place order');
    expect(run.serverHits!.filter((s) => s.event === 'purchase')[0].stepIndex).toBe(placeOrder);
    expect(run.serverHits!.every((s) => s.userConsent === 'granted')).toBe(true);
  });
});
