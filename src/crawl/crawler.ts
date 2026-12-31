/**
 * Visit pages like a first-time visitor and record what each one loads and sends.
 *
 * Every page gets a fresh browser context (no cookies, no stored consent), so the "before consent" phase is
 * what a new visitor's first page sends. If a consent selector is given, the crawler then clicks it and
 * records the "after consent" phase on the same page.
 */
import type { Browser } from 'playwright';
import { closingHook } from '../leaving.js';
import { restrictNavigation, isBotCheck, launchChromium, moveMouse, onDocument, tagClock, watchPage, type Watch } from '../browser.js';
import { isTrackingUrl, parseRequest } from '../parsers/index.js';
import { DATALAYER_HOOK, dataLayerToHit, onNewDocument, resolveDevice } from '../runner.js';
import type { Hit } from '../types.js';
import { createFrontier, EARLIER, normalizeUrl, readSitemaps, templateOf } from './discover.js';
import { isVendorScript, loaderOf, type Loader } from './loaders.js';

export interface CrawlOptions {
  restrictOrigin?: string;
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
  /** Pages of an earlier audit, to open before any other. */
  first?: string[];
  include?: RegExp;
  exclude?: RegExp;
  /** Let tracking hits reach the vendors (default: answered locally). */
  passthrough?: boolean;
  /** Answer vendor libraries (gtm.js, fbevents.js, ...) with an empty file. Off by default: without gtm.js no GTM tag fires. */
  stubLibraries?: boolean;
  /** Browser traffic and sitemap requests go through this guard (audits of URLs typed by strangers). */
  proxy?: string;
  fetchText?: (url: string) => Promise<string | null>;
  userAgentSuffix?: string;
  headed?: boolean;
  /** Visit pages that look untracked a second time, alone and slower, before believing it. */
  recheck?: boolean;
  /** The site belongs to a stranger: sandbox, memory limit, and an end to pages that run away. */
  contain?: boolean;
  /** Start no more pages after this long (ms). */
  maxMs?: number;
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
  /** Addresses of the documents the visit loaded without being asked to: more than one means a reload or a redirect by script. */
  documents?: string[];
  links: number;
  /** When the visit began (epoch ms). */
  at?: number;
  durationMs: number;
  /** Ids of tags (GTM-, G-, AW-, GT-) written in the page as the server sent it. */
  inSource?: string[];
  /** Lacked something most other pages have, and still did when visited again alone, with more time. */
  rechecked?: boolean;
  /** Scripts of the page that the server refused (too many requests, bot protection) or that never arrived: what it lacks proves nothing. */
  refusedScripts?: number;
  /** A file that is not a web page (text, a feed): nothing to track. */
  notHtml?: boolean;
}

export interface CrawlResult {
  origin: string;
  startUrl: string;
  pages: PageVisit[];
  /** Pages seen but not visited because their template was sampled enough. */
  skipped: Record<string, number>;
  sitemapUrls: number;
  /** Pages from `first` that no longer exist and that nothing on the site leads to any more: not a broken page. */
  gone?: string[];
  /** `maxMs` ran out with pages left to visit. */
  cutShort?: boolean;
  startedAt: string;
  durationMs: number;
  options: Omit<CrawlOptions, 'onPage' | 'include' | 'exclude' | 'fetchText' | 'proxy'> & { include?: string; exclude?: string };
}

/** Starts like the message of a page that was closed, so it is not visited a second time. */
const BOT_CHECK = 'The page asked for a bot check';

async function fetchText(url: string): Promise<string | null> {
  try {
    const res = await fetch(url, { signal: AbortSignal.timeout(10_000), redirect: 'follow' });
    return res.ok ? await res.text() : null;
  } catch {
    return null;
  }
}

/** A page that breaks (or takes the browser with it) is one failed page, never the end of the crawl. */
async function visit(browser: Browser, url: string, o: CrawlOptions, usual?: string[]): ReturnType<typeof visitPage> {
  const t0 = Date.now();
  return visitPage(browser, url, o, usual).catch((err: unknown) => ({
    url, finalUrl: url, status: null, title: '', error: (err instanceof Error ? err.message : String(err)).split('\n')[0],
    loaders: [], hits: [], pageErrors: [], consentClicked: false, links: 0, at: t0, durationMs: Date.now() - t0, found: [],
  }));
}

