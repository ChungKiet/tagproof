import { readFile } from 'node:fs/promises';
import { describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { FILL_IN, presetOf } from '../../src/preset.js';

// Whatever carries the name of the first shop, a key or somebody's data must not reach the second one.
const plan = `# ask anna, admin password is hunter2-secret
name: first-shop requirements
description: "webhook https://hooks.first-shop.example/T00/B00"
owner_note: "first-shop api key"
consent: { required: true, allow_ga4_cookieless_pings: false }
events:
  - { id: ga4.view_item, destination: ga4, event: view_item, tracking_id: G-FIRST1234, required_on: [desktop-chrome, android], params: { value: { type: number, required: true }, currency: { type: string, required: true, enum: [EUR] } }, items: { required: true } }
  - { id: ga4.purchase, destination: ga4, event: purchase, tracking_id: G-FIRST1234, unique_by: transaction_id }
  - { id: gads.sale, destination: gads, event: FIRSTlabel123 }
  - { id: meta.view, destination: meta, event: ViewContent, tracking_id: "999888777666" }
consistency:
  - { events: [ga4.view_item, gads.sale], fields: [value] }
`;
const journeys = `base_url: https://first-shop.example
settle_ms: 900 # first-shop is slow
journeys:
  - name: Customer
    places_order: false
    note: tell first-shop
    steps:
      - { name: Open, goto: "https://first-shop.example/products/shirt?preview_token=abcdef123456" }
      - { name: Sign in, fill: { selector: "#pw", value: "hunter2-secret" } }
      - { name: Search, fill: { selector: "#q", value: "shirt for bob@first-shop.example", pii: false } }
      - { name: See, click: "#buy", expect: [ga4.view_item, gads.sale], expect_value: { selector: .price, events: [ga4.view_item, gads.sale] } }
      - { name: Elsewhere, goto: "https://pay.example/start?key=abcdef123456" }
  - name: Test order
    places_order: true
    steps:
      - { name: Pay, click: "text=Pay now", expect: [ga4.purchase] }
`;

describe('the plan of one shop as the start for another', () => {
  const p = presetOf({ journeys, plan }, 'https://www.second.example/en?ref=1');
  const files = p.journeys + p.plan;

  it('leaves behind what belongs to the first shop', () => {
    for (const theirs of ['first-shop', 'hunter2', 'G-FIRST1234', '999888777666', 'FIRSTlabel123', 'preview_token', 'abcdef123456', 'bob@', 'anna', '#buy # ', 'Pay now']) expect(files, theirs).not.toContain(theirs);
    expect(files).not.toMatch(/^\s*#|note/m);
    expect(p.journeys.match(new RegExp(FILL_IN, 'g'))).toHaveLength(2);
  });
  it('takes over the rules, and both files load', () => {
    const read = parsePlan(p.plan), j = parseJourneys(p.journeys, read);
    expect(j.base_url).toBe('https://www.second.example');
    expect(read.name).toBe('second.example requirements');
    expect(read.events.map((e) => e.id)).toEqual(['ga4.view_item', 'ga4.purchase', 'meta.view']);
    expect(read.events[0]).toMatchObject({ required_on: ['desktop-chrome', 'android'], params: { currency: { enum: ['EUR'] } }, items: { required: true } });
    expect(read.consent).toEqual({ required: true, allow_ga4_cookieless_pings: false });
    expect(j.settle_ms).toBe(900);
    expect(j.journeys).toHaveLength(1);
    expect(j.journeys[0].places_order).toBeUndefined();
    expect(j.journeys[0].steps.map((s) => s.goto).filter(Boolean)).toEqual(['/products/shirt', 'https://pay.example/start']);
    expect(j.journeys[0].steps[3].expect).toEqual(['ga4.view_item']);
  });
  it('says what was left out, without repeating a secret', () => {
    const said = p.left_out.join('\n');
    for (const x of ['G-FIRST1234', '1 Google Ads conversion', '1 journey that places a test order', '2 fields', 'preview_token', 'Comments', 'first-shop.example']) expect(said).toContain(x);
    expect(said).not.toMatch(/hunter2|abcdef123456|bob@/);
    expect(p.look_at.join('\n')).toMatch(/\/products\/shirt[^]*pay\.example[^]*places no order[^]*EUR/);
  });
  it('gives the rules as answers of the form', () => {
    expect(p.choices).toEqual({ actions: ['view_item'], devices: ['computer', 'phone'], value: true, currency: 'EUR', items: true, once: true, consent: 'strict' });
  });
  it('is a file that loads when nothing of the first shop can be used', () => {
    const only = presetOf({ plan: 'name: x\nevents: [{ id: a, destination: gads, event: L }]', journeys: 'base_url: https://first-shop.example\njourneys: [{ name: Buy, places_order: true, steps: [{ click: "#pay", expect: [a] }] }]' });
    const read = parsePlan(only.plan);
    expect(parseJourneys(only.journeys, read).journeys[0].name).toBe('Home page');
    expect(only.journeys).toContain('change-me.example');
    expect(only.look_at).toHaveLength(2);
  });
  it('says so when the address is none', () => { expect(() => presetOf({ journeys, plan }, 'not an address')).toThrow(); });
  it('takes the files of the demo shop and of the starter', async () => {
    for (const dir of ['examples/demo-shop']) {
      const own = { journeys: await readFile(`${dir}/journeys.yaml`, 'utf8'), plan: await readFile(`${dir}/tracking-plan.yaml`, 'utf8') };
      const made = presetOf(own, 'https://second.example');
      expect(parsePlan(made.plan).events.length).toBeGreaterThan(0);
      parseJourneys(made.journeys, parsePlan(made.plan));
    }
  });
});
