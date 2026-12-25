import { describe, expect, it } from 'vitest';
import { auditCrawl } from '../../src/crawl/audit.js';
import type { CrawlResult, PageVisit } from '../../src/crawl/crawler.js';
import { createFrontier, normalizeUrl, readSitemaps, templateOf } from '../../src/crawl/discover.js';
import { loaderOf } from '../../src/crawl/loaders.js';
import type { Hit } from '../../src/types.js';

const O = 'https://shop.test';

describe('URL discovery', () => {
  it('normalizes: same origin only, no hash, no campaign params, sorted query, no files', () => {
    expect(normalizeUrl('/p?b=2&utm_source=x&a=1#top', O)).toBe('https://shop.test/p?a=1&b=2');
    expect(normalizeUrl('https://other.test/p', O)).toBeNull();
    expect(normalizeUrl('/brochure.pdf', O)).toBeNull();
    expect(normalizeUrl('mailto:a@b.c', O)).toBeNull();
    expect(normalizeUrl('/x?gclid=abc', O)).toBe('https://shop.test/x');
  });

  it('groups URLs into page templates', () => {
    expect(templateOf('https://shop.test/product/123')).toBe('/product/:id');
    expect(templateOf('https://shop.test/blog/how-we-glaze-our-mugs')).toBe('/blog/:slug');
    expect(templateOf('https://shop.test/category/shoes')).toBe('/category/shoes');
    expect(templateOf('https://shop.test/product.html?id=p1')).toBe('/product.html?id=*');
    expect(templateOf('https://shop.test/order/3f2a9c1be4d7')).toBe('/order/:id');
  });

  it('samples a few pages per template and respects the page budget', () => {
    const f = createFrontier({ origin: O, maxPages: 5, perTemplate: 2, maxDepth: 3 });
    f.offer(['/p/1', '/p/2', '/p/3', '/p/4', '/about', '/help', '/faq'], 1, 'start');
    const got: string[] = [];
    for (let u = f.next(); u; u = f.next()) got.push(new URL(u).pathname);
    expect(got).toEqual(['/p/1', '/p/2', '/about', '/help', '/faq']);
    expect(f.skipped.get('/p/:id')).toBe(2);
  });

  it('ignores links beyond the depth limit and excluded paths', () => {
    const f = createFrontier({ origin: O, maxPages: 10, perTemplate: 5, maxDepth: 1, exclude: /^\/account/ });
    f.offer(['/a'], 2, 'x');
    f.offer(['/account/orders', '/b'], 1, 'x');
    expect(f.next()).toBe('https://shop.test/b');
    expect(f.next()).toBeUndefined();
  });

  it('reads robots.txt sitemaps, follows sitemap indexes', async () => {
    const files: Record<string, string> = {
      'https://shop.test/robots.txt': 'User-agent: *\nSitemap: https://shop.test/index.xml',
      'https://shop.test/index.xml': '<sitemapindex><sitemap><loc>https://shop.test/a.xml</loc></sitemap></sitemapindex>',
      'https://shop.test/a.xml': '<urlset><url><loc>https://shop.test/x?a=1&amp;b=2</loc></url><url><loc> https://shop.test/y </loc></url></urlset>',
    };
    expect(await readSitemaps(O, async (u) => files[u] ?? null)).toEqual(['https://shop.test/x?a=1&b=2', 'https://shop.test/y']);
  });
});

describe('tag library detection', () => {
  it('recognises containers, gtag, pixels, including server-side GTM on a first-party domain', () => {
    expect(loaderOf('https://www.googletagmanager.com/gtm.js?id=GTM-ABC123')).toMatchObject({ kind: 'gtm', id: 'GTM-ABC123', firstParty: false });
    expect(loaderOf('https://metrics.shop.test/gtm.js?id=GTM-ABC123&l=dataLayer')).toMatchObject({ kind: 'gtm', firstParty: true });
    expect(loaderOf('https://www.googletagmanager.com/gtag/js?id=G-XYZ')).toMatchObject({ kind: 'gtag', id: 'G-XYZ' });
    expect(loaderOf('https://connect.facebook.net/signals/config/123456?v=2.9')).toMatchObject({ kind: 'meta', id: '123456' });
    expect(loaderOf('https://analytics.tiktok.com/i18n/pixel/events.js?sdkid=CABC')).toMatchObject({ kind: 'tiktok', id: 'CABC' });
    expect(loaderOf('https://shop.test/app.js')).toBeNull();
  });
});

