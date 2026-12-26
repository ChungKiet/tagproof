/** Requirements come from a person; what the audit saw is only shown. */
import { describe, expect, it } from 'vitest';
import { friendly, productPathOf } from '../../src/audit/audit.js';
import { draftPlan, type PlanChoices } from '../../src/audit/plan-draft.js';
import type { AuditReport, VisitSummary } from '../../src/audit/types.js';
import { parseJourneys, parsePlan } from '../../src/config.js';

const step = (role: string, action: object, events: string[] = [], ok = true) => ({ name: `Step ${role}`, role, action, ok, url: '', hits: events.map((event) => ({ destination: 'ga4', event })), trackers: [] });
const walk = (device: string, checkout = true): VisitSummary => ({
  name: 'Accepts cookies', device, ...(checkout ? {} : { stopped: 'No checkout button was found in the cart' }),
  steps: [
    step('home', { goto: '/' }), step('accept', { click: '#yes', consent: 'granted' }), step('product', { goto: '/p/1' }, ['page_view', 'view_item']),
    step('add_to_cart', { click: '#add' }, ['add_to_cart']), step('cart', { goto: '/cart' }, ['page_view']), ...(checkout ? [step('checkout', { click: '#go' })] : []),
  ],
});
const report = (visits = [walk('computer'), walk('phone', false)]) => ({
  origin: 'https://shop.example', tools: [{ key: 'ga4', name: 'GA4', ids: ['G-SEEN1234'], hits: 9 }],
  visits: [...visits, { name: 'Refuses cookies', device: 'computer', steps: [step('home', { goto: '/' }), step('reject', { click: '#no', consent: 'denied' }), step('browse', { goto: '/' })] }],
}) as unknown as AuditReport;
const draft = (c: PlanChoices, r = report()) => draftPlan(r, c);
const files = (c: PlanChoices, r = report()) => {
  const { result, errors } = draft(c, r);
  expect(errors).toEqual([]);
  const plan = parsePlan(result!.plan);
  return { plan, journeys: parseJourneys(result!.journeys, plan), result: result! };
};
const fields = (c: PlanChoices, r = report()) => draft(c, r).errors.map((e) => e.field);
const pay = [{ do: 'type' as const, name: 'Email', value: 'a@b.example' }, { do: 'press' as const, name: 'Pay now' }];

describe('a site that does not open', () => {
  it('says what to do and leaves the browser\'s own words to the log', () => {
    expect(friendly('page.goto: net::ERR_UNSAFE_PORT at http://a.example:9/\nCall log:\n - navigating', 'a.example')).toBe('a.example could not be opened. Check the address, then try again. (ERR_UNSAFE_PORT)');
    expect(friendly('page.goto: something new', 'a.example')).not.toMatch(/page\.goto/);
    expect(friendly('net::ERR_CERT_DATE_INVALID', 'a.example')).toContain('http://');
  });
});

