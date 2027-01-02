/**
 * The zero-setup audit against storefronts with known bugs. For each one the expected findings are the whole
 * truth: anything missing is a missed bug, anything extra is a false alarm.
 */
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';
import { audit, AuditError, type AuditOptions } from '../../src/audit/audit.js';
import type { AuditReport } from '../../src/audit/types.js';
import { expected } from '../../src/audit/ticket.js';
import { writeAudit } from '../../src/audit/write.js';
import { loadJourneys, loadPlan } from '../../src/config.js';
import { scan } from '../../src/scan.js';
import { botWall, cartRefuses, cartUpdate, germanIframe, headless, leadGen, noTags, roofer, shopify, soldOut, strictPolicy, traps, wooVi, type Store } from '../fixtures/stores.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

const open: { close: () => Promise<void> }[] = [];
afterAll(async () => { await Promise.all(open.map((s) => s.close())); });

async function run<S extends Store>(start: Promise<S>, o: Partial<AuditOptions> = {}) {
  const store = await start;
  open.push(store);
  const out = await audit({ url: store.url, allowPrivate: true, stubLibraries: true, settleMs: 350, bannerWaitMs: 1000, maxPages: 8, ...o });
  located(out.report);
  return { ...out, store };
}
/** Every finding of every site here says where it was seen, and that place is in the list of what the audit did. */
function located(r: AuditReport) {
  for (const f of r.findings) {
    expect(expected(f.id), `${f.id} says what is right`).toBeTruthy();
    for (const part of ['Expected:', 'Actual:', 'Steps to repeat:\n1. Open http', 'Close when:', `Rule: ${f.id}`]) expect(f.ticket, f.id).toContain(part);
    expect(f.seen?.length, `${f.id} says where`).toBeGreaterThan(0);
    for (const s of f.seen!) {
      expect(s.at, `${f.id} says when`).toMatch(/^20\d\d-.*Z$/);
      if (s.n) expect(r.visits.find((v) => v.name === s.visit && v.device === s.device)?.steps[s.n - 1]?.name, `${f.id}: ${s.visit}, ${s.device}, step ${s.n}`).toBe(s.step);
    }
  }
  expect(r.summary.next).toBeTruthy();
  expect(r.summary.notChecked?.includes('purchases')).toBe(r.isShop);
}
const ids = (r: AuditReport) => r.findings.map((f) => f.id).sort();
const area = (r: AuditReport, a: string) => r.areas.find((x) => x.area === a)!.status;
const roles = (r: AuditReport, device: string) => r.visits.find((v) => v.device === device)!.steps.map((s) => s.role);