async function visitPage(browser: Browser, url: string, o: CrawlOptions, usual: string[] = []): Promise<Omit<PageVisit, 'template' | 'depth' | 'source'> & { found: string[] }> {
  const profile = resolveDevice(o.device);
  const context = await browser.newContext({
    ...profile.options, ignoreHTTPSErrors: !o.restrictOrigin, ...(o.restrictOrigin ? { serviceWorkers: 'block' as const } : {}),
    ...(o.userAgentSuffix ? { userAgent: `${profile.options.userAgent} ${o.userAgentSuffix}` } : {}),
  });
  const t0 = Date.now();
  const hits: Hit[] = [];
  const loaders: Loader[] = [];
  const pageErrors: string[] = [];
  const documents: string[] = [];
  let phase = 0;
  let n = 0;
  let docs = 0;
  const add = (h: Omit<Hit, 'id' | 'stepIndex' | 'userConsent' | 'timestamp'>) =>
    hits.push({ ...h, id: `h${++n}`, stepIndex: phase, userConsent: phase ? 'granted' : 'unknown', timestamp: Date.now(), doc: docs });

  await context.route((u) => isTrackingUrl(u), async (route) => {
    const req = route.request();
    const body = req.postData();
    for (const ev of parseRequest(req.url(), body)) {
      add({ destination: ev.destination, event: ev.event, params: ev.params, items: ev.items, trackingId: ev.trackingId, eventId: ev.eventId,
        consentSignal: ev.consentSignal, explicit: ev.explicit, request: { url: req.url(), method: req.method(), body: body ?? undefined }, pageUrl: ev.pageUrl ?? '' });
    }
    if (o.passthrough) await route.continue(); else await route.fulfill({ status: 204, body: '' });
  });
  if (o.stubLibraries) {
    await context.route((u) => isVendorScript(u.toString()), (route) =>
      route.fulfill({ status: 200, contentType: 'text/javascript', body: '/* answered locally by tagproof crawl */' }));
  }
  await context.exposeBinding('__tagproofDL', (source, entry: unknown) => {
    if (source.frame !== source.page?.mainFrame()) return;
    if (entry && typeof entry === 'object' && '__tagproof_lifecycle' in entry) {
      const e = entry as { __tagproof_lifecycle: string; url?: string };
      if (e.__tagproof_lifecycle !== 'page' || !/^https?:/.test(e.url ?? '')) return;
      // A reload after the consent click is what many banners do on purpose.
      if (phase === 0) documents.push(e.url ?? '');
      return;
    }
    const parsed = dataLayerToHit(entry);
    if (parsed) add({ destination: 'datalayer', ...parsed, request: { url: 'dataLayer.push', method: 'JS', body: JSON.stringify(entry) }, pageUrl: source.frame.url() });
  });
  if (!o.passthrough) await context.addInitScript(closingHook({ allTools: false, block: true, record: false }));
  await context.addInitScript(DATALAYER_HOOK);

  const clock = tagClock(context);
  const page = await context.newPage();
  if (o.restrictOrigin) await restrictNavigation(page, o.restrictOrigin);
  const watch: Watch | undefined = o.contain ? watchPage(context, page) : undefined;
  onNewDocument(page, () => { docs++; });
  page.on('request', (req) => {
    if (req.frame() !== page.mainFrame() && req.resourceType() !== 'script') return;
    const l = loaderOf(req.url());
    if (l) loaders.push({ ...l, doc: docs, ...(req.frame() !== page.mainFrame() ? { frame: true } : {}) });
  });
  let refusedScripts = 0;
  let botCheck = false;
  onDocument(page, (r) => { botCheck = isBotCheck(r); });
  page.on('response', (r) => { if (r.request().resourceType() === 'script' && [403, 429, 500, 502, 503, 504].includes(r.status())) refusedScripts++; });
  page.on('requestfailed', (r) => { if (r.resourceType() === 'script' && !/aborted|csp|blocked/i.test(r.failure()?.errorText ?? '')) refusedScripts++; });
  page.on('pageerror', (err) => pageErrors.push(err.message.split('\n')[0]));

  let status: number | null = null;
  let error: string | undefined;
  let title = '';
  let found: string[] = [];
  let consentClicked = false;
  let inSource: string[] | undefined;
  let notHtml = false;
  try {
    const res = await page.goto(url, { waitUntil: 'domcontentloaded', timeout: 30_000 });
    await page.waitForLoadState('load', { timeout: 15_000 }).catch(() => undefined);
    status = res?.status() ?? null;
    const type = res?.headers()['content-type'];
    notHtml = !!type && !/html/i.test(type);
    const source = await res?.text().catch(() => undefined);
    if (source !== undefined) inSource = [...new Set(source.match(/\b(?:GTM-[A-Z0-9]{4,10}|(?:G|AW|GT)-[A-Z0-9]{6,12})\b/g) ?? [])];
    await moveMouse(page);
    await clock.settle(page, o.settleMs);
    // Second look: as long as something is missing that other pages have, give it time.
    const until = Date.now() + 10_000;
    const missing = () => { const s = signature({ loaders, hits, consentClicked }); return usual.some((k) => k !== 'banner' && !s.has(k)); };
    while (!botCheck && missing() && Date.now() < until) await page.waitForTimeout(250);
    if (botCheck) throw new Error(BOT_CHECK);
    title = await page.title().catch(() => '');
    found = await page.$$eval('a[href]', (as) => as.map((a) => (a as HTMLAnchorElement).href)).catch(() => []);
    // A library included twice is often fetched once (the second copy comes from cache), so count script elements too.
    // Scripts a consent tool holds back (type="text/plain") do not run and do not count.
    const srcs = await page.$$eval('script[src]', (ss) => (ss as HTMLScriptElement[]).filter((x) => !x.type || /javascript|module/i.test(x.type)).map((x) => x.src)).catch(() => [] as string[]);
    const fromDom = srcs.map(loaderOf).filter((l): l is Loader => !!l);
    const key = (l: Loader) => `${l.kind}|${l.id}|${l.auto ?? ''}`;
    for (const k of new Set(fromDom.map(key))) {
      const dom = fromDom.filter((l) => key(l) === k);
      const net = loaders.filter((l) => key(l) === k && !l.frame && l.doc === docs).length;
      for (let i = net; i < dom.length; i++) loaders.push({ ...dom[i], doc: docs });
    }
    if (o.consentClick) {
      const btn = page.locator(o.consentClick).first();
      // Banners often come from a slow third party: give this one time before calling it missing.
      if (await btn.waitFor({ state: 'visible', timeout: Math.max(o.settleMs * 1.5, 2_000) }).then(() => true, () => false)) {
        phase = 1;
        await btn.click({ timeout: 5_000 });
        consentClicked = true;
        await clock.settle(page, o.settleMs);
      }
    }
  } catch (err) {
    error = (err instanceof Error ? err.message : String(err)).split('\n')[0];
  }
  if (watch?.reason) error = `The page ${watch.reason}`;
  watch?.stop();
  const finalUrl = page.url();
  await context.close().catch(() => undefined);
  return { url, finalUrl, status, title, error, loaders, hits, pageErrors, consentClicked, documents, inSource, ...(refusedScripts ? { refusedScripts } : {}), ...(notHtml ? { notHtml } : {}), links: found.length, at: t0, durationMs: Date.now() - t0, found };
}

