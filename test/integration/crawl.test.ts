/**
 * End-to-end site audit: crawl the demo shop as a first-time visitor (sitemap + links, sampled per template).
 * Every site-wide template bug of the broken shop must be found; the fixed shop must come out clean.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { auditCrawl, type CrawlAudit } from '../../src/crawl/audit.js';
import { crawl, type CrawlResult } from '../../src/crawl/crawler.js';
import { crawlToJson, renderCrawlHtml, renderCrawlMarkdown } from '../../src/crawl/report.js';
// @ts-expect-error plain JS module
import { startServer } from '../../demo-shop/server.mjs';

type Server = { url: string; close: () => Promise<void> };
const servers: Server[] = [];

async function audit(opts: { fixed?: boolean; gtm?: string }): Promise<{ c: CrawlResult; a: CrawlAudit }> {
  const server: Server = await startServer({ port: 0, ...opts });
  servers.push(server);
  const c = await crawl({
    url: server.url + '/', maxPages: 40, perTemplate: 3, maxDepth: 4, concurrency: 4, settleMs: 400,
    device: 'desktop-chrome', consentClick: '#consent-accept', sitemap: true, stubLibraries: true,
  });
  return { c, a: auditCrawl(c, { consentRequired: true }) };
}

let broken: { c: CrawlResult; a: CrawlAudit };
let fixed: { c: CrawlResult; a: CrawlAudit };
let gtmFixed: { c: CrawlResult; a: CrawlAudit };

beforeAll(async () => {
  [broken, fixed, gtmFixed] = await Promise.all([audit({}), audit({ fixed: true }), audit({ gtm: 'fixed' })]);
}, 240_000);

afterAll(async () => {
  await Promise.all(servers.map((s) => s.close()));
});

const one = (r: { a: CrawlAudit }, rule: string, path?: string) =>
  r.a.findings.filter((f) => f.rule === rule && (!path || f.pages.some((u) => new URL(u).pathname === path)));

describe('crawl of the fixed shop', () => {
  it('finds nothing, on every template', () => {
    expect(fixed.a.findings).toEqual([]);
    expect(fixed.a.summary.templates).toBeGreaterThanOrEqual(7);
  });

  it('samples templates: 4 blog articles, 3 visited', () => {
    expect(fixed.c.pages.filter((p) => p.template === '/blog/:slug')).toHaveLength(3);
    expect(fixed.c.skipped['/blog/:slug']).toBe(1);
  });

  it('sees the GTM container on every page when the site runs on GTM', () => {
    expect(gtmFixed.a.findings).toEqual([]);
    expect(gtmFixed.a.baseline.containers).toEqual(['GTM-DEMO123']);
  });
});

describe('crawl of the broken shop: each template bug is found', () => {
  it('a template without the tag snippet', () => {
    expect(one(broken, 'no_tracking', '/about')).toHaveLength(1);
  });

  it('a hard-coded snippet on top of the tags: library twice, page_view twice, merged per template', () => {
    const [twice] = one(broken, 'loaded_twice');
    expect(twice.template).toBe('/blog/:slug');
    expect(twice.message).toContain('gtag.js G-DEMO12345 is loaded 2 times on 3 of 3 visited page(s) of template /blog/:slug (1 more not visited)');
    expect(one(broken, 'duplicate_page_view')[0].template).toBe('/blog/:slug');
  });

  it('a template sending to the test property', () => {
    expect(one(broken, 'ga4_id_drift', '/help')[0].message).toContain('G-TEST99999');
  });

  it('an email address in a linked URL, and the vendors that received it', () => {
    const [f] = one(broken, 'pii_in_url');
    expect(f.message).toContain('j***@example.com');
    expect(f.message).toContain('GA4, Meta Pixel received it');
    expect(f.message).toContain('/blog/how-we-glaze-our-mugs');
  });

  it('reports never repeat the leaked address', () => {
    for (const out of [renderCrawlHtml(broken.c, broken.a), renderCrawlMarkdown(broken.c, broken.a), JSON.stringify(crawlToJson(broken.c, broken.a))]) {
      expect(out.match(/.{0,60}jane\.doe(@|%40).{0,20}/)?.[0] ?? null).toBeNull();
    }
  });

  it('broken links from the sitemap and from the footer', () => {
    expect(one(broken, 'http_error', '/spring-sale')[0].message).toContain('linked from the sitemap');
    expect(one(broken, 'http_error', '/returns.html')).toHaveLength(1);
  });

  it('tags before consent, as one site-wide finding per vendor', () => {
    const f = one(broken, 'tag_before_consent');
    expect(f.map((x) => x.message.split(' ')[0]).sort()).toEqual(['GA4', 'Meta']);
    expect(f.every((x) => x.details?.siteWide)).toBe(true);
  });

  it('nothing else', () => {
    expect(broken.a.summary).toMatchObject({ errors: 7, warnings: 2 });
  });
});