describe('audit from an address alone', () => {
  it('walks a Shopify shop to the checkout and reports nothing when all is well', async () => {
    const { report, store } = await run(shopify());
    expect(ids(report)).toEqual([]);
    expect(report.platform).toBe('Shopify');
    expect(report.banner.cmp).toBe('OneTrust');
    expect(roles(report, 'phone')).toEqual(['home', 'accept', 'product', 'option', 'add_to_cart', 'cart', 'checkout']);
    expect(report.matrix.every((c) => c.count)).toBe(true);
    expect(report.areas.map((a) => a.status)).toEqual(['pass', 'pass', 'skipped', 'pass', 'pass', 'pass']);
    expect(store.danger).toEqual([]);
  }, 60_000);

  it('finds tags that ignore the banner, double events and a missing currency', async () => {
    const { report } = await run(shopify({ ignoreConsent: true, noCurrency: true, double: ['add_to_cart'] }));
    expect(ids(report)).toEqual(['consent-after-reject', 'consent-before', 'duplicate-ga4-add_to_cart', 'params-ga4-error']);
    expect(report.findings.find((f) => f.id === 'params-ga4-error')!.evidence).toHaveLength(3);
    const seen = (id: string) => report.findings.find((f) => f.id === id)!.seen!;
    expect(seen('consent-before').every((s) => s.n === 1 && s.consent === 'Not answered yet')).toBe(true);
    expect(seen('consent-after-reject').every((s) => s.visit === 'Refuses cookies' && s.consent === 'Refused' && s.n! > 2)).toBe(true);
    expect(seen('duplicate-ga4-add_to_cart').map((s) => [s.device, s.consent])).toEqual([['computer', 'Accepted'], ['phone', 'Accepted']]);
  }, 60_000);

  it('names a cart update that is counted as an added product, and does not blame the shop for the platform\'s own GA4', async () => {
    const { report } = await run(cartUpdate());
    expect(ids(report)).toEqual(['duplicate-ga4-checkout-G-PLATFORM', 'false-add-meta', 'params-ga4-warning']);
    expect(report.summary).toMatchObject({ errors: 1, warnings: 2 });
    expect(report.findings.find((f) => f.id === 'false-add-meta')!.evidence).toEqual(['AddToCart sent again at "Go to checkout", with the value 0 and no product (computer, phone)']);
    expect(report.findings.find((f) => f.id === 'params-ga4-warning')!.evidence).toEqual(['begin_checkout to G-PLATFORM has no product (items), while G-FIX1 receives it complete (computer, phone)']);
  }, 60_000);

  it('reads a Vietnamese shop and tells a phone-only gap from an event missing everywhere', async () => {
    const { report, store } = await run(wooVi());
    expect(ids(report)).toEqual(['shop-missing-ga4-add_to_cart', 'shop-missing-ga4-checkout', 'shop-missing-meta-add_to_cart', 'shop-missing-meta-checkout']);
    expect(report.findings.find((f) => f.id === 'shop-missing-ga4-add_to_cart')!.title).toContain('on the phone');
    expect(report.findings.find((f) => f.id === 'shop-missing-ga4-add_to_cart')!.seen!.map((s) => s.device)).toEqual(['phone']);
    expect(report.findings.find((f) => f.id === 'shop-missing-ga4-checkout')!.what).toContain('data layer');
    expect(report.banner.acceptText).toBe('Đồng ý tất cả');
    expect(area(report, 'consent')).toBe('pass');
    expect(store.danger).toEqual([]);
  }, 60_000);

  it('handles a German shop with its banner in an iframe', async () => {
    const { report, store } = await run(germanIframe());
    expect(report.banner).toMatchObject({ cmp: 'Sourcepoint', rejectText: 'Alle ablehnen' });
    expect(ids(report)).toEqual(['consent-after-reject', 'consent-before', 'shop-none-ga4', 'shop-none-meta']);
    expect(report.findings.find((f) => f.id === 'shop-none-ga4')!.severity).toBe('error');
    expect(roles(report, 'computer')).toContain('checkout');
    expect(store.danger).toEqual([]);
  }, 60_000);

  it('buys in a headless shop, and does not mistake two pixels, an iframe or a late banner for bugs', async () => {
    const { report, store } = await run(headless());
    expect(roles(report, 'phone')).toEqual(['home', 'accept', 'product', 'option', 'option', 'add_to_cart', 'cart', 'checkout']);
    expect(report.tools.find((x) => x.key === 'meta')!.ids.sort()).toEqual(['888', '999']);
    expect(ids(report)).toEqual(['crawl-page_reloads']);
    expect(report.findings[0].what).toContain('from /old to /moved');
    expect(store.danger).toEqual([]);
  }, 90_000);

  it('checks consent on a site that is not a shop', async () => {
    const { report } = await run(leadGen());
    expect(report.isShop).toBe(false);
    expect(ids(report)).toEqual(['consent-not-updated', 'no-reject']);
    expect(area(report, 'shop')).toBe('skipped');
  }, 60_000);

  it('is not fooled by what real sites do: late tags, bot checks, text files, conversions that are page views', async () => {
    const { report } = await run(traps());
    expect(report.findings.map((f) => `${f.id}: ${f.what} ${f.evidence}`)).toEqual([]);
    expect(report.tools.map((t) => t.key).slice(0, 3)).toEqual(['gtm', 'ga4', 'gads']);
    expect(report.pages.visited).toBe(5); // not the text file
    expect(report.limits.join()).toContain('1 page(s) refused the audit');
  }, 60_000);

  it('tries phone, chat and the empty form without leaving a lead behind', async () => {
    const { report, store } = await run(roofer());
    expect(ids(report)).toEqual([]);
    expect(roles(report, 'computer')).toEqual(['home', 'accept', 'contact', 'call', 'chat', 'empty_form']);
    expect(report.leads.map((l) => [l.kind, l.result])).toEqual([['phone', 'measured'], ['chat', 'measured'], ['form', 'not_tested'], ['booking', 'not_tested']]);
    expect(report.leads[2].note).toContain('Contact Form 7 form on /contact-us. The empty form is not counted');
    expect(area(report, 'leads')).toBe('pass');
    expect(store.sent).toEqual([]);
    expect(store.danger).toEqual([]);
  }, 60_000);

  it('finds leads that are counted too early, and clicks nobody hears of', async () => {
    const { report, store } = await run(roofer({ onOpen: true, onButton: true, deafLinks: true }));
    expect(ids(report)).toEqual(['lead-click', 'lead-empty-form', 'lead-on-open-ga4', 'lead-on-open-meta']);
    expect(report.findings.find((f) => f.id === 'lead-click')).toMatchObject({ severity: 'warning', certainty: 'check' });
    expect(report.summary).toMatchObject({ errors: 3, warnings: 1, checks: 1 });
    expect(store.sent).toEqual([]);
  }, 60_000);

  it('sends one test enquiry when the owner asks for it', async () => {
    const [good, bad, mute, puzzle] = await Promise.all([run(roofer(), { testLead: true }), run(roofer({ double: true, leak: true }), { testLead: true }), run(roofer({ silent: true }), { testLead: true }), run(roofer({ captcha: true }), { testLead: true })]);
    expect(ids(good.report)).toEqual([]);
    expect(good.store.sent).toEqual(['tagproof-test@example.com']);
    expect(good.report.leads.find((l) => l.kind === 'form')).toMatchObject({ result: 'measured' });
    expect(ids(bad.report)).toEqual(['lead-again', 'lead-double', 'lead-email']);
    expect(bad.report.findings.find((f) => f.id === 'lead-double')!.evidence).toEqual(['GA4 received "generate_lead" 2 times for G-FIX1']);
    expect(bad.store.sent).toHaveLength(1);
    expect(ids(mute.report)).toEqual(['lead-missing']);
    expect(ids(puzzle.report)).toEqual([]);
    expect(puzzle.store.sent).toEqual([]);
    expect(puzzle.report.leads.find((l) => l.kind === 'form')!.note).toContain('prove that a person');
  }, 120_000);

  it('finds a tool that the site itself blocks, and does not say that it tracks', async () => {
    const { report } = await run(strictPolicy());
    expect(ids(report)).toEqual(['no-banner', 'policy-blocks']);
    expect(report.findings.find((f) => f.id === 'policy-blocks')!.evidence).toEqual(['LinkedIn Insight: px.ads.linkedin.com is blocked']);
    expect(report.tools.map((x) => x.key)).toEqual(['ga4', 'meta']);
  }, 60_000);

  it('does not call an event missing when the product never reached the cart', async () => {
    const { report } = await run(cartRefuses());
    expect(ids(report)).toEqual(['no-banner']);
    expect(report.limits.join(' ')).toContain('was not added to the cart');
  }, 60_000);

  it('says so when nothing can be bought, or there is nothing to check', async () => {
    const [sold, bare] = await Promise.all([run(soldOut()), run(noTags())]);
    expect(ids(sold.report)).toEqual(['no-banner']);
    expect(sold.report.limits.join(' ')).toContain('No product page');
    expect(sold.report.summary).toMatchObject({ errors: 0, complete: false, passed: false });
    expect(sold.report.areas.find((a) => a.area === 'shop')!.status).toBe('partial');
    expect(ids(bare.report)).toEqual(['no-tracking']);
  }, 60_000);

  it('refuses politely: bot protection, private addresses, nonsense', async () => {
    await expect(run(botWall())).rejects.toThrow(/automated visitors/);
    const store = await shopify();
    open.push(store);
    await expect(audit({ url: store.url })).rejects.toThrow(/private or local/);
    await expect(audit({ url: 'ftp://example.com' })).rejects.toThrow(AuditError);
    await expect(audit({ url: 'not a site' })).rejects.toThrow(/not a web address/);
  }, 60_000);

  it('finds the seeded bugs of the demo shop and passes the fixed one', async () => {
    const [broken, fixed] = await Promise.all([run(startServer({ port: 0 }), { maxPages: 15 }), run(startServer({ port: 0, fixed: true }), { maxPages: 15 })]);
    expect(ids(broken.report)).toEqual(expect.arrayContaining(['consent-before', 'consent-after-reject', 'shop-missing-ga4-add_to_cart', 'shop-missing-meta-add_to_cart', 'params-ga4-warning', 'crawl-pii_in_url', 'crawl-http_error']));
    expect(broken.report.findings.map((f) => f.title)).toEqual(expect.arrayContaining(['Page views are counted more than once', 'Some pages have no tracking at all', 'Some pages send to another GA4 property']));
    expect(fixed.report.summary).toMatchObject({ errors: 0, complete: true, passed: true });
    expect(ids(fixed.report)).toEqual(['silent-tool']); // the demo's TikTok pixel reports purchases only
  }, 90_000);

  it('writes a report and monitoring files that run', async () => {
    const dir = await mkdtemp(path.join(tmpdir(), 'tagproof-audit-'));
    try {
      const { report, files } = await run(wooVi(), { outDir: dir });
      const written = await writeAudit(report, files, { dir, brandName: 'Acme <Agency>' });
      expect(written).toEqual(['audit.json', 'audit.html', 'audit.md', 'journeys.yaml', 'tracking-plan.yaml']);
      const html = await readFile(path.join(dir, 'audit.html'), 'utf8');
      expect(html).toContain('Acme &lt;Agency&gt;');
      expect(html).toContain('data:image/jpeg;base64,');
      const plan = await loadPlan(path.join(dir, 'tracking-plan.yaml'));
      const journeys = await loadJourneys(path.join(dir, 'journeys.yaml'), plan);
      const again = await scan(plan, { ...journeys, vendor_scripts: 'stub' });
      // The same gap on the phone comes back as a failure; steps still work and the computer visit passes.
      expect(again.issues.map((i) => `${i.rule} ${i.planEvent} ${i.device}`)).toEqual(['missing_event ga4.add_to_cart android', 'missing_event meta.AddToCart android']);
    } finally { await rm(dir, { recursive: true, force: true }); }
  }, 90_000);
});
