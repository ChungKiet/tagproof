/** After a repair: what is fixed, what is still there, what is new, and what nobody can tell. */
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { compare } from '../../src/audit/compare.js';
import type { AuditReport } from '../../src/audit/types.js';

const before = () => JSON.parse(readFileSync('server/internal/api/web/example-audit.json', 'utf8')) as AuditReport;
/** The same audit with nothing wrong any more. */
const repaired = (change: (r: AuditReport) => void = () => undefined) => { const r = before(); r.findings = []; r.matrix = r.matrix.map((c) => ({ ...c, count: 1 })); change(r); return r; };
const ids = (xs: { id: string }[]) => xs.map((x) => x.id);
const why = (now: AuditReport, id: string) => compare(before(), now).unsure.find((f) => f.id === id)?.why;

describe('checking again', () => {
  it('calls everything still there when nothing changed', () => {
    const c = compare(before(), before());
    expect(ids(c.open)).toEqual(ids(before().findings));
    expect([c.fixed, c.fresh, c.unsure, c.notes]).toEqual([[], [], [], []]);
  });

  it('calls it fixed when the same steps were done and the tools still send', () => {
    const c = compare(before(), repaired());
    expect(ids(c.fixed)).toEqual(ids(before().findings));
    expect(c.unsure).toEqual([]);
  });

  it('never closes what stands behind a step that was not reached', () => {
    const now = repaired((r) => { const v = r.visits.find((x) => x.device === 'phone')!; v.steps = v.steps.slice(0, 2); v.stopped = 'The product page did not open'; });
    expect(why(now, 'shop-missing-ga4-add_to_cart')).toBe('the step "Add to cart" was not reached on the phone: the product page did not open');
    expect(ids(compare(before(), now).fixed)).not.toContain('shop-missing-ga4-add_to_cart');
    const failed = repaired((r) => { for (const s of r.visits.flatMap((v) => v.steps)) if (s.role === 'add_to_cart') s.ok = false; });
    expect(why(failed, 'shop-missing-ga4-add_to_cart')).toMatch(/not reached/);
  });

  it('does not take a tool that fell silent for a repaired one', () => {
    const now = repaired((r) => { r.matrix = r.matrix.filter((c) => c.vendor !== 'meta'); });
    expect(why(now, 'shop-missing-meta-add_to_cart')).toMatch(/did not send the event/);
    expect(ids(compare(before(), now).fixed)).toContain('shop-missing-ga4-add_to_cart');
    // The step was done and the event did not come: that is the same problem, whatever it is called now.
    const none = repaired((r) => { for (const c of r.matrix) if (c.vendor === 'meta') c.count = 0; });
    expect(ids(compare(before(), none).open)).toContain('shop-missing-meta-add_to_cart');
  });

  it('needs the same product, the same page and the same device', () => {
    expect(why(repaired((r) => { r.product = { path: '/other', chosen: true }; }), 'shop-missing-ga4-add_to_cart')).toBe('another product was used (/other)');
    expect(why(repaired((r) => { r.product = null; }), 'shop-missing-ga4-add_to_cart')).toMatch(/no product/);
    const page = before().findings.find((f) => f.id.startsWith('crawl-'))!;
    expect(why(repaired((r) => { r.pages.opened = []; }), page.id)).toMatch(/was not opened this time/);
    const now = repaired((r) => { r.visits = r.visits.filter((v) => v.device !== 'phone'); r.devices = ['computer']; });
    expect(why(now, 'shop-missing-ga4-add_to_cart')).toBe('there was no visit on the phone this time');
    expect(compare(before(), now).notes.join()).toMatch(/devices differ/);
  });

  it('a broken page that nothing leads to any more is repaired, anything else on a removed page is unknown', () => {
    const old = before();
    const page = old.findings.find((f) => f.id.startsWith('crawl-'))!;
    const url = 'https://shop.example/old';
    old.findings = ['crawl-http_error', 'crawl-not_tracked'].map((id) => ({ ...page, id, seen: [{ ...page.seen![0], n: 0, url }] }));
    const c = compare(old, repaired((r) => { r.pages.gone = [url]; }));
    expect([ids(c.fixed), c.unsure.map((f) => f.why)]).toEqual([['crawl-http_error'], ['the page /old no longer exists']]);
  });

  it('finds the visit again after a shop got its banner', () => {
    const old = before();
    for (const v of old.visits) v.name = v.name === 'Refuses cookies' ? 'Does not answer' : 'Visits the site';
    const f = { ...old.findings[0], id: 'no-banner', seen: old.findings[0].seen!.map((s) => ({ ...s, visit: s.visit === 'Refuses cookies' ? 'Does not answer' : 'Visits the site' })) };
    old.findings = [f];
    expect(ids(compare(old, repaired()).fixed)).toEqual(['no-banner']);
  });

  it('says of a new finding when the earlier audit had not looked there', () => {
    const early = repaired((r) => { const v = r.visits.find((x) => x.device === 'phone')!; v.steps = v.steps.slice(0, 1); });
    const fresh = compare(early, before()).fresh;
    expect(fresh.find((f) => f.id === 'shop-missing-ga4-add_to_cart')!.why).toMatch(/did not look at this place/);
    expect(compare(repaired(), before()).fresh.every((f) => !f.why)).toBe(true);
  });

  it('knows a finding again that is only likely now, or left for one account', () => {
    const old = before(), now = before();
    old.findings = [{ ...old.findings[0], id: 'crawl-no_tracking' }, { ...old.findings[0], id: 'duplicate-ga4-add_to_cart' }];
    now.findings = [{ ...old.findings[0], id: 'crawl-no_tracking-check' }, { ...old.findings[0], id: 'duplicate-ga4-add_to_cart-G-OTHER' }];
    expect(ids(compare(old, now).open)).toEqual(['crawl-no_tracking-check', 'duplicate-ga4-add_to_cart-G-OTHER']);
  });

  it('cannot judge a report of an older version', () => {
    const old = before();
    old.findings.forEach((f) => { delete f.seen; });
    const c = compare(old, repaired());
    expect(c.fixed).toEqual([]);
    expect(c.unsure.length).toBe(old.findings.length);
  });
});
