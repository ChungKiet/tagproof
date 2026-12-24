import { describe, expect, it } from 'vitest';
import { bodyText, originsOf, review, toLiveHits, type LiveHit } from '../../src/extension/checks.js';

let n = 0;
const ga4 = (query: string, at = 0, load = 1, body: string | null = null): LiveHit[] =>
  toLiveHits({ requestId: String(++n), url: `https://www.google-analytics.com/g/collect?v=2&tid=G-A&dl=https%3A%2F%2Fshop.com%2Fp&${query}`, body, at, load, page: 'https://shop.com/p' });
const meta = (query: string, at = 0): LiveHit[] =>
  toLiveHits({ requestId: String(++n), url: `https://www.facebook.com/tr/?id=1&dl=https%3A%2F%2Fshop.com%2Fp&${query}`, body: null, at, load: 1, page: 'https://shop.com/p' });
const ids = (hits: LiveHit[]) => review(hits).map((f) => f.id);
const item = 'pr1=id1~nmShirt~pr20';

describe('live checks of the extension', () => {
  it('finds nothing wrong with correct events', () => {
    expect(ids([...ga4('en=page_view'), ...ga4(`en=view_item&epn.value=20&cu=EUR&${item}`, 100), ...ga4(`en=purchase&ep.transaction_id=T1&epn.value=20&cu=EUR&${item}`, 5000),
      ...meta('ev=PageView'), ...meta('ev=AddToCart&cd[value]=20&cd[currency]=EUR&cd[content_ids]=["1"]'), ...meta('ev=InitiateCheckout')])).toEqual([]);
  });
  it('reports two copies of a tag, but not a visitor who clicks again or another page', () => {
    expect(ids([...ga4('en=page_view', 0), ...ga4('en=page_view', 300)])).toEqual(['twice|ga4|page_view']);
    expect(ids([...ga4('en=page_view', 0), ...ga4('en=page_view', 5000)])).toEqual([]);
    expect(ids([...ga4('en=page_view', 0, 1), ...ga4('en=page_view', 300, 2)])).toEqual([]);
    expect(ids([...ga4('en=page_view', 0), ...ga4('en=page_view', 300).map((h) => ({ ...h, trackingId: 'G-B' }))])).toEqual([]);
  });
  it('reports a repeated order whenever it comes, once', () => {
    const buy = (at: number, load: number) => ga4(`en=purchase&ep.transaction_id=T1&epn.value=20&cu=EUR&${item}`, at, load);
    const found = review([...buy(0, 1), ...buy(200, 1), ...buy(60_000, 2)]);
    expect(found.map((f) => f.id)).toEqual(['order|ga4|T1']);
    expect(found[0].hits).toHaveLength(3);
  });
  it('reports amounts the tools cannot use', () => {
    expect(ids(ga4(`en=add_to_cart&ep.value=20&cu=EUR&${item}`))).toEqual(['number|ga4|add_to_cart']);
    expect(ids(ga4(`en=add_to_cart&epn.value=20&${item}`))).toEqual(['currency|ga4|add_to_cart']);
    expect(ids(ga4(`en=purchase&${item}`)).sort()).toEqual(['orderid', 'value|ga4']);
    expect(ids(meta('ev=ViewContent&cd[value]=20&cd[currency]=EUR'))).toEqual(['items|meta|ViewContent']);
  });
  it('reports personal data and never keeps it', () => {
    const hits = ga4('en=page_view&ep.note=jane.doe%40example.com');
    expect(ids(hits)).toEqual(['personal|ga4|ep.note']);
    const url = toLiveHits({ requestId: 'x', url: 'https://www.google-analytics.com/g/collect?v=2&tid=G-A&en=page_view&dl=https%3A%2F%2Fshop.com%2F%3Femail%3Djane.doe%2540example.com', body: null, at: 0, load: 1, page: '' });
    const tiktok = toLiveHits({ requestId: 'y', url: 'https://analytics.tiktok.com/api/v2/pixel', at: 0, load: 1, page: 'https://shop.com/',
      body: JSON.stringify({ event: 'ViewContent', properties: { contents: [{ content_name: 'for jane.doe@example.com' }], extra: { a: ['jane.doe@example.com'] } }, context: { user: { email: 'jane.doe@example.com' } } }) });
    expect(ids(url)).toHaveLength(1);
    expect(tiktok[0].personal.length).toBeGreaterThan(0);
    expect(JSON.stringify([hits, url, tiktok])).not.toContain('jane.doe');
  });
  it('asks for the site and its subdomains, not for neighbours on a shared host', () => {
    expect(originsOf('https://www.shop.com/x')).toEqual({ host: 'www.shop.com', origins: ['*://*.shop.com/*'] });
    expect(originsOf('https://shop.co.uk/')!.origins).toEqual(['*://*.shop.co.uk/*']);
    expect(originsOf('https://www.shop.com.vn/')!.origins).toEqual(['*://*.shop.com.vn/*']);
    expect(originsOf('https://mine.myshopify.com/')!.origins).toEqual(['*://*.mine.myshopify.com/*']);
    expect(originsOf('http://localhost:3000/')!.origins).toEqual(['*://localhost/*']);
    expect(originsOf('http://127.0.0.1:3000/')!.origins).toEqual(['*://127.0.0.1/*']);
    expect(originsOf('chrome://extensions')).toBeNull();
    expect(originsOf('')).toBeNull();
  });
  it('rebuilds request bodies', () => {
    const bytes = (s: string) => ({ bytes: new TextEncoder().encode(s).buffer as ArrayBuffer });
    expect(bodyText({ raw: [bytes('en=a\r\n'), bytes('en=b')] })).toBe('en=a\r\nen=b');
    expect(bodyText({ formData: { ev: ['Purchase'], 'cd[value]': ['5'] } })).toBe('ev=Purchase&cd%5Bvalue%5D=5');
    expect(bodyText(undefined)).toBeNull();
    expect(bodyText({ raw: [{}] })).toBeNull();
  });
});
