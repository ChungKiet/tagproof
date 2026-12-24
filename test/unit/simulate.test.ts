import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { parseContainer, type RawTag, type RawTrigger, type RawVariable } from '../../src/gtm/container.js';
import { DataModel, expandDots, merge } from '../../src/gtm/datamodel.js';
import { Simulator, UNKNOWN, Resolver, type EventContext, type VisitEntry } from '../../src/gtm/simulate.js';

const T = (key: string, value: string) => ({ type: 'TEMPLATE', key, value });
const cond = (type: string, a0: string, a1: string, extra: { type: string; key: string; value: string }[] = []) => ({ type, parameter: [T('arg0', a0), T('arg1', a1), ...extra] });

function container(tag: RawTag[], trigger: RawTrigger[] = [], variable: RawVariable[] = []) {
  return parseContainer(JSON.stringify({
    containerVersion: {
      container: { publicId: 'GTM-TEST', usageContext: ['WEB'] }, tag, trigger, variable,
      builtInVariable: [{ type: 'PAGE_PATH', name: 'Page Path' }, { type: 'EVENT', name: 'Event' }],
    },
  }));
}

const page = (url: string, stepIndex = 0): VisitEntry => ({ kind: 'page', url, stepIndex });
const push = (entry: unknown, url: string, stepIndex = 0): VisitEntry => ({ kind: 'push', entry, url, stepIndex });
const pageLoad = (url: string, stepIndex = 0): VisitEntry[] => [
  page(url, stepIndex), ...['gtm.init_consent', 'gtm.init', 'gtm.js', 'gtm.dom', 'gtm.load'].map((event) => push({ event }, url, stepIndex)),
];
const firedOn = (sim: Simulator, visit: VisitEntry[]) =>
  sim.run(visit).map((e) => [e.event, e.decisions.filter((d) => d.fires === true).map((d) => d.tag.tag.name)] as const).filter(([, t]) => t.length);

describe('GTM data model', () => {
  it('merges objects recursively, arrays by index, and expands dotted keys', () => {
    expect(merge({ a: { b: 1, c: 2 } }, { a: { b: 3 } })).toEqual({ a: { b: 3, c: 2 } });
    expect(merge([{ id: 1, n: 'x' }, { id: 2 }], [{ id: 9 }])).toEqual([{ id: 9, n: 'x' }, { id: 2 }]);
    expect(expandDots({ 'a.b': 1, c: { 'd.e': 2 } })).toEqual({ a: { b: 1 }, c: { d: { e: 2 } } });
    expect(merge({ a: [1, 2] }, { a: 'x' })).toEqual({ a: 'x' });
  });

  it('keeps stale ecommerce items unless ecommerce is cleared first (why GTM recommends ecommerce: null)', () => {
    const m = new DataModel();
    m.push({ event: 'view_item_list', ecommerce: { items: [{ item_id: 'a' }, { item_id: 'b' }] } });
    m.push({ event: 'view_item', ecommerce: { items: [{ item_id: 'c' }] } });
    expect(m.get('ecommerce.items')).toEqual([{ item_id: 'c' }, { item_id: 'b' }]);
    m.push({ ecommerce: null });
    m.push({ event: 'view_item', ecommerce: { items: [{ item_id: 'c' }] } });
    expect(m.get('ecommerce.items')).toEqual([{ item_id: 'c' }]);
    expect(m.get('ecommerce.items.0.item_id')).toBe('c');
  });
});

describe('variable resolution', () => {
  const vars: RawVariable[] = [
    { variableId: '1', name: 'DLV - value', type: 'v', parameter: [T('name', 'ecommerce.value')] },
    { variableId: '2', name: 'DLV - coupon', type: 'v', parameter: [T('name', 'coupon'), { type: 'BOOLEAN', key: 'setDefaultValue', value: 'true' }, T('defaultValue', 'none')] },
    { variableId: '3', name: 'Lookup - env', type: 'smm', parameter: [T('input', '{{Page Hostname}}'), { type: 'LIST', key: 'map', list: [{ type: 'MAP', map: [T('key', 'shop.test'), T('value', 'prod')] }] }, { type: 'BOOLEAN', key: 'setDefaultValue', value: 'true' }, T('defaultValue', 'dev')] },
    { variableId: '4', name: 'URL - utm', type: 'u', parameter: [T('component', 'QUERY'), T('queryKey', 'utm_source')] },
    { variableId: '5', name: 'JS - cart', type: 'jsm', parameter: [T('javascript', 'function(){return 1}')] },
  ];
  const r = new Resolver(container([], [], vars));
  const model = new DataModel();
  model.push({ ecommerce: { value: 29 } });
  const ctx: EventContext = { event: 'purchase', model, url: 'https://shop.test/thanks?utm_source=mail', consent: new Map() };

  it('reads dataLayer, defaults, lookup tables, URL parts and built-ins', () => {
    expect(r.variable('DLV - value', ctx)).toBe(29);
    expect(r.variable('DLV - coupon', ctx)).toBe('none');
    expect(r.variable('Lookup - env', ctx)).toBe('prod');
    expect(r.variable('Lookup - env', { ...ctx, url: 'https://staging.test/' })).toBe('dev');
    expect(r.variable('URL - utm', ctx)).toBe('mail');
    expect(r.variable('Page Path', ctx)).toBe('/thanks');
    expect(r.text('order-{{DLV - value}}', ctx)).toBe('order-29');
  });

  it('returns unknown for values a recording cannot know, and propagates it', () => {
    expect(r.variable('JS - cart', ctx)).toBe(UNKNOWN);
    expect(r.variable('Click Text', ctx)).toBe(UNKNOWN);
    expect(r.text('x {{JS - cart}}', ctx)).toBe(UNKNOWN);
  });
});

