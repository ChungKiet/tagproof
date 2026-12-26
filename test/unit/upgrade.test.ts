/** Bringing the checks of a newer audit into files that are in use and were edited by hand. */
import { describe, expect, it } from 'vitest';
import { parse } from 'yaml';
import { upgradePlan, type PlanFiles } from '../../src/upgrade.js';

// What an audit wrote before it expected page views, and what it writes now.
const plan = (events: string[]) => `name: shop.example tracking
description: Written by a TagProof audit from the events the site sends.
consent:
  required: true
  allow_ga4_cookieless_pings: true
report_unplanned: false
events:
${events.map((e) => `  - id: ga4.${e}\n    destination: ga4\n    event: ${e}`).join('\n')}
`;
const journeys = (expects: string[][], top = '') => `base_url: https://shop.example
settle_ms: 5500
${top}journeys:
  - name: Visit on a computer
    devices:
      - desktop-chrome
    steps:
${[['Open the start page', 'goto: /'], ['Open a product', 'goto: /products/a'], ['Add to cart', 'click: "#add"'], ['Open the cart', 'goto: /cart']]
    .map(([name, act], i) => `      - name: ${name}\n        ${act}${expects[i]?.length ? `\n        expect:\n${expects[i].map((e) => `          - event: ga4.${e}\n            min: 1`).join('\n')}` : ''}`).join('\n')}
`;
const old: PlanFiles = { plan: plan(['page_view', 'view_item', 'add_to_cart']), journeys: journeys([[], ['view_item'], ['add_to_cart'], []]) };
const now: PlanFiles = { plan: plan(['page_view', 'view_item', 'add_to_cart', 'begin_checkout']), journeys: journeys([['page_view'], ['page_view', 'view_item'], ['add_to_cart'], ['page_view', 'begin_checkout']], 'other_tools: true\n') };
const expects = (f: PlanFiles, j = 0) => parse(f.journeys).journeys[j].steps.map((s: { expect?: (string | { event: string })[] }) => (s.expect ?? []).map((e) => (typeof e === 'string' ? e : e.event)).join('+'));

