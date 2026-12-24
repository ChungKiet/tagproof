/**
 * Visit pages like a first-time visitor and record what each one loads and sends.
 *
 * Every page gets a fresh browser context (no cookies, no stored consent), so the "before consent" phase is
 * what a new visitor's first page sends. If a consent selector is given, the crawler then clicks it and
 * records the "after consent" phase on the same page.
 */
import { chromium, type Browser } from 'playwright';
import { isTrackingUrl, parseRequest } from '../parsers/index.js';
import { DATALAYER_HOOK, dataLayerToHit, resolveDevice } from '../runner.js';
import type { Hit } from '../types.js';
import { createFrontier, normalizeUrl, readSitemaps, templateOf } from './discover.js';
import { isVendorScript, loaderOf, type Loader } from './loaders.js';

export interface CrawlOptions {
  url: string;
  maxPages: number;
  perTemplate: number;
  maxDepth: number;
  concurrency: number;
  settleMs: number;
  device: string;
  /** CSS selector of the banner's "accept" button: enables the after-consent phase. */
  consentClick?: string;
  /** Use robots.txt / sitemap.xml to seed the crawl (default true). */
  sitemap: boolean;
  include?: RegExp;
  exclude?: RegExp;
  /** Let vendor scripts and hits reach the vendors (default: answered locally). */
  passthrough?: boolean;
  headed?: boolean;
  onPage?: (p: PageVisit, done: number) => void;
}

export interface PageVisit {
  url: string;
  finalUrl: string;
  template: string;
  depth: number;
  /** Where the URL was found: "start", "sitemap" or the page that links to it. */
  source: string;
  status: number | null;
  title: string;
  error?: string;
  loaders: Loader[];
  /** Hits in order; `stepIndex` 0 = before consent, 1 = after the consent click. */
  hits: Hit[];
  pageErrors: string[];
  /** Was the consent selector found and clicked? */
  consentClicked: boolean;
  links: number;
  durationMs: number;
}

export interface CrawlResult {
  origin: string;
  startUrl: string;
  pages: PageVisit[];
  /** Pages seen but not visited because their template was sampled enough. */
  skipped: Record<string, number>;
  sitemapUrls: number;
  startedAt: string;
  durationMs: number;
  options: Omit<CrawlOptions, 'onPage' | 'include' | 'exclude'> & { include?: string; exclude?: string };
}

async function fetchText(url: string): Promise<string | null> {
  try {
    const res = await fetch(url, { signal: AbortSignal.timeout(10_000), redirect: 'follow' });
    return res.ok ? await res.text() : null;
  } catch {
    return null;
  }
}