describe('tag firing', () => {
  const ce = (id: string, name: string, event: string, filter: RawTrigger['filter'] = []): RawTrigger => ({
    triggerId: id, name, type: 'CUSTOM_EVENT', customEventFilter: [cond('EQUALS', '{{_event}}', event)], filter,
  });
  const tag = (name: string, firing: string[], extra: Partial<RawTag> = {}): RawTag => ({
    tagId: name, name, type: 'html', parameter: [T('html', '<script></script>')], firingTriggerId: firing, ...extra,
  });

  it('explains why a Custom Event trigger did not match', () => {
    const sim = new Simulator(container([tag('Meta - Purchase', ['10'])], [ce('10', 'CE - Purchase', 'Purchase')]));
    const [e] = sim.run([page('https://s.test/thanks'), push({ event: 'purchase' }, 'https://s.test/thanks')]);
    expect(e.decisions[0]).toMatchObject({ fires: false });
    expect(e.decisions[0].reason).toBe('"CE - Purchase" waits for event "Purchase", this was "purchase".');
  });

  it('evaluates filters, exceptions and three-valued conditions', () => {
    const onProduct = ce('10', 'CE - view', 'view_item', [cond('CONTAINS', '{{Page Path}}', '/product')]);
    const internal: RawTrigger = ce('11', 'CE - internal', 'view_item', [cond('EQUALS', '{{JS - is internal}}', 'true')]);
    const sim = new Simulator(container(
      [tag('A', ['10']), tag('B', ['10'], { blockingTriggerId: ['11'] })],
      [onProduct, internal],
      [{ variableId: '1', name: 'JS - is internal', type: 'jsm', parameter: [T('javascript', 'function(){}')] }],
    ));
    const [onCart] = sim.run([page('https://s.test/cart'), push({ event: 'view_item' }, 'https://s.test/cart')]);
    expect(onCart.decisions[0].fires).toBe(false);
    expect(onCart.decisions[0].reason).toContain('{{Page Path}} contains "/product" was false (value: "/cart")');
    const [onProductPage] = sim.run([page('https://s.test/product/1'), push({ event: 'view_item' }, 'https://s.test/product/1')]);
    expect(onProductPage.decisions.map((d) => d.fires)).toEqual([true, 'unknown']); // B may be blocked: JS variable
  });

  it('maps page-level triggers to gtm.* events and respects once-per-page', () => {
    const sim = new Simulator(container([
      tag('On every page', ['2147479553']),
      tag('Once', ['10'], { tagFiringOption: 'ONCE_PER_LOAD' }),
    ], [ce('10', 'CE - scroll', 'scroll')]));
    const visit = [...pageLoad('https://s.test/'), push({ event: 'scroll' }, 'https://s.test/'), push({ event: 'scroll' }, 'https://s.test/'),
      ...pageLoad('https://s.test/2'), push({ event: 'scroll' }, 'https://s.test/2')];
    expect(firedOn(sim, visit)).toEqual([
      ['gtm.js', ['On every page']], ['scroll', ['Once']], ['gtm.js', ['On every page']], ['scroll', ['Once']],
    ]);
  });

  it('applies additional consent checks from gtag consent commands', () => {
    const needed = { consentStatus: 'NEEDED', consentType: { type: 'LIST', list: [{ type: 'TEMPLATE', value: 'ad_storage' }] } };
    const sim = new Simulator(container([tag('Pixel', ['2147479553'], { consentSettings: needed }), tag('Pixel CE', ['10'], { consentSettings: needed })], [ce('10', 'CE - x', 'x')]));
    const u = 'https://s.test/';
    const events = sim.run([
      page(u), push({ __gtag: ['consent', 'default', { ad_storage: 'denied' }] }, u), push({ event: 'gtm.js' }, u),
      push({ __gtag: ['consent', 'update', { ad_storage: 'granted' }] }, u), push({ event: 'x' }, u),
    ]);
    expect(events[0].decisions[0]).toMatchObject({ fires: false, consentMissing: ['ad_storage'] });
    expect(events[0].decisions[0].reason).toBe('the tag requires ad_storage, which was denied at this point');
    expect(events[1].decisions[1].fires).toBe(true);
  });

  it('lets a consent update win over a default that arrives later (a CMP restoring the choice)', () => {
    const needed = { consentStatus: 'NEEDED', consentType: { type: 'LIST', list: [{ type: 'TEMPLATE', value: 'ad_storage' }] } };
    const sim = new Simulator(container([tag('Pixel', ['2147479553'], { consentSettings: needed })], []));
    const u = 'https://s.test/';
    const [e] = sim.run([
      page(u), push({ __gtag: ['consent', 'update', { ad_storage: 'granted' }] }, u),
      push({ __gtag: ['consent', 'default', { ad_storage: 'denied' }] }, u), push({ event: 'gtm.js' }, u),
    ]);
    expect(e.decisions[0].fires).toBe(true);
    expect(e.consent).toEqual({ ad_storage: 'granted' });
  });

  it('runs setup tags with the tag that uses them', () => {
    const sim = new Simulator(container([tag('Helper', []), tag('Main', ['10'], { setupTag: [{ tagName: 'Helper' }] })], [ce('10', 'CE - x', 'x')]));
    const [e] = sim.run([page('https://s.test/'), push({ event: 'x' }, 'https://s.test/')]);
    expect(e.decisions.map((d) => [d.tag.tag.name, d.fires])).toEqual([['Helper', true], ['Main', true]]);
    expect(e.decisions[0].reason).toBe('runs in the tag sequence of "Main"');
  });
});

