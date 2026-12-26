import { describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { evaluate } from '../../src/rules/index.js';
import type { Hit, RunResult } from '../../src/types.js';

const plan = parsePlan(`
name: test
consent: { required: true }
ignore_events: ["gtm.*"]
events:
  - id: ga4.purchase
    destination: ga4
    event: purchase
    params:
      transaction_id: { type: string, required: true }
      value: { type: number, required: true, min: 0.01 }
      currency: { type: string, required: true, enum: [USD, EUR] }
    items: { required: true, required_fields: [item_id, price] }
    unique_by: transaction_id
  - id: meta.Purchase
    destination: meta
    event: Purchase
    params:
      value: { type: number, required: true }
    require_event_id: true
consistency:
  - events: [ga4.purchase, meta.Purchase]
    fields: [value]
`);

const journeys = parseJourneys(`
base_url: http://shop.test
journeys:
  - name: buy
    steps:
      - goto: /checkout
      - click: "#pay"
        expect: [ga4.purchase, meta.Purchase]
        expect_value: { selector: "#total", events: [ga4.purchase] }
      - reload: true
        expect_none: [ga4.purchase]
`, plan);

let n = 0;
function hit(partial: Partial<Hit> & Pick<Hit, 'destination' | 'event'>): Hit {
  return {
    id: `h${++n}`,
    params: {},
    request: { url: 'https://x.test/', method: 'GET' },
    pageUrl: 'http://shop.test/',
    timestamp: 0,
    stepIndex: 1,
    userConsent: 'granted',
    ...partial,
  };
}

const goodGa4 = () => hit({
  destination: 'ga4', event: 'purchase', consentSignal: { raw: 'G111', adStorage: 'granted', analyticsStorage: 'granted' },
  params: { transaction_id: 'T1', value: 29, currency: 'USD' }, items: [{ item_id: 'p1', price: 29 }],
});
const goodMeta = () => hit({ destination: 'meta', event: 'Purchase', params: { value: 29 }, eventId: 'e1' });

function run(hits: Hit[], extra: Partial<RunResult> = {}): RunResult {
  return {
    journey: 'buy', device: 'desktop-chrome', browser: 'chromium', hits, sensitiveValues: [], startedAt: '', durationMs: 0,
    steps: [
      { index: 0, label: 'goto /checkout', ok: true, url: 'http://shop.test/checkout', durationMs: 1 },
      { index: 1, label: 'click #pay', ok: true, url: 'http://shop.test/thanks', durationMs: 1, domValues: { '#total': 29 } },
      { index: 2, label: 'reload', ok: true, url: 'http://shop.test/thanks', durationMs: 1 },
    ],
    ...extra,
  };
}

const rules = (hits: Hit[], extra?: Partial<RunResult>) => evaluate(plan, journeys, [run(hits, extra)]).issues.map((i) => i.rule).sort();

describe('rules', () => {
  it('passes a correct purchase', () => {
    expect(rules([goodGa4(), goodMeta()])).toEqual([]);
  });

  it('flags a missing event and reports it as never observed', () => {
    expect(rules([goodGa4()])).toEqual(['missing_event', 'never_observed']);
  });

  it('flags a double-fired purchase both per step and per transaction', () => {
    expect(rules([goodGa4(), goodGa4(), goodMeta()])).toEqual(['duplicate_event', 'duplicate_transaction']);
  });

  it('flags a purchase re-sent on reload', () => {
    expect(rules([goodGa4(), { ...goodGa4(), stepIndex: 2 }, goodMeta()])).toEqual(['duplicate_transaction', 'unexpected_event']);
  });

  it('validates params: missing, type, enum and items', () => {
    const bad = goodGa4();
    bad.params = { value: '29', currency: 'VND' };
    bad.items = [{ item_id: 'p1' }];
    const meta = goodMeta();
    expect(rules([bad, meta])).toEqual(['invalid_value', 'item_missing_field', 'missing_param', 'wrong_type']);
  });

  it('compares the tracked value with the page and across tools', () => {
    const ga4 = goodGa4();
    ga4.params.value = 24;
    expect(rules([ga4, goodMeta()])).toEqual(['cross_tool_mismatch', 'value_mismatch']);
  });

  it('accepts and explains the GA4 value: goods 24, shipping 5, paid 29', () => {
    const lone = (params: Record<string, number>, items: { price?: number; quantity?: number }[]) =>
      evaluate({ ...plan, consistency: [] }, { ...journeys, journeys: [{ ...journeys.journeys[0], steps: journeys.journeys[0].steps.map((s) => ({ ...s, expect_value: undefined })) }] },
        [run([{ ...goodGa4(), params: { transaction_id: 'T1', currency: 'USD', ...params }, items: items.map((i) => ({ item_id: 'p', ...i })) }, goodMeta()])]).issues.map((i) => i.rule);
    expect(lone({ value: 24, shipping: 5 }, [{ price: 24 }])).toEqual([]);
    expect(lone({ value: 29, shipping: 5 }, [{ price: 24, quantity: 1 }])).toEqual(['value_with_shipping']);
    expect(lone({ value: 55.5, shipping: 5, tax: 2.5 }, [{ price: 12, quantity: 3 }, { price: 12 }])).toEqual(['value_with_shipping']); // 48 + 7.50
    expect(lone({ value: 48, shipping: 5, tax: 2.5 }, [{ price: 12, quantity: 3 }, { price: 12 }])).toEqual([]);
    expect(lone({ value: 43.2, shipping: 5 }, [{ price: 12, quantity: 4 }])).toEqual([]); // an order discount: not our business
    expect(lone({ value: 29 }, [{ price: 24 }])).toEqual([]); // nothing says where the 5 comes from
    expect(lone({ value: 0.3, shipping: 0 }, [{ price: 0.1, quantity: 3 }])).toEqual([]); // rounding
  });

  it('says what was sent, not that revenue was multiplied', () => {
    const text = (hits: Hit[]) => evaluate({ ...plan, events: plan.events.map((e) => (e.id === 'meta.Purchase' ? { ...e, unique_by: 'order_id' } : e)) }, journeys, [run(hits)]).issues.filter((i) => i.rule === 'duplicate_transaction').map((i) => i.message).join();
    expect(text([goodGa4(), goodGa4(), goodGa4(), goodGa4(), goodMeta()])).toMatch(/sent 4 times .*GA4 normally keeps one purchase per transaction_id and user/);
    const meta = (eventId?: string) => ({ ...goodMeta(), eventId, params: { value: 29, order_id: 'T1' } });
    expect(text([goodGa4(), meta('e1'), meta('e1')])).toMatch(/same event id/);
    expect(text([goodGa4(), meta('e1'), meta('e2')])).toMatch(/do not share an event id/);
    for (const t of [text([goodGa4(), goodGa4()]), text([meta(), meta()])]) expect(t).not.toMatch(/counted \d+x/);
  });

  it('a step that could not run leaves events unchecked, not missing', () => {
    const steps = [{ index: 0, label: 'goto /checkout', ok: false, error: 'BOTCHECK 403', url: '', durationMs: 1 }];
    const r = evaluate(plan, journeys, [run([], { steps })]);
    expect(r.issues.map((i) => i.rule)).toEqual(['step_failed']);
    expect(r.issues[0].message).toContain('Not checked: ga4.purchase, meta.Purchase.');
    expect(r.coverage.every((c) => c.notChecked)).toBe(true);
  });

  it('warns when a Meta purchase has no event id', () => {
    const meta = goodMeta();
    delete meta.eventId;
    const issues = evaluate(plan, journeys, [run([goodGa4(), meta])]).issues;
    expect(issues).toHaveLength(1);
    expect(issues[0]).toMatchObject({ rule: 'missing_event_id', severity: 'warning' });
  });

  it('detects typed personal data and email addresses sent to vendors', () => {
    const ga4 = goodGa4();
    ga4.request = { url: 'https://region1.google-analytics.com/g/collect?v=2&dl=https%3A%2F%2Fshop.test%2Fthanks%3Femail%3Djane%2540example.com', method: 'POST' };
    const meta = goodMeta();
    meta.request = { url: 'https://www.facebook.com/tr/?ev=Purchase&cd[customer]=Jane%20Doe&ud[em]=hashedvalue&pmd[description]=Write%20to%20shop%40gmail.com', method: 'GET' };
    const issues = evaluate(plan, journeys, [run([ga4, meta], { sensitiveValues: ['Jane Doe'] })]).issues;
    expect(issues.map((i) => [i.rule, i.details?.field])).toEqual([['pii_leak', 'dl'], ['pii_leak', 'cd[customer]']]);
    expect(issues[0].message).toContain('j***@example.com');
  });

  it('is one issue that names every step it was seen in', () => {
    const leak = (stepIndex: number) => hit({ destination: 'meta', event: 'PageView', stepIndex, request: { url: 'https://www.facebook.com/tr/?ev=PageView&dl=x%3Dshop%40gmail.com', method: 'GET' } });
    const leaks = (...steps: number[]) => evaluate(plan, journeys, [run(steps.map(leak))]).issues.filter((i) => i.rule === 'pii_leak');
    expect(leaks(0, 2, 2, 0)).toMatchObject([{ stepIndex: 0, steps: [0, 2], details: { occurrences: 4 } }]);
    expect(leaks(1, 1)[0].steps).toBeUndefined();
  });

  it('finds PII inside JSON bodies (TikTok advanced matching) but accepts hashes', () => {
    const tiktok = (email: string) => hit({
      destination: 'tiktok', event: 'CompletePayment',
      request: { url: 'https://analytics.tiktok.com/api/v2/pixel', method: 'POST', body: JSON.stringify({ event: 'CompletePayment', context: { user: { email } } }) },
    });
    const pii = (h: Hit) => evaluate(plan, journeys, [run([goodGa4(), goodMeta(), h], { sensitiveValues: ['jane@example.com'] })]).issues.filter((i) => i.rule === 'pii_leak');
    const [leak] = pii(tiktok('jane@example.com'));
    expect(leak.details?.field).toBe('context.user.email');
    expect(leak.message).toMatch(/^TikTok Pixel .*SHA-256/);
    expect(pii(tiktok('f'.repeat(64)))).toEqual([]);
  });

  it('enforces the cookie banner', () => {
    const before = (h: Hit) => ({ ...h, userConsent: 'unknown' as const, stepIndex: 0 });
    // GA4 with Consent Mode "denied" is allowed before consent; Meta is not.
    const cookieless = before({ ...goodGa4(), event: 'page_view', consentSignal: { raw: 'G100', adStorage: 'denied', analyticsStorage: 'denied' } });
    const noSignal = before({ ...goodGa4(), event: 'page_view', consentSignal: undefined });
    const metaEarly = before({ ...goodMeta(), event: 'PageView' });
    const base = [goodGa4(), goodMeta()];
    expect(rules([...base, cookieless])).toEqual(['unplanned_event']);
    expect(rules([...base, noSignal])).toEqual(['consent_violation', 'unplanned_event']);
    expect(rules([...base, metaEarly])).toEqual(['consent_violation', 'unplanned_event']);
    // TikTok has no consent signal, so it is treated like Meta; Google Ads follows Consent Mode like GA4.
    const tiktokEarly = before(hit({ destination: 'tiktok', event: 'Pageview' }));
    const gadsCookieless = before(hit({ destination: 'gads', event: 'remarketing', consentSignal: { raw: 'G100', adStorage: 'denied', analyticsStorage: 'denied' } }));
    const gadsGranted = before(hit({ destination: 'gads', event: 'remarketing', consentSignal: { raw: 'G111', adStorage: 'granted', analyticsStorage: 'granted' } }));
    expect(rules([...base, tiktokEarly])).toEqual(['consent_violation', 'unplanned_event']);
    expect(rules([...base, gadsCookieless])).toEqual(['unplanned_event']);
    const [violation] = evaluate(plan, journeys, [run([...base, gadsGranted])]).issues.filter((i) => i.rule === 'consent_violation');
    expect(violation.message).toMatch(/^Google Ads sent "remarketing" before .*gcs=G111/);
  });

  it('warns when the user accepted but GA4 still reports denied storage', () => {
    const ga4 = goodGa4();
    ga4.consentSignal = { raw: 'G100', adStorage: 'denied', analyticsStorage: 'denied' };
    expect(rules([ga4, goodMeta()])).toEqual(['consent_not_updated']);
  });

  it('ignores events matching ignore_events and reports failed steps', () => {
    const steps = run([]).steps.slice(0, 2);
    steps[1] = { ...steps[1], ok: false, error: 'Timeout' };
    const issues = evaluate(plan, journeys, [run([hit({ destination: 'datalayer', event: 'gtm.load' })], { steps })]).issues;
    expect(issues.map((i) => i.rule)).toEqual(['step_failed']);
  });
});

describe('config validation', () => {
  it('rejects journeys that reference unknown plan events', () => {
    expect(() => parseJourneys('base_url: http://x.test\njourneys:\n  - name: a\n    steps:\n      - goto: /\n        expect: [ga4.nope]\n', plan)).toThrow(/unknown plan event "ga4.nope"/);
  });

  it('rejects steps with two actions', () => {
    expect(() => parseJourneys('base_url: http://x.test\njourneys:\n  - name: a\n    steps:\n      - goto: /\n        click: "#a"\n', plan)).toThrow(/exactly one action/);
  });
});

describe('fingerprints', () => {
  it('are unique within a scan and stable across scans with different values', () => {
    const bad = (value: unknown, txn: string) => hit({
      destination: 'ga4', event: 'purchase', params: { transaction_id: txn, value: value as string, currency: 'GBP' },
    });
    const first = evaluate(plan, journeys, [run([bad('24', 'T1'), bad('24', 'T1')])]).issues;
    const second = evaluate(plan, journeys, [run([bad('31.5', 'T9'), bad('31.5', 'T9')])]).issues;
    const fps = (list: typeof first) => list.map((i) => i.fingerprint).sort();
    expect(first.length).toBeGreaterThan(3);
    expect(new Set(fps(first)).size).toBe(first.length);
    expect(fps(second)).toEqual(fps(first));
    for (const i of first) {
      expect(i.fingerprint).not.toMatch(/T1|24/); // never values, only what the problem is about
      expect(i.fingerprint).toMatch(/^(buy\|desktop-chrome|\(all\)\|\(all\))\|/); // scan-wide checks use (all)
    }
  });
});

describe('other tools and cookies', () => {
  const file = parseJourneys(`
base_url: http://shop.test
other_tools: true
journeys:
  - name: refuse
    steps:
      - goto: /
      - { click: "#no", consent: denied }
      - goto: /about
`, plan);
  const visit = (trackers: RunResult['trackers'], cookies: string[][]): RunResult => ({
    journey: 'refuse', device: 'desktop-chrome', browser: 'chromium', hits: [], sensitiveValues: [], startedAt: '', durationMs: 0, trackers,
    steps: cookies.map((trackingCookies, index) => ({ index, label: '', ok: true, url: '', durationMs: 0, trackingCookies })),
  });
  const found = (r: RunResult) => evaluate(plan, file, [r]).issues.filter((i) => i.rule === 'consent_violation').map((i) => `${i.severity} ${i.stepIndex} ${i.message}`);
  const t = (stepIndex: number, userConsent: 'unknown' | 'denied') => ({ key: 'clarity', url: '', stepIndex, userConsent });

  it('holds them to the consent choice', () => {
    expect(found(visit([t(0, 'unknown'), t(0, 'unknown'), t(2, 'denied')], [['_ttp'], ['_ttp'], ['_ttp']]))).toEqual([
      'error 0 Microsoft Clarity received data before the user answered the cookie banner.',
      'error 2 Microsoft Clarity received data after the user rejected cookies.',
      'error 0 Tracking cookies are stored before the user answered the cookie banner: _ttp (TikTok Pixel).',
      'warning 2 Tracking cookies are stored after the user rejected cookies: _ttp (TikTok Pixel).',
    ]);
  });
  it('accepts a request under way at the moment of refusing, and clean visits', () => {
    expect(found(visit([t(1, 'denied')], [[], [], []]))).toEqual([]);
  });
});