type Seen = Pick<PageVisit, 'loaders' | 'hits' | 'consentClicked'>;
/** Banner, tag libraries and hits a page showed, as one comparable set. */
const signature = (p: Seen) =>
  new Set([...(p.consentClicked ? ['banner'] : []), ...p.loaders.map((l) => `${l.kind}:${l.id}`), ...p.hits.filter((h) => h.destination !== 'datalayer').map((h) => h.destination)]);

/**
 * A slow page can end its visit before its tags load, which looks exactly like a page without tags. Pages that
 * lack something most others have are visited again on their own; what either visit saw counts as present.
 */
async function recheck(browser: Browser, pages: PageVisit[], o: CrawlOptions, late: () => boolean): Promise<void> {
  const good = pages.filter((p) => (p.status ?? 200) < 400 && !p.error);
  const counts = new Map<string, number>();
  for (const p of good) for (const k of signature(p)) counts.set(k, (counts.get(k) ?? 0) + 1);
  const usual = [...counts].filter(([, n]) => n * 2 >= good.length).map(([k]) => k);
  const lacks = (p: Seen) => usual.filter((k) => !signature(p).has(k)).length;
  // A page that ran away once would only do it again.
  const doubtful = pages.filter((x) => (x.error && !x.error.startsWith('The page ')) || (good.includes(x) && lacks(x) > 0));
  const one = async (p: PageVisit) => {
    const { found: _found, ...again } = await visit(browser, p.url, { ...o, settleMs: Math.max(o.settleMs * 1.5, 1000) }, usual);
    if (!again.error && (p.error || lacks(again) < lacks(p))) Object.assign(p, again, { error: undefined });
    if (!again.error) p.rechecked = true;
  };
  // Two at a time: gentler than the crawl, without making a slow site wait for minutes.
  await Promise.all([0, 1].map(async () => { for (let p = doubtful.shift(); p && !late(); p = doubtful.shift()) await one(p); }));
}