describe('demo containers on a recorded purchase', () => {
  const load = (f: string) => new Simulator(parseContainer(readFileSync(`examples/demo-shop/${f}`, 'utf8')));
  const thanks = 'http://shop.test/thank-you.html';
  const visit: VisitEntry[] = [
    page(thanks),
    push({ __gtag: ['consent', 'default', { ad_storage: 'denied', analytics_storage: 'denied', ad_user_data: 'denied' }] }, thanks),
    push({ __gtag: ['consent', 'update', { ad_storage: 'granted', analytics_storage: 'granted', ad_user_data: 'granted' }] }, thanks),
    ...['gtm.init_consent', 'gtm.init', 'gtm.js', 'gtm.dom', 'gtm.load'].map((event) => push({ event }, thanks)),
    push({ ecommerce: null }, thanks),
    push({ event: 'purchase', ecommerce: { transaction_id: 'ORD-1', value: 29, currency: 'USD', items: [{ item_id: 'p1', price: 24, quantity: 1 }] } }, thanks),
  ];
  const at = (sim: Simulator, event: string) => sim.run(visit).filter((e) => e.event === event).flatMap((e) => e.decisions.filter((d) => d.fires === true).map((d) => d.tag.tag.name)).sort();

  it('fixed container: every purchase tag fires on the purchase event', () => {
    expect(at(load('gtm-container.fixed.json'), 'purchase')).toEqual(['GA4 - purchase', 'Google Ads - purchase', 'Meta - Purchase', 'TikTok - CompletePayment']);
  });

  it('broken container: Meta purchase waits for "Purchase", TikTok never matches, Ads fires on page view', () => {
    const sim = load('gtm-container.json');
    expect(at(sim, 'purchase')).toEqual(['GA4 - purchase', 'GA4 - purchase (old gtag)']);
    expect(at(sim, 'gtm.js')).toContain('Google Ads - purchase');
    const meta = sim.run(visit).find((e) => e.event === 'purchase')!.decisions.find((d) => d.tag.tag.name === 'Meta - Purchase')!;
    expect(meta.reason).toBe('"CE - Purchase (Meta)" waits for event "Purchase", this was "purchase".');
    const tiktok = sim.run(visit).find((e) => e.event === 'gtm.js')!.decisions.find((d) => d.tag.tag.name === 'TikTok - CompletePayment')!;
    expect(tiktok.reason).toContain('{{Page Path}} equals "https://shop.example/thank-you.html" was false (value: "/thank-you.html")');
  });
});
