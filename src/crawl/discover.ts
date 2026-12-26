/**
 * Which pages to visit: sitemap(s) first, then links found on visited pages, all on one origin.
 *
 * Big sites have thousands of pages built from a few templates (product, category, article). Tracking
 * bugs live in templates, so the crawl groups URLs by template and visits a few pages of each instead of
 * every page: `/product/123` and `/product/456` are the same template, `/about` is its own.
 */

/** Query parameters that never change what the page is (campaign tags, click ids). */
const NOISE_PARAMS = /^(utm_[a-z]+|gclid|gbraid|wbraid|fbclid|ttclid|msclkid|_ga|_gl|mc_[a-z]+|ref)$/i;
/** Links that are files, not pages. */
const FILE_EXT = /\.(pdf|zip|jpe?g|png|gif|webp|svg|ico|css|js|json|xml|txt|md|mp4|mp3|woff2?|ttf|csv|xlsx?|docx?)$/i;

/** Canonical form of a URL for de-duplication: no hash, no campaign params, sorted query. Null if off-site or not a page. */
export function normalizeUrl(raw: string, origin: string, base?: string): string | null {
  let u: URL;
  try { u = new URL(raw, base ?? origin); } catch { return null; }
  if (!/^https?:$/.test(u.protocol) || u.origin !== new URL(origin).origin) return null;
  if (FILE_EXT.test(u.pathname)) return null;
  u.hash = '';
  const keep = [...u.searchParams.entries()].filter(([k]) => !NOISE_PARAMS.test(k)).sort(([a], [b]) => a.localeCompare(b));
  u.search = '';
  for (const [k, v] of keep) u.searchParams.append(k, v);
  return u.toString();
}

const looksLikeId = (seg: string) =>
  /^\d+$/.test(seg) || /^[0-9a-f]{8,}$/i.test(seg) || /^[0-9a-f-]{32,36}$/i.test(seg) || /\d/.test(seg) && seg.length > 6;
const looksLikeSlug = (seg: string) => seg.split('-').length >= 3;

/**
 * The template a URL belongs to: id-like path segments become `:id`, long slugs `:slug`, query values `*`.
 * `/blog/2024/how-we-track-orders?page=2` → `/blog/:id/:slug?page=*`.
 */
export function templateOf(raw: string): string {
  const u = new URL(raw);
  const segs = u.pathname.split('/').map((s, i, all) => {
    if (!s) return s;
    if (looksLikeId(s)) return ':id';
    // Only the last segment can be a slug: /category/shoes stays as is, /blog/my-first-post does not.
    if (i === all.length - 1 && looksLikeSlug(s.replace(/\.html?$/, ''))) return ':slug';
    return s;
  });
  const keys = [...new Set([...u.searchParams.keys()])].sort();
  return segs.join('/') + (keys.length ? '?' + keys.map((k) => `${k}=*`).join('&') : '');
}

/** URLs listed in a sitemap or sitemap index (nested indexes are followed, bounded). */
export async function readSitemaps(origin: string, fetcher: (url: string) => Promise<string | null>, limit = 5000): Promise<string[]> {
  const queue: string[] = [];
  const robots = await fetcher(new URL('/robots.txt', origin).toString());
  for (const m of robots?.matchAll(/^\s*sitemap:\s*(\S+)/gim) ?? []) queue.push(m[1]);
  if (!queue.length) queue.push(new URL('/sitemap.xml', origin).toString());
  const seen = new Set<string>();
  const pages: string[] = [];
  while (queue.length && seen.size < 50 && pages.length < limit) {
    const url = queue.shift()!;
    if (seen.has(url)) continue;
    seen.add(url);
    const xml = await fetcher(url);
    if (!xml) continue;
    const locs = [...xml.matchAll(/<loc>\s*([^<\s]+)\s*<\/loc>/gi)].map((m) => m[1].replace(/&amp;/g, '&'));
    if (/<sitemapindex/i.test(xml)) queue.push(...locs);
    else pages.push(...locs);
  }
  return pages.slice(0, limit);
}

/** Source of a page that is only visited because an earlier audit did. Found on the site too, it gets that source. */
export const EARLIER = 'earlier';

export interface Frontier {
  /** Next URL to visit, or undefined when the budget is spent or nothing is left. */
  next(): string | undefined;
  /** Offer URLs found on a page (or in a sitemap). */
  offer(urls: string[], depth: number, source: string): void;
  depthOf(url: string): number;
  /** Where a URL was first found (a page URL or "sitemap"). */
  sourceOf(url: string): string | undefined;
  /** URLs seen but not visited because their template was already sampled enough, per template. */
  skipped: Map<string, number>;
}

export interface FrontierOptions {
  origin: string;
  maxPages: number;
  perTemplate: number;
  maxDepth: number;
  include?: RegExp;
  exclude?: RegExp;
}

/** Breadth-first frontier with a page budget and a per-template sample size. */
export function createFrontier(o: FrontierOptions): Frontier {
  const queue: string[] = [];
  const depth = new Map<string, number>();
  const source = new Map<string, string>();
  const perTemplate = new Map<string, number>();
  const skipped = new Map<string, number>();
  let handedOut = 0;
  return {
    skipped,
    depthOf: (u) => depth.get(u) ?? 0,
    sourceOf: (u) => source.get(u),
    offer(urls, d, from) {
      if (d > o.maxDepth) return;
      for (const raw of urls) {
        const u = normalizeUrl(raw, o.origin);
        if (!u) continue;
        if (depth.has(u)) { if (from !== EARLIER && source.get(u) === EARLIER) source.set(u, from); continue; }
        const path = new URL(u).pathname + new URL(u).search;
        if (o.include && !o.include.test(path)) continue;
        if (o.exclude?.test(path)) continue;
        depth.set(u, d);
        source.set(u, from);
        queue.push(u);
      }
    },
    next() {
      while (queue.length && handedOut < o.maxPages) {
        const u = queue.shift()!;
        const t = templateOf(u);
        const n = perTemplate.get(t) ?? 0;
        if (n >= o.perTemplate) { skipped.set(t, (skipped.get(t) ?? 0) + 1); continue; }
        perTemplate.set(t, n + 1);
        handedOut++;
        return u;
      }
      return undefined;
    },
  };
}
