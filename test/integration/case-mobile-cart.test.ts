/** What docs/cases/mobile-cart.md says: one mistake on the phone, found as that and nothing else, and gone after the repair. */
import { afterEach, expect, it } from 'vitest';
import { audit } from '../../src/audit/audit.js';
import { auditSheet } from '../../src/sheet.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

let shop: { url: string; close: () => Promise<void> } | undefined;
afterEach(async () => { await shop?.close(); shop = undefined; });

const check = async (o: object) => {
  shop = await startServer({ port: 0, ...o });
  return (await audit({ url: shop!.url, allowPrivate: true, stubLibraries: true, settleMs: 350, bannerWaitMs: 1000, maxPages: 4 })).report;
};
const cart = (r: Parameters<typeof auditSheet>[0]) => auditSheet(r)!.rows.map((row) => [row.name, row.cells.at(-3)!.cls, row.cells.at(-3)!.bad]);

it('finds the phone button that tells nobody, and only that', async () => {
  const r = await check({ only: 'mobile-cart' });
  expect(r.findings.map((f) => f.id).sort()).toEqual(['shop-missing-ga4-add_to_cart', 'shop-missing-meta-add_to_cart', 'silent-tool']);
  for (const f of r.findings.slice(0, 2)) expect(new Set(f.seen!.map((s) => s.device))).toEqual(new Set(['phone']));
  expect(cart(r)).toEqual([['On a computer', 'ok', false], ['On a phone', 'none', true]]);
}, 90_000);

it('passes the repaired button', async () => {
  const r = await check({ fixed: true });
  expect(r.summary.errors).toBe(0);
  expect(cart(r)).toEqual([['On a computer', 'ok', false], ['On a phone', 'ok', false]]);
}, 90_000);
