import { describe, expect, it } from 'vitest';
import { decodeGcs, parseItem, parseRequest } from '../../src/parsers/index.js';
import { isTrackingUrl } from '../../src/parsers/index.js';

const GA4 = 'https://region1.google-analytics.com/g/collect?v=2&tid=G-ABC123&cid=1.2&dl=https%3A%2F%2Fshop.test%2Fp&dt=Shop&gcs=G101';

describe('GA4 parser', () => {
  it('reads a single event from the URL', () => {
    const [e] = parseRequest(`${GA4}&en=page_view`);
    expect(e).toMatchObject({ destination: 'ga4', event: 'page_view', trackingId: 'G-ABC123', pageUrl: 'https://shop.test/p' });
    expect(e.params.page_title).toBe('Shop');
  });

  it('splits a batched request into one event per body line, sharing URL params', () => {
    const body = ['en=view_item&ep.item_list=home&epn.value=24.5&cu=USD&pr1=idp1~nmMug~pr24.5~qt1', 'en=scroll&epn.percent_scrolled=90'].join('\n');
    const events = parseRequest(GA4, body);
    expect(events.map((e) => e.event)).toEqual(['view_item', 'scroll']);
    expect(events[0].params).toMatchObject({ value: 24.5, currency: 'USD', item_list: 'home' });
    expect(events[0].items).toEqual([{ item_id: 'p1', item_name: 'Mug', price: 24.5, quantity: 1 }]);
    expect(events[1].params.percent_scrolled).toBe(90);
    expect(events[1].trackingId).toBe('G-ABC123');
  });

  it('keeps text params as strings (ep.) and numbers as numbers (epn.)', () => {
    const [e] = parseRequest(GA4, 'en=purchase&ep.value=24.00&epn.tax=1.5');
    expect(e.params.value).toBe('24.00');
    expect(e.params.tax).toBe(1.5);
  });

  it('decodes items with custom parameters', () => {
    expect(parseItem('idSKU1~nmShirt~pr19.99~qt2~k0color~v0blue')).toEqual({ item_id: 'SKU1', item_name: 'Shirt', price: 19.99, quantity: 2, color: 'blue' });
  });

  it('decodes the Consent Mode signal', () => {
    expect(decodeGcs('G101')).toEqual({ raw: 'G101', adStorage: 'denied', analyticsStorage: 'granted' });
    expect(decodeGcs('G1--')).toMatchObject({ adStorage: 'unset', analyticsStorage: 'unset' });
    expect(decodeGcs('nope')).toBeUndefined();
    expect(parseRequest(`${GA4}&en=x`)[0].consentSignal?.raw).toBe('G101');
  });

  it('recognises server-side GTM on a custom domain, but not unrelated URLs', () => {
    expect(isTrackingUrl('https://metrics.shop.test/g/collect?v=2&tid=G-1&en=x')).toBe(true);
    expect(isTrackingUrl('https://www.google-analytics.com/collect?v=1&t=pageview')).toBe(false);
    expect(isTrackingUrl('https://shop.test/g/collect')).toBe(false);
    expect(isTrackingUrl('not a url')).toBe(false);
  });
});

describe('Meta Pixel parser', () => {
  it('reads custom data, event id and JSON arrays', () => {
    const url = 'https://www.facebook.com/tr/?id=999&ev=Purchase&dl=https%3A%2F%2Fshop.test&cd[value]=29&cd[currency]=USD&cd[content_ids]=%5B%22p1%22%5D&eid=purchase-1&ud[em]=abc123';
    const [e] = parseRequest(url);
    expect(e).toMatchObject({ destination: 'meta', event: 'Purchase', trackingId: '999', eventId: 'purchase-1' });
    expect(e.params).toMatchObject({ value: 29, currency: 'USD', content_ids: ['p1'] });
  });

  it('reads POST bodies', () => {
    const [e] = parseRequest('https://www.facebook.com/tr/', 'id=1&ev=Lead&cd%5Bvalue%5D=5');
    expect(e).toMatchObject({ event: 'Lead', params: { value: 5 } });
  });

  it('ignores other facebook.com paths', () => {
    expect(parseRequest('https://www.facebook.com/plugins/like.php?ev=x')).toEqual([]);
  });
});

describe('TikTok Pixel parser', () => {
  const body = (o: unknown) => JSON.stringify(o);
  const purchase = {
    event: 'CompletePayment', event_id: 'purchase-1',
    context: { pixel: { code: 'CABC123' }, page: { url: 'https://shop.test/thanks' }, user: { email: 'a'.repeat(64) } },
    properties: { value: 29, currency: 'USD', contents: [{ content_id: 'p1', content_name: 'Mug', price: 24, quantity: 1 }] },
  };

  it('reads event, pixel code, event id, properties and contents as items', () => {
    const [e] = parseRequest('https://analytics.tiktok.com/api/v2/pixel', body(purchase));
    expect(e).toMatchObject({ destination: 'tiktok', event: 'CompletePayment', trackingId: 'CABC123', eventId: 'purchase-1', pageUrl: 'https://shop.test/thanks' });
    expect(e.params).toMatchObject({ value: 29, currency: 'USD', __user_data_keys: ['email'] });
    expect(e.params.contents).toBeUndefined();
    expect(e.items).toEqual([{ item_id: 'p1', item_name: 'Mug', price: 24, quantity: 1 }]);
  });

  it('splits batched requests and treats an empty event_id as missing', () => {
    const events = parseRequest('https://analytics.tiktok.com/api/v2/pixel/batch', body({ batch: [{ event: 'Pageview', event_id: '' }, { event: 'ViewContent' }] }));
    expect(events.map((e) => e.event)).toEqual(['Pageview', 'ViewContent']);
    expect(events[0].eventId).toBeUndefined();
  });

  it('ignores bodies that are not JSON and other tiktok.com paths', () => {
    expect(parseRequest('https://analytics.tiktok.com/api/v2/pixel', 'not json')).toEqual([]);
    expect(isTrackingUrl('https://www.tiktok.com/@shop')).toBe(false);
  });
});

describe('Google Ads parser', () => {
  it('reads a conversion: label as event, value, currency, transaction id and consent', () => {
    const url = 'https://www.googleadservices.com/pagead/conversion/987654321/?label=AbC-d_1&value=29.5&currency_code=USD&oid=ORD-1&gcs=G111&url=https%3A%2F%2Fshop.test%2Fthanks';
    const [e] = parseRequest(url);
    expect(e).toMatchObject({ destination: 'gads', event: 'AbC-d_1', trackingId: 'AW-987654321', pageUrl: 'https://shop.test/thanks' });
    expect(e.params).toMatchObject({ value: 29.5, currency: 'USD', transaction_id: 'ORD-1', conversion_id: 'AW-987654321' });
    expect(e.consentSignal?.adStorage).toBe('granted');
  });

  it('names label-less pings "remarketing" and accepts the other Google hosts', () => {
    expect(parseRequest('https://googleads.g.doubleclick.net/pagead/viewthroughconversion/123/?random=1')[0].event).toBe('remarketing');
    expect(parseRequest('https://www.google.com/pagead/1p-conversion/123/?label=x')[0].event).toBe('x');
    expect(isTrackingUrl('https://www.google.com/search?q=pagead')).toBe(false);
  });
});