describe('upgrading a plan in use', () => {
  it('adds the page views an older version did not expect, and only adds lines', () => {
    const up = upgradePlan(old, now, old);
    expect(expects(up)).toEqual(['ga4.page_view', 'ga4.view_item+ga4.page_view', 'ga4.add_to_cart', 'ga4.page_view+ga4.begin_checkout']);
    expect(up.added).toEqual(['Setting other_tools: true', 'GA4 begin_checkout: new in the plan', 'GA4 page_view: checked at 3 more steps']);
    expect(up.notes).toEqual([]);
    expect([...up.changes.journeys, ...up.changes.plan].filter((l) => l.startsWith('- '))).toEqual([]);
  });

  it('has nothing to add the second time, and hands the files back byte for byte', () => {
    const up = upgradePlan(old, now, old);
    const again = upgradePlan(up, now, now);
    expect(again).toMatchObject({ added: [], plan: up.plan, journeys: up.journeys, changes: { journeys: [], plan: [] } });
  });

  it('keeps what was edited by hand: comments, stricter rules, own steps, another product, renamed ids', () => {
    const mine: PlanFiles = {
      plan: `# reviewed with the client\r\n${old.plan.replace('id: ga4.page_view', 'id: pv').replace('    event: add_to_cart', "    event: add_to_cart  # agreed\n    params:\n      value: { type: 'number', required: true, max: 500 }").replace(/\n/g, '\r\n')}`,
      journeys: old.journeys.replace('goto: /products/a', "goto: '/products/best-seller'  # the one we always have").replace('    steps:\n', '    steps:\n      - { name: Newsletter popup, click: .close }\n'),
    };
    const up = upgradePlan(mine, now, old);
    expect(expects(up)).toEqual(['', 'pv', 'ga4.view_item+pv', 'ga4.add_to_cart', 'pv+ga4.begin_checkout']);
    expect(up.plan).toMatch(/^# reviewed with the client\r\n/);
    expect(up.plan.replace(/\r\n/g, '')).not.toContain('\n');
    expect(up.plan).toContain("value: { type: 'number', required: true, max: 500 }");
    expect(up.plan).toContain('# agreed');
    expect(up.journeys).toContain("goto: '/products/best-seller'  # the one we always have".replace('  #', ' #'));
    expect(up.journeys).toContain('{ name: Newsletter popup, click: .close }');
    expect(up.journeys).not.toContain('/products/a');
  });

  it('never drops a check of something the new audit did not see: it may be what broke', () => {
    const broken: PlanFiles = { plan: plan(['page_view']), journeys: journeys([['page_view'], ['page_view'], [], ['page_view']]) };
    const up = upgradePlan(old, broken, old);
    expect(expects(up)[2]).toBe('ga4.add_to_cart');
    expect(parse(up.plan).events).toHaveLength(3);
    expect(up.notes.join(' ')).toMatch(/GA4 add_to_cart: in the plan, but this audit did not see it/);
  });

  it('leaves out what somebody took out: an event, an expectation, a journey', () => {
    const second = (f: PlanFiles) => ({ ...f, journeys: `${f.journeys}  - name: Visitor refuses cookies\n    devices: [desktop-chrome]\n    steps:\n      - goto: /\n` });
    const less: PlanFiles = { plan: plan(['page_view', 'view_item']), journeys: journeys([[], [], [], []]) };
    const up = upgradePlan(less, second(now), second(old));
    expect(parse(up.plan).events.map((e: { event: string }) => e.event)).toEqual(['page_view', 'view_item', 'begin_checkout']);
    expect(expects(up)).toEqual(['ga4.page_view', 'ga4.page_view', '', 'ga4.page_view+ga4.begin_checkout']);
    expect(parse(up.journeys).journeys).toHaveLength(1);
    expect(up.notes).toHaveLength(3);
    // Without the first files it cannot be known, so all of it is offered.
    expect(parse(upgradePlan(less, second(now)).journeys).journeys).toHaveLength(2);
  });

  it('does not ask twice for an event that is sent once', () => {
    const late = { ...now, journeys: journeys([['page_view'], ['page_view', 'view_item'], [], ['page_view', 'add_to_cart']]) };
    expect(expects(upgradePlan(old, late, old))).toEqual(['ga4.page_view', 'ga4.view_item+ga4.page_view', 'ga4.add_to_cart', 'ga4.page_view']);
  });

  it('respects expect_none, and says which steps it could not place', () => {
    const mine = { ...old, journeys: old.journeys.replace('goto: /\n', 'goto: /\n        expect_none: [ga4.page_view]\n').replace(/ {6}- name: Open the cart\n {8}goto: \/cart\n/, '') };
    const up = upgradePlan(mine, now, old);
    expect(expects(up)).toEqual(['', 'ga4.view_item+ga4.page_view', 'ga4.add_to_cart']);
    expect(up.notes.join(' ')).toMatch(/must not be sent/);
    expect(up.notes.join(' ')).toMatch(/GA4 page_view at "Open the cart", GA4 begin_checkout at "Open the cart"/);
  });

  it('does not touch a step that is shared through a YAML anchor', () => {
    const mine = { ...old, journeys: old.journeys.replace('- name: Open the start page', '- &home\n        name: Open the start page') + '  - name: Mine\n    steps:\n      - *home\n' };
    const up = upgradePlan(mine, now, old);
    expect(expects(up)[0]).toBe('');
    expect(expects(up, 1)).toEqual(['']);
    expect(up.notes.join(' ')).toMatch(/shared with others/);
  });

  it('knows a renamed journey by its steps instead of adding it a second time', () => {
    const up = upgradePlan({ ...old, journeys: old.journeys.replace('Visit on a computer', 'Desktop shopper') }, now);
    expect(parse(up.journeys).journeys).toHaveLength(1);
    expect(expects(up)[0]).toBe('ga4.page_view');
  });

  it('reads expectations written as plain names, in an existing step and in a new journey', () => {
    const short = (f: PlanFiles) => ({ ...f, journeys: f.journeys.replace(/- event: (\S+)\n\s+min: 1/g, '- $1') });
    const more = short({ ...now, journeys: `${now.journeys}  - name: Phone\n    steps:\n      - goto: /\n        expect: [ga4.page_view]\n` });
    const renamed = { plan: old.plan.replace('id: ga4.page_view', 'id: pv'), journeys: old.journeys };
    const up = upgradePlan(renamed, more, old);
    expect(expects(up)).toEqual(['pv', 'ga4.view_item+pv', 'ga4.add_to_cart', 'pv+ga4.begin_checkout']);
    expect(parse(up.journeys).journeys[1].steps[0].expect).toEqual(['pv']);
    expect(up.journeys).not.toMatch(/^\s*"?0"?:/m);
  });

  it('refuses files that are not valid', () => {
    expect(() => upgradePlan({ ...old, plan: 'name: x\nevents: []\n' }, now)).toThrow(/Invalid/);
  });
});