async function visit(browser: Browser, url: string, o: CrawlOptions): Promise<Omit<PageVisit, 'template' | 'depth' | 'source'> & { found: string[] }> {
  const profile = resolveDevice(o.device);
  const context = await browser.newContext({ ...profile.options, ignoreHTTPSErrors: true });
  const t0 = Date.now();
  const hits: Hit[] = [];
  const loaders: Loader[] = [];
  const pageErrors: string[] = [];
  let phase = 0;
  let n = 0;
  const add = (h: Omit<Hit, 'id' | 'stepIndex' | 'userConsent' | 'timestamp'>) =>
    hits.push({ ...h, id: `h${++n}`, stepIndex: phase, userConsent: phase ? 'granted' : 'unknown', timestamp: Date.now() });

  await context.route((u) => isTrackingUrl(u), async (route) => {
    const req = route.request();
    const body = req.postData();
    for (const ev of parseRequest(req.url(), body)) {
      add({ destination: ev.destination, event: ev.event, params: ev.params, items: ev.items, trackingId: ev.trackingId, eventId: ev.eventId,
        consentSignal: ev.consentSignal, request: { url: req.url(), method: req.method(), body: body ?? undefined }, pageUrl: ev.pageUrl ?? '' });
    }
    if (o.passthrough) await route.continue(); else await route.fulfill({ status: 204, body: '' });
  });
  if (!o.passthrough) {
    await context.route((u) => isVendorScript(u.toString()), (route) =>
      route.fulfill({ status: 200, contentType: 'text/javascript', body: '/* answered locally by tagproof crawl */' }));
  }
  await context.exposeBinding('__tagproofDL', (source, entry: unknown) => {
    if (source.frame !== source.page?.mainFrame()) return;
    if (entry && typeof entry === 'object' && '__tagproof_lifecycle' in entry) return;
    const parsed = dataLayerToHit(entry);
    if (parsed) add({ destination: 'datalayer', ...parsed, request: { url: 'dataLayer.push', method: 'JS', body: JSON.stringify(entry) }, pageUrl: source.frame.url() });
  });
  await context.addInitScript(DATALAYER_HOOK);

  const page = await context.newPage();
  page.on('request', (req) => {
    if (req.frame() !== page.mainFrame() && req.resourceType() !== 'script') return;
    const l = loaderOf(req.url());
    if (l) loaders.push(l);
  });
  page.on('pageerror', (err) => pageErrors.push(err.message.split('\n')[0]));

  let status: number | null = null;
  let error: string | undefined;
  let title = '';
  let found: string[] = [];
  let consentClicked = false;
  try {
    const res = await page.goto(url, { waitUntil: 'load', timeout: 30_000 });
    status = res?.status() ?? null;
    await page.waitForTimeout(o.settleMs);
    title = await page.title().catch(() => '');
    found = await page.$$eval('a[href]', (as) => as.map((a) => (a as HTMLAnchorElement).href)).catch(() => []);
    // A library included twice is often fetched once (the second copy comes from cache), so count script elements too.
    const srcs = await page.$$eval('script[src]', (ss) => ss.map((x) => (x as HTMLScriptElement).src)).catch(() => [] as string[]);
    const fromDom = srcs.map(loaderOf).filter((l): l is Loader => !!l);
    const key = (l: Loader) => `${l.kind}|${l.id}`;
    for (const k of new Set(fromDom.map(key))) {
      const dom = fromDom.filter((l) => key(l) === k);
      const net = loaders.filter((l) => key(l) === k).length;
      for (let i = net; i < dom.length; i++) loaders.push(dom[i]);
    }
    if (o.consentClick) {
      const btn = page.locator(o.consentClick).first();
      if (await btn.isVisible().catch(() => false)) {
        phase = 1;
        await btn.click({ timeout: 5_000 });
        consentClicked = true;
        await page.waitForTimeout(o.settleMs);
      }
    }
  } catch (err) {
    error = (err instanceof Error ? err.message : String(err)).split('\n')[0];
  }
  const finalUrl = page.url();
  await context.close();
  return { url, finalUrl, status, title, error, loaders, hits, pageErrors, consentClicked, links: found.length, durationMs: Date.now() - t0, found };
}

export async function crawl(o: CrawlOptions): Promise<CrawlResult> {
  const started = Date.now();
  const start = normalizeUrl(o.url, o.url);
  if (!start) throw new Error(`Not a crawlable URL: ${o.url}`);
  const origin = new URL(start).origin;
  const frontier = createFrontier({ origin, maxPages: o.maxPages, perTemplate: o.perTemplate, maxDepth: o.maxDepth, include: o.include, exclude: o.exclude });
  frontier.offer([start], 0, 'start');
  let sitemapUrls = 0;
  if (o.sitemap) {
    const urls = await readSitemaps(origin, fetchText);
    sitemapUrls = urls.length;
    frontier.offer(urls, 1, 'sitemap');
  }

  const browser = await chromium.launch({ headless: !o.headed });
  const pages: PageVisit[] = [];
  let active = 0;
  try {
    // A small worker pool: each worker takes the next URL; links found feed the frontier.
    await new Promise<void>((resolve, reject) => {
      const pump = () => {
        let u: string | undefined;
        while (active < o.concurrency && (u = frontier.next())) {
          const url = u;
          active++;
          visit(browser, url, o).then(({ found, ...v }) => {
            const p: PageVisit = { ...v, template: templateOf(url), depth: frontier.depthOf(url), source: frontier.sourceOf(url) ?? 'start' };
            pages.push(p);
            if (!v.error && (v.status ?? 200) < 400) frontier.offer(found, p.depth + 1, url);
            o.onPage?.(p, pages.length);
            active--;
            pump();
          }, reject);
        }
        if (active === 0) resolve();
      };
      pump();
    });
  } finally {
    await browser.close();
  }
  const { onPage: _o, include, exclude, ...rest } = o;
  return {
    origin, startUrl: start, pages: pages.sort((a, b) => a.depth - b.depth || a.url.localeCompare(b.url)),
    skipped: Object.fromEntries(frontier.skipped), sitemapUrls, startedAt: new Date(started).toISOString(), durationMs: Date.now() - started,
    options: { ...rest, include: include?.source, exclude: exclude?.source },
  };
}