describe('site audit', () => {
  let n = 0;
  const hit = (destination: Hit['destination'], event: string, trackingId: string, extra: Partial<Hit> = {}): Hit => ({
    id: `h${++n}`, destination, event, trackingId, params: {}, request: { url: 'https://v.test/', method: 'GET' }, pageUrl: '', timestamp: 0, stepIndex: 0, userConsent: 'unknown',
    consentSignal: { raw: 'G100', adStorage: 'denied', analyticsStorage: 'denied' }, ...extra,
  });
  const page = (path: string, hits: Hit[], extra: Partial<PageVisit> = {}): PageVisit => ({
    url: O + path, finalUrl: O + path, template: templateOf(O + path), depth: 1, source: O + '/', status: 200, title: '', hits,
    loaders: hits.length ? [{ kind: 'gtm', id: 'GTM-MAIN', url: '', firstParty: false }] : [], pageErrors: [], consentClicked: true, links: 3, durationMs: 1, ...extra,
  });
  const result = (pages: PageVisit[]): CrawlResult => ({
    origin: O, startUrl: O + '/', pages, skipped: {}, sitemapUrls: 0, startedAt: '', durationMs: 0,
    options: { url: O, maxPages: 10, perTemplate: 3, maxDepth: 3, concurrency: 1, settleMs: 0, device: 'desktop-chrome', sitemap: true, consentClick: '#ok' },
  });
  const pv = () => hit('ga4', 'page_view', 'G-MAIN');

  it('uses the site majority as baseline and flags the odd pages', () => {
    const a = auditCrawl(result([
      page('/', [pv()]), page('/a', [pv()]), page('/b', [pv()]),
      page('/old', [hit('ga4', 'page_view', 'G-TEST')], { loaders: [{ kind: 'gtm', id: 'GTM-OLD', url: '', firstParty: false }] }),
      page('/bare', []),
    ]), { consentRequired: true });
    expect(a.baseline).toMatchObject({ containers: ['GTM-MAIN'], ga4Ids: ['G-MAIN'] });
    const rules = a.findings.map((f) => `${f.rule}:${f.pages.map((u) => new URL(u).pathname).join(',')}`).sort();
    expect(rules).toEqual(['container_missing:/old', 'ga4_id_drift:/old', 'no_tracking:/bare', 'unexpected_container:/old']);
  });

  it('calls missing tags proven only after a second look, on a site that writes them into its pages', () => {
    const src = { inSource: ['GTM-MAIN'] };
    const sure = (bare: Partial<PageVisit>, others: Partial<PageVisit> = src) => auditCrawl(result([
      ...['/', '/a', '/b'].map((p) => page(p, [pv()], others)), page('/bare', [], { rechecked: true, inSource: [], ...bare }),
    ]), { consentRequired: false }).findings.find((f) => f.rule === 'no_tracking')!.sure;
    expect(sure({})).toBe(true);
    expect(sure({ rechecked: false })).toBe(false);
    expect(sure({ inSource: ['GTM-MAIN'] })).toBe(false); // it is there, only late or held back
    expect(sure({ refusedScripts: 2 })).toBe(false);
    expect(sure({}, { inSource: [] })).toBe(false); // the tags come with a script: the source says nothing
  });

  it('merges a problem shared by every template into one site-wide finding', () => {
    const meta = () => hit('meta', 'PageView', '1', { consentSignal: undefined });
    const a = auditCrawl(result(['/', '/a', '/b', '/c/1'].map((p) => page(p, [pv(), meta()]))), { consentRequired: true });
    const f = a.findings.filter((x) => x.rule === 'tag_before_consent');
    expect(f).toHaveLength(1);
    expect(f[0].message).toContain('on every page template (4 of 4 templates, 4 pages visited)');
    expect(auditCrawl(result(['/', '/a', '/b'].map((p) => page(p, [pv(), meta()]))), { consentRequired: false }).findings).toEqual([]);
  });

  it('flags double page_view per load, but not one before and one after consent', () => {
    const a = auditCrawl(result([page('/', [pv(), pv()]), page('/a', [pv(), { ...pv(), stepIndex: 1 }])]), { consentRequired: true });
    expect(a.findings.map((f) => `${f.rule}:${new URL(f.pages[0]).pathname}`)).toEqual(['duplicate_page_view:/']);
  });

  it('says when the second page view comes from a Shopify custom pixel, and guesses nothing without that proof', () => {
    const dl = (u: string) => ({ params: { page_location: u } });
    const message = (u: string) => auditCrawl(result([page('/', [{ ...pv(), ...dl(u), explicit: false }, { ...pv(), explicit: true }])]), { consentRequired: false }).findings[0].message;
    expect(message('https://shop.test/web-pixels@abc/custom/web-pixel-1@2/sandbox/modern/')).toContain('Shopify custom pixel');
    expect(message('https://shop.test/')).not.toContain('by itself');
  });

  it('counts per account, per document and outside iframes', () => {
    const meta = (id: string, extra: Partial<Hit> = {}) => hit('meta', 'PageView', id, { consentSignal: undefined, ...extra });
    const gtm = { kind: 'gtm' as const, id: 'GTM-MAIN', url: '', firstParty: false };
    const rules = (p: PageVisit) => auditCrawl(result([p]), { consentRequired: false }).findings.map((f) => f.rule);
    expect(rules(page('/', [pv(), meta('1'), meta('2')]))).toEqual([]);
    expect(rules(page('/', [pv(), meta('1'), meta('1')]))).toEqual(['duplicate_page_view']);
    expect(rules(page('/', [pv()], { loaders: [gtm, { ...gtm, frame: true }] }))).toEqual([]);
    expect(rules(page('/', [pv()], { loaders: [gtm, gtm] }))).toEqual(['loaded_twice']);
    const gtag = loaderOf('https://www.googletagmanager.com/gtag/js?id=G-MAIN')!;
    expect(rules(page('/', [pv()], { loaders: [gtag, loaderOf('https://www.googletagmanager.com/gtag/js?id=G-MAIN&cx=c')!] }))).toEqual([]);
    // The page reloads: one finding with the real cause, not three with wrong ones.
    expect(rules(page('/', [{ ...pv(), doc: 1 }, { ...pv(), doc: 2 }], { loaders: [{ ...gtm, doc: 1 }, { ...gtm, doc: 2 }], documents: [O + '/', O + '/'] }))).toEqual(['page_reloads']);
    // Moved on before any tag ran: nothing is counted twice.
    expect(rules(page('/', [{ ...pv(), doc: 2 }], { loaders: [{ ...gtm, doc: 2 }], documents: [O + '/', O + '/en'] }))).toEqual([]);
  });
});