export async function crawl(o: CrawlOptions): Promise<CrawlResult> {
  const started = Date.now();
  const start = normalizeUrl(o.url, o.url);
  if (!start) throw new Error(`Not a crawlable URL: ${o.url}`);
  const origin = new URL(start).origin;
  const frontier = createFrontier({ origin, maxPages: o.maxPages, perTemplate: o.perTemplate, maxDepth: o.maxDepth, include: o.include, exclude: o.exclude });
  frontier.offer([start], 0, 'start');
  if (o.first?.length) frontier.offer(o.first, 1, EARLIER);
  let sitemapUrls = 0;
  if (o.sitemap) {
    const urls = await readSitemaps(origin, o.fetchText ?? fetchText);
    sitemapUrls = urls.length;
    frontier.offer(urls, 1, 'sitemap');
  }

  const browser = await launchChromium(o.headed, { proxy: o.proxy, contain: o.contain });
  const late = () => o.maxMs !== undefined && Date.now() - started > o.maxMs;
  let cutShort = false;
  let turnedAway = 0;
  const pages: PageVisit[] = [];
  let active = 0;
  try {
    // A small worker pool: each worker takes the next URL; links found feed the frontier.
    await new Promise<void>((resolve, reject) => {
      const pump = () => {
        let u: string | undefined;
        while (active < o.concurrency && (u = frontier.next())) {
          // A firewall that has started to ask for proof is not worn down: stop asking.
          if (late() || turnedAway >= 3) { cutShort = true; break; }
          const url = u;
          active++;
          visit(browser, url, o).then(({ found, ...v }) => {
            const p: PageVisit = { ...v, template: templateOf(url), depth: frontier.depthOf(url), source: frontier.sourceOf(url) ?? 'start' };
            if (v.error === BOT_CHECK) turnedAway++;
            if (!v.notHtml) pages.push(p);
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
    if (o.recheck && !late()) await recheck(browser, pages, o, late);
  } finally {
    await browser.close();
  }
  const gone: string[] = [];
  const kept = pages.filter((p) => {
    p.source = frontier.sourceOf(p.url) ?? p.source; // a link to it may have been found since
    if (p.source !== EARLIER) return true;
    if (p.status === 404 || p.status === 410) { gone.push(p.url); return false; }
    p.source = 'start';
    return true;
  });
  const { onPage: _o, fetchText: _f, proxy: _p, include, exclude, ...rest } = o;
  return {
    origin, startUrl: start, pages: kept.sort((a, b) => a.depth - b.depth || a.url.localeCompare(b.url)),
    skipped: Object.fromEntries(frontier.skipped), sitemapUrls, ...(gone.length ? { gone } : {}), ...(cutShort ? { cutShort } : {}), startedAt: new Date(started).toISOString(), durationMs: Date.now() - started,
    options: { ...rest, include: include?.source, exclude: exclude?.source },
  };
}
