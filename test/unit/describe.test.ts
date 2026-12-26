import { describe as group, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { describe, describeText } from '../../src/describe.js';

const PLAN = `
name: p
consent: { required: true, allow_ga4_cookieless_pings: false }
events:
  - { id: view, destination: ga4, event: view_item, tracking_id: G-ABC123, required_on: [desktop-chrome, android], params: { currency: { type: string, required: true, enum: [USD] }, coupon: { type: string }, qty: { type: number, required: true, min: 1, max: 9 } }, items: { required: true, min: 2, required_fields: [item_id, price] } }
  - { id: buy, destination: meta, event: Purchase, description: 'Order placed', unique_by: order_id, server: required, require_event_id: true }
  - { id: spare, destination: ga4, event: search }
consistency:
  - { events: [view, buy], fields: [value, currency] }
`;
const JOURNEYS = `
base_url: https://user:secret@shop.example/
devices: [desktop-chrome, iphone]
journeys:
  - name: Look
    steps:
      - goto: /?token=abcdef123456
        expect_none: [view]
      - { click: '#yes', consent: granted, name: Accept }
      - { goto: /p, name: Product, expect: [view] }
  - name: Order
    devices: [desktop-chrome, iphone]
    places_order: true
    steps:
      - { click: '#buy', name: Buy, expect: [{ event: buy }] }
`;
const of = (journeys = JOURNEYS, plan = PLAN, o = {}) => { const p = parsePlan(plan); return describe(p, parseJourneys(journeys, p), o); };
const req = (d: ReturnType<typeof of>, id: string) => d.requirements.find((r) => r.id === id)!;

group('a plan in words', () => {
  it('says what, where, when and who receives it', () => {
    const d = of(), view = req(d, 'view');
    expect(view).toMatchObject({ tool: 'GA4', event: 'view_item', label: 'GA4 view_item', to: 'G-ABC123', on: ['Desktop Chrome', 'iPhone'], when: ['after cookies are accepted'], optional: false });
    expect(view.must).toEqual(['currency: USD', 'qty: a number, from 1 to 9', 'coupon, if it is sent: a text', '2 products or more, each with item_id and price', 'sent once, not twice', 'not sent at "goto /?token=***"']);
    expect(d.other).toEqual(['GA4 view_item and Meta Pixel Purchase must agree on value and currency.', 'Events that are not in this list are reported.']);
    expect(JSON.stringify(d)).not.toMatch(/secret|abcdef123456/);
  });

  it('does not hide what is not checked', () => {
    const d = of();
    expect(req(d, 'view').gaps).toEqual(['Required on Android, but no visit there gets to it. Until one does, no scan can pass']);
    expect(req(d, 'buy')).toMatchObject({ on: ['Desktop Chrome'], gaps: ['Only checked when a person starts a scan with a test order ("Order")', 'What the server sends is not checked: server events are off'] }); // one order, whatever the devices
    expect(req(d, 'buy').must).toEqual(['an event id', 'each order_id only once']);
    expect(req(of(JOURNEYS, PLAN, { serverEvents: true }), 'buy')).toMatchObject({ must: ['an event id', 'the same event from the server, with the same id', 'each order_id only once'], gaps: [expect.stringContaining('Only checked')] });
    expect(req(d, 'spare')).toMatchObject({ optional: true, on: [], gaps: [] });
    expect(d.cookies).toEqual(['No tracking tool may send anything before the visitor accepts cookies, or after they refuse.', 'No visit refuses cookies, so what happens then is not checked.']);
  });

  it('counts a visit that is not run as a gap, never as checked', () => {
    const d = of(JOURNEYS.replace('    places_order: true\n', ''));
    expect(req(d, 'buy')).toMatchObject({ on: [], optional: false, gaps: ['"Order" is not run: it may place an order, and nobody has said whether it does', 'What the server sends is not checked: server events are off'] });
  });

  it('follows the address and the devices of the project, but not for an order', () => {
    const d = of(JOURNEYS, PLAN, { baseUrl: 'https://staging.shop.example', devices: ['android'] });
    expect(d).toMatchObject({ site: 'https://staging.shop.example', devices: ['Android', 'Desktop Chrome'] });
    expect(req(d, 'view')).toMatchObject({ on: ['Android'], gaps: ['Required on Desktop Chrome, but no visit there gets to it. Until one does, no scan can pass'] });
    expect(req(d, 'buy').on).toEqual(['Desktop Chrome']);
  });

  it('says so when consent is not checked', () => {
    const d = of(JOURNEYS.replace(', consent: granted', ''), PLAN.replace('consent: { required: true, allow_ga4_cookieless_pings: false }', ''));
    expect(d.cookies).toEqual(['Tracking may start at once. Consent is not checked.']);
    expect(req(d, 'view').when).toEqual([]);
  });

  it('reads as text', () => {
    expect(describeText(of())).toContain('GA4 view_item (G-ABC123)\n  checked on Desktop Chrome and iPhone, after cookies are accepted\n  - currency: USD');
    expect(describeText(of())).toContain('GA4 search\n  ! No visit expects it: when it is missing, nothing is reported');
  });
});
