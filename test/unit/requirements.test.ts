/** A required event that nobody could check is never a pass. */
import { describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { isOrderEvent, maybeOrder } from '../../src/orders.js';
import { evaluate } from '../../src/rules/index.js';
import type { Hit, RunResult } from '../../src/types.js';

const plan = (events: object[]) => parsePlan(JSON.stringify({ name: 'p', report_unplanned: false, events: events.map((e) => ({ destination: 'ga4', ...e })) }));
const hit = (event: string, stepIndex: number) => ({ id: `${event}${stepIndex}`, destination: 'ga4', event, params: {}, request: { url: '', method: 'GET' }, pageUrl: '', timestamp: 0, stepIndex, userConsent: 'granted' }) as Hit;
const run = (journey: string, device: string, ok: boolean[], hits: Hit[], unread?: number): RunResult => ({ journey, device, browser: 'chromium', hits, sensitiveValues: [], startedAt: '', durationMs: 0, steps: ok.map((x, index) => ({ index, label: `s${index}`, ok: x, url: '', durationMs: 0, ...(index === unread ? { unread: ['ga4' as const] } : {}) })) });
const both = plan([{ id: 'pv', event: 'page_view', required_on: ['desktop-chrome', 'android'] }, { id: 'bc', event: 'begin_checkout', required_on: ['desktop-chrome', 'android'] }, { id: 'ref', event: 'scroll' }]);
const file = (journeys: object[], p = both) => parseJourneys(JSON.stringify({ base_url: 'https://a.example', journeys }), p);
const go = { goto: '/' };
const states = (r: ReturnType<typeof evaluate>, id: string) => Object.fromEntries((r.coverage.find((c) => c.planEvent === id)!.devices ?? []).map((d) => [d.device, d.status]));

describe('required events', () => {
  const f = file([{ name: 'pc', steps: [{ ...go, expect: ['pv'] }, { ...go, expect: ['bc'] }] }, { name: 'phone', steps: [{ ...go, expect: ['pv'] }] }]);

  it('keeps the answer apart for each device', () => {
    const r = evaluate(both, f, [run('pc', 'desktop-chrome', [true, true], [hit('page_view', 0), hit('begin_checkout', 1)]), run('phone', 'android', [true], [hit('page_view', 0)])]);
    expect(states(r, 'pv')).toEqual({ 'desktop-chrome': 'sent', android: 'sent' });
    expect(states(r, 'bc')).toEqual({ 'desktop-chrome': 'sent', android: 'not_checked' });
    expect(r.issues.map((i) => [i.rule, i.device, i.severity])).toEqual([['requirement_not_checked', 'android', 'warning'], ['never_observed', '(all)', 'warning']]);
    expect(r.coverage[2].devices).toBeUndefined(); // for reference only
  });

  it('tells a missing event from a step that did not run and from a request nobody could read', () => {
    const at = (ok: boolean[], unread?: number) => evaluate(both, f, [run('pc', 'desktop-chrome', ok, [hit('page_view', 0)], unread)]);
    expect(states(at([true, true]), 'bc')).toEqual({ 'desktop-chrome': 'missing', android: 'not_checked' });
    expect(at([true, true]).issues).toContainEqual(expect.objectContaining({ rule: 'missing_event', severity: 'error', planEvent: 'bc' }));
    expect(states(at([true, false]), 'bc')['desktop-chrome']).toBe('not_checked');
    expect(states(at([true, true], 1), 'bc')['desktop-chrome']).toBe('not_checked');
    // One finding each: the failed step says it already.
    expect(at([true, false]).issues.filter((i) => i.device === 'desktop-chrome' && i.planEvent === 'bc')).toEqual([]);
  });

  it('is not satisfied by an event seen where no step asked for it', () => {
    const r = evaluate(both, f, [run('pc', 'desktop-chrome', [true, true], [hit('page_view', 0), hit('begin_checkout', 1)]), run('phone', 'android', [true], [hit('page_view', 0), hit('begin_checkout', 0)])]);
    expect(states(r, 'bc').android).toBe('not_checked');
  });

  it('takes what a step expects as required too, and min 0 not', () => {
    const p = plan([{ id: 'a', event: 'a' }, { id: 'b', event: 'b' }]);
    const r = evaluate(p, file([{ name: 'j', steps: [{ ...go, expect: ['a', { event: 'b', min: 0 }] }] }], p), [run('j', 'iphone', [true], [hit('a', 0)])]);
    expect([states(r, 'a'), states(r, 'b')]).toEqual([{ iphone: 'sent' }, {}]);
    expect(r.issues.map((i) => i.rule)).toEqual(['never_observed']);
  });

  it('says what an order nobody allowed leaves open, once', () => {
    const p = plan([{ id: 'buy', event: 'purchase', required_on: ['desktop-chrome'] }]);
    const r = evaluate(p, file([{ name: 'Order', places_order: true, steps: [{ ...go, expect: ['buy'] }] }], p), [], [{ journey: 'Order', device: 'desktop-chrome', reason: 'no order was allowed in this run' }]);
    expect(r.coverage[0].devices).toEqual([{ device: 'desktop-chrome', status: 'not_checked', reason: 'no order was allowed in this run' }]);
    expect(r.issues.map((i) => [i.rule, i.journey])).toEqual([['requirement_not_checked', 'Order']]);
  });
});

describe('a journey that may place an order', () => {
  const p = plan([{ id: 'ga4.purchase', event: 'purchase' }, { id: 'lead', event: 'generate_lead' }, { id: 'booking', event: 'booked', unique_by: 'booking_id' }]);
  const look = (j: object) => maybeOrder(file([{ name: 'j', ...j }], p).journeys[0], p);

  it.each([
    [{ steps: [{ goto: '/thanks', expect: ['ga4.purchase'] }] }, 'it expects ga4.purchase'],
    [{ steps: [{ click: '#go', expect: [{ event: 'booking', min: 1 }] }] }, 'it expects booking'],
    [{ steps: [{ click: '[data-testid=place-order]' }] }, 'it clicks "[data-testid=place-order]"'],
    [{ steps: [{ name: 'Pay now', click: '#b7' }] }, 'it clicks "Pay now"'],
    [{ name: 'Test order', steps: [go] }, 'its name says so'],
    [{ steps: [{ click: 'text=Checkout' }, { click: '#send-form', expect: ['lead'] }] }, undefined],
    [{ steps: [{ reload: true, expect: [{ event: 'ga4.purchase', min: 0 }], expect_none: ['ga4.purchase'] }] }, undefined],
    [{ places_order: false, steps: [{ goto: '/thanks', expect: ['ga4.purchase'] }] }, undefined],
  ])('%j', (j, why) => { expect(look(j)).toBe(why); });

  it('knows the names shops give a finished order', () => {
    for (const e of ['purchase', 'Purchase', 'CompletePayment', 'PlaceAnOrder', 'order_completed', 'Order Completed', 'checkout_completed', 'order_placed', 'payment_success', 'orderConfirmation']) expect(isOrderEvent(e), e).toBe(true);
    for (const e of ['begin_checkout', 'InitiateCheckout', 'add_payment_info', 'generate_lead', 'order_history', 'view_item', 'sign_up_completed']) expect(isOrderEvent(e), e).toBe(false);
  });

  it('may not contain two orders', () => {
    const order = (...steps: object[]) => () => file([{ name: 'j', places_order: true, steps }], p);
    expect(order({ click: '#a', expect: ['ga4.purchase'] }, go, { click: '#b', expect: ['ga4.purchase'] })).toThrow('two orders (steps 1 and 3)');
    expect(order({ click: '#place-order' }, { click: '#place-order' })).toThrow('two orders');
    expect(order({ click: '#place-order' }, { name: 'Confirm payment', click: '#ok', expect: ['ga4.purchase'] }, { reload: true, expect_none: ['ga4.purchase'] })).not.toThrow();
  });
});