describe('requirements without YAML', () => {
  it('refuses a purchase that presses the same button twice', () => {
    const d = draft({ actions: ['begin_checkout'], consent: 'none', purchase: { test: true, by: 'Owner', steps: [...pay, { do: 'press', name: 'pay now' }] } } as PlanChoices);
    expect(d.result).toBeNull();
    expect(d.errors).toEqual([{ field: 'purchase_steps', message: 'Step 3: "pay now" is pressed twice. That could place a second order.' }]);
  });

  it('opens the start page with the key that the audit hid, and other pages without it', () => {
    const r = report();
    for (const v of r.visits) for (const s of v.steps) {
      if (s.role === 'home') s.action = { goto: '/?lang=en&token=***' };
      if (s.role === 'product') s.action = { goto: '/p/1?token=***&variant=2' };
    }
    const gotos = (address?: string) => files({ actions: ['page_view'], consent: 'none', address }, r).journeys.journeys[0].steps.flatMap((s) => s.goto ?? []);
    expect(gotos('https://shop.example/?lang=en&token=abc').slice(0, 2)).toEqual(['/?lang=en&token=abc', '/p/1?variant=2']);
    expect(gotos().slice(0, 2)).toEqual(['/?lang=en', '/p/1?variant=2']);
  });

  it('shows what the audit saw and requires none of it', () => {
    const d = draft({});
    expect(d.result).toBeNull();
    expect(d.ga4Ids).toEqual(['G-SEEN1234']);
    expect(d.actions.map((a) => a.seen)).toEqual(['Sent on the computer and phone.', 'Sent on the computer and phone.', 'Sent on the computer and phone.', 'Not sent on the computer and phone.', 'Not sent on the computer.']);
    expect(d.errors.map((e) => e.field)).toEqual(['actions', 'consent']);
    const { plan, result } = files({ actions: ['begin_checkout'], consent: 'cookieless' });
    expect(plan.events.map((e) => e.id)).toEqual(['ga4.begin_checkout']); // view_item was seen, and nobody asked for it
    expect(plan.events[0].params).toEqual({});
    expect(plan.events[0].tracking_id).toBeUndefined();
    expect(result.untested.join()).toContain('Looks at a product (view_item): not required');
  });

  it('puts each requirement at its step, also one the site does not meet today', () => {
    const { plan, journeys, result } = files({ measurement_id: 'g-mine1234', actions: ['page_view', 'view_item', 'begin_checkout'], value: true, currency: 'usd', items: true, once: true, consent: 'strict' });
    expect(plan.consent).toEqual({ required: true, allow_ga4_cookieless_pings: false });
    expect(plan.events[1]).toMatchObject({ tracking_id: 'G-MINE1234', items: { required: true }, params: { value: { required: true }, currency: { enum: ['USD'] } } });
    expect(plan.events[0].params).toEqual({}); // a page has no price
    expect(journeys.journeys.map((j) => j.name)).toEqual(['Customer on a computer', 'Customer on a phone', 'Visitor refuses cookies']);
    expect(journeys.journeys[0].steps.map((s) => s.expect)).toEqual([[], [], ['ga4.page_view', 'ga4.view_item'], [], ['ga4.page_view'], ['ga4.begin_checkout']]);
    expect(result.requirements[2]).toMatchObject({ on: ['computer'], gaps: ['Not checked on the phone: no checkout button was found in the cart.'] });
  });

  it('keeps a requirement on every device, also where no visit gets to it', () => {
    const { plan, result } = files({ actions: ['begin_checkout'], consent: 'none' });
    expect(plan.events[0].required_on).toEqual(['desktop-chrome', 'android']);
    expect(result.unreachable).toBe(1);
    const one = files({ actions: ['begin_checkout'], consent: 'none', devices: ['computer'] });
    expect(one.plan.events[0].required_on).toEqual(['desktop-chrome']);
    expect(one.journeys.journeys.map((j) => j.name)).toEqual(['Customer on a computer']);
    expect([one.result.unreachable, one.result.untested.join()]).toEqual([0, expect.stringContaining('Anything on the phone: you left it out.')]);
    expect(fields({ actions: ['page_view'], consent: 'none', devices: [] })).toEqual(['devices']);
    const broken = report([walk('computer'), { ...walk('phone'), steps: [] }]);
    expect(fields({ actions: ['page_view'], consent: 'none', devices: ['phone'] }, broken)).toEqual(['devices']);
    expect(files({ actions: ['page_view'], consent: 'none' }, broken).result.requirements[0].gaps).toHaveLength(1);
  });

  it('checks no consent when none is needed, and says what a missing banner means', () => {
    const { plan, journeys } = files({ actions: ['page_view'], consent: 'none' });
    expect([plan.consent.required, journeys.other_tools, journeys.journeys.length]).toEqual([false, false, 2]);
    expect(journeys.journeys[0].steps[0].expect).toHaveLength(1);
    const bare = report(); for (const v of bare.visits) v.steps = v.steps.filter((s) => !['accept', 'reject'].includes(s.role));
    expect(files({ actions: ['page_view'], consent: 'strict' }, bare).result.consent[1]).toContain('no cookie banner');
  });

  it('never writes a purchase without permission', () => {
    const off = files({ actions: ['view_item'], consent: 'none', purchase: { test: false, by: 'the owner', steps: pay } });
    expect(off.result.plan + off.result.journeys).not.toMatch(/purchase|Pay now/);
    expect(off.result.ordersPerRun).toBe(0);
    expect(fields({ consent: 'none', purchase: { test: true, steps: pay } })).toEqual(['purchase_by']);
    expect(fields({ consent: 'none', purchase: { test: true, by: 'the owner' } })).toEqual(['purchase_steps']);
    expect(fields({ consent: 'none', purchase: { test: true, by: 'x', steps: pay } }, report([walk('computer', false)]))).toEqual(['purchase_steps']);
  });

  it('places one order per run when it is allowed, and looks for a second purchase after a reload', () => {
    const { plan, journeys, result } = files({ consent: 'strict', purchase: { test: true, by: 'the owner', steps: pay } });
    expect(plan.events).toHaveLength(1);
    expect(plan.description).toContain('Test orders were allowed by the owner');
    const buying = journeys.journeys.filter((j) => j.steps.some((s) => s.name?.includes('Pay now')));
    expect(buying.map((j) => j.devices)).toEqual([['desktop-chrome']]);
    expect(buying[0].steps.slice(-2)).toMatchObject([{ expect: ['ga4.purchase'] }, { reload: true, expect_none: ['ga4.purchase'] }]);
    expect(result.ordersPerRun).toBe(1);
    expect(journeys.journeys.map((j) => j.places_order)).toEqual([...journeys.journeys.slice(1).map(() => false), true]);
    expect(plan.events[0].required_on).toEqual(['desktop-chrome']);
  });

  it('refuses a number that could be a real card, and explains other mistakes', () => {
    const card = (value: string) => fields({ consent: 'none', purchase: { test: true, by: 'x', steps: [{ do: 'type', name: 'Card', value }] } });
    expect(card('4539 1488 0343 6467')).toEqual(['purchase_steps']);
    expect(card('4242 4242 4242 4242')).toEqual([]);
    expect(card('1')).toEqual([]);
    expect(fields({ actions: ['view_item'], consent: 'none', measurement_id: 'UA-1-1' })).toEqual(['measurement_id']);
    expect(fields({ actions: ['view_item'], consent: 'none', value: true, currency: 'dollar' })).toEqual(['currency']);
    expect(fields({ actions: ['view_item'], consent: 'none', currency: 'USD' })).toEqual(['currency']);
    expect(fields({ actions: ['made_up'], consent: 'none' })).toEqual(['actions', 'actions']);
  });

  it('asks for a new audit when the old one has no steps to repeat', () => {
    const old = report(); for (const v of old.visits) for (const s of v.steps) delete s.action;
    expect(draft({ actions: ['page_view'], consent: 'none' }, old).errors[0].message).toContain('Run the audit again');
  });
});

describe('a product picked by a person', () => {
  const at = (p: string) => productPathOf(p, new URL('https://www.shop.example/en/'), 'shop.example');
  it('takes any way to write an address of the same site', () => {
    expect([at('/p/1?v=2'), at('shop.example/p/1'), at('https://www.shop.example/p/1#top')]).toEqual(['/p/1?v=2', '/p/1', '/p/1']);
  });
  it('refuses another site instead of opening the same path here', () => {
    for (const p of ['https://other.example/p/1', '//other.example/p/1', 'shop.example.evil.example/p']) expect(() => at(p)).toThrow('Choose a product of the same site');
    for (const p of ['javascript:alert(1)', 'mailto:a@b.example']) expect(() => at(p)).toThrow();
    expect(() => at('https://shop.example/')).toThrow('start page');
  });
});
