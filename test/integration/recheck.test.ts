/** Audit, repair, audit again: what is called fixed was really looked at again. */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { audit, type AuditOptions } from '../../src/audit/audit.js';
import type { AuditReport, Compared } from '../../src/audit/types.js';
import { noTags, shopify, soldOut, type Store } from '../fixtures/stores.js';

const open: { close: () => Promise<void> }[] = [];
afterAll(async () => { await Promise.all(open.map((s) => s.close())); });

async function run(start: Promise<Store>, o: Partial<AuditOptions> = {}): Promise<AuditReport> {
  const store = await start;
  open.push(store);
  return (await audit({ url: store.url, allowPrivate: true, stubLibraries: true, settleMs: 350, bannerWaitMs: 1000, maxPages: 8, ...o })).report;
}
const again = (before: AuditReport, start: Promise<Store>) => run(start, { compareWith: before, product: before.product?.path }).then((r) => r.compared!);
const ids = (c: Compared) => Object.fromEntries((['fixed', 'open', 'fresh', 'unsure'] as const).map((k) => [k, c[k].map((f) => f.id).sort()]));
const bugs = { ignoreConsent: true, noCurrency: true, double: ['add_to_cart'] };

describe('check again', () => {
  let before: AuditReport;
  beforeAll(async () => { before = await run(shopify(bugs)); }, 60_000);
  it('repaired: everything is fixed, and only then', async () => {
    const all = before.findings.map((f) => f.id).sort();
    expect(all.length).toBeGreaterThan(2);
    const [same, repaired, half] = [await again(before, shopify(bugs)), await again(before, shopify()), await again(before, shopify({ ...bugs, double: [] }))];
    expect(ids(same)).toEqual({ fixed: [], open: all, fresh: [], unsure: [] });
    expect(ids(repaired)).toEqual({ fixed: all, open: [], fresh: [], unsure: [] });
    const double = all.filter((id) => id.startsWith('duplicate-'));
    expect(double.length).toBeGreaterThan(0);
    expect(ids(half)).toEqual({ fixed: double, open: all.filter((id) => !double.includes(id)), fresh: [], unsure: [] });
  }, 240_000);

  it('a step that is blocked, or a site that went silent, closes nothing', async () => {
    const shop = before.findings.filter((f) => /^(duplicate|params|quality)/.test(f.id) || f.area === 'quality').map((f) => f.id);
    let compared = 0;
    for (const site of [soldOut(), noTags()]) {
      const c = await again(before, site).catch((e: Error) => e);
      if (c instanceof Error) continue; // no report at all closes nothing either
      compared++;
      const closed = c.fixed.map((f) => f.id);
      expect(closed.filter((id) => shop.includes(id))).toEqual([]);
      for (const f of c.unsure) expect(f.why).toBeTruthy();
      expect(c.unsure.length).toBeGreaterThan(0);
    }
    expect(compared).toBeGreaterThan(0);
  }, 120_000);
});
