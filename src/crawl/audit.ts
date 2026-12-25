/**
 * Site-wide checks over a crawl. The site's own majority is the baseline: if 40 of 42 pages load GTM-ABC
 * and send to G-123, the two that don't are the bug, so no configuration is needed to start.
 *
 * Per-page problems are merged per template: "the blog article template sends page_view twice (5 of 5
 * pages visited, 120 more not visited)" is one finding, not five.
 */
import { doublePageViewCause } from '../rules/pageview.js';
import { hitFields } from '../rules/privacy.js';
import type { Hit, Severity, VendorDestination } from '../types.js';
import { EMAIL_RE, mask, safeDecode } from '../util.js';
import { VENDOR_NAME } from '../vendors.js';
import type { CrawlResult, PageVisit } from './crawler.js';
import { LOADER_NAME } from './loaders.js';

export interface CrawlFinding {
  fingerprint: string;
  rule: string;
  severity: Severity;
  message: string;
  template?: string;
  /** Visited pages where it was seen. */
  pages: string[];
  /** Something missing: false when the audit could not rule out that it was only late, or added another way. */
  sure?: boolean;
  details?: Record<string, unknown>;
}

export interface TemplateSummary {
  template: string;
  visited: number;
  skipped: number;
  example: string;
  containers: string[];
  ga4Ids: string[];
  pixels: string[];
  /** GA4 page_view hits per visited page, before consent. */
  pageViews: number[];
  errors: number;
  warnings: number;
}

export interface CrawlAudit {
  findings: CrawlFinding[];
  templates: TemplateSummary[];
  baseline: { containers: string[]; gtag: string[]; ga4Ids: string[]; metaPixels: string[]; tiktokPixels: string[] };
  summary: { pages: number; templates: number; errors: number; warnings: number; passed: boolean };
}

export const CRAWL_RULE_LABELS: Record<string, string> = {
  http_error: 'Broken page',
  page_failed: 'Page did not load',
  no_tracking: 'No tracking on page',
  container_missing: 'Container missing',
  unexpected_container: 'Unexpected container',
  loaded_twice: 'Tag loaded twice',
  page_reloads: 'Page loads itself again',
  ga4_id_drift: 'Wrong GA4 property',
  no_page_view: 'No page_view',
  duplicate_page_view: 'page_view sent twice',
  tag_before_consent: 'Tag before consent',
  consent_banner_missing: 'No consent banner',
  pii_in_url: 'Personal data in URL',
  pii_leak: 'Personal data sent',
  page_error: 'JavaScript error',
};

export interface AuditOptions {
  /** Ad tags must not fire, and Google tags must signal denied storage, before the visitor answers the banner. */
  consentRequired: boolean;
}

const uniq = <T>(xs: T[]) => [...new Set(xs)];

/** A URL safe to show in a report: email addresses (plain or %40-encoded) are masked. */
export const redactUrl = (u: string) => u.replace(/[A-Z0-9._%+-]+(?:@|%40)[A-Z0-9.-]+\.[A-Z]{2,}/gi, (m) => mask(safeDecode(m)));
/** Path and query of a page, redacted: what findings show instead of the full URL. */
export const pathOf = (u: string) => { try { const x = new URL(u); return redactUrl(x.pathname + x.search); } catch { return redactUrl(u); } };
const from = (p: PageVisit) => (p.source === 'sitemap' ? 'the sitemap' : p.source === 'start' ? 'the start URL' : pathOf(p.source));
const ok = (p: PageVisit) => !p.error && (p.status ?? 200) < 400;
const vendorHits = (p: PageVisit, phase?: number) => p.hits.filter((h) => h.destination !== 'datalayer' && (phase === undefined || h.stepIndex === phase));
const ga4Ids = (p: PageVisit) => uniq(vendorHits(p).filter((h) => h.destination === 'ga4' && h.trackingId).map((h) => h.trackingId!));
const containers = (p: PageVisit) => uniq(p.loaders.filter((l) => l.kind === 'gtm').map((l) => l.id));
const pixelIds = (p: PageVisit, d: 'meta' | 'tiktok') =>
  uniq([...vendorHits(p).filter((h) => h.destination === d && h.trackingId).map((h) => h.trackingId!), ...p.loaders.filter((l) => l.kind === d && l.id).map((l) => l.id)]);

function countBy<T>(xs: T[], key: (x: T) => string): Map<string, number> {
  const m = new Map<string, number>();
  for (const x of xs) m.set(key(x), (m.get(key(x)) ?? 0) + 1);
  return m;
}

const bare = (u: string) => u.replace(/#.*$/, '');

/** Ids used by at least half of the pages that have any tracking: the site's intended setup. */
function majority(pages: PageVisit[], ids: (p: PageVisit) => string[]): string[] {
  const counts = new Map<string, number>();
  for (const p of pages) for (const id of ids(p)) counts.set(id, (counts.get(id) ?? 0) + 1);
  return [...counts].filter(([, n]) => n * 2 >= pages.length).map(([id]) => id).sort();
}

export function auditCrawl(crawl: CrawlResult, opts: AuditOptions): CrawlAudit {
  const visited = crawl.pages;
  const good = visited.filter(ok);
  const tracked = good.filter((p) => p.loaders.length || vendorHits(p).length);
  const baseline = {
    containers: majority(tracked, containers),
    gtag: majority(tracked, (p) => uniq(p.loaders.filter((l) => l.kind === 'gtag').map((l) => l.id))),
    ga4Ids: majority(tracked, ga4Ids),
    metaPixels: majority(tracked, (p) => pixelIds(p, 'meta')),
    tiktokPixels: majority(tracked, (p) => pixelIds(p, 'tiktok')),
  };
  const siteSendsPageView = tracked.some((p) => vendorHits(p).some((h) => h.destination === 'ga4' && h.event === 'page_view'));

  // Raw per-page problems, merged below by (rule, key, template).
  interface Raw { rule: string; severity: Severity; key: string; page: PageVisit; text: (scope: string) => string; details?: Record<string, unknown>; perUrl?: boolean; sure?: boolean }
  const raw: Raw[] = [];
  const add = (r: Raw) => raw.push(r);

  // "Missing" is only proven on a page that was looked at twice, whose source does not mention the tag either, on a
  // site that writes its tag into the page. Most pages lacking it says more about this visit than about the site.
  const lacking = (id: string | null) => good.filter((p) => (id ? !containers(p).includes(id) : !p.loaders.length && !vendorHits(p).length));
  const proven = (p: PageVisit, id: string | null) => {
    const there = (x: PageVisit) => (id ? !!x.inSource?.includes(id) : !!x.inSource?.length);
    const having = good.filter((x) => !lacking(id).includes(x));
    return !!p.rechecked && !p.refusedScripts && !!p.inSource && !there(p) && lacking(id).length * 2 < good.length && having.filter(there).length * 2 > having.length;
  };

  for (const p of visited) {
    if (p.error) {
      add({ rule: 'page_failed', severity: 'warning', key: p.error.slice(0, 80), page: p, perUrl: true, text: () => `${pathOf(p.url)} did not load: ${p.error}.` });
      continue;
    }
    if ((p.status ?? 200) >= 400) {
      add({ rule: 'http_error', severity: 'warning', key: String(p.status), page: p, perUrl: true,
        text: () => `${pathOf(p.url)} returns HTTP ${p.status}; it is linked from ${from(p)}. Visitors (and ad clicks) landing here are lost, and nothing on it is tracked.` });
      continue;
    }

    const hasTracking = p.loaders.length > 0 || vendorHits(p).length > 0;
    if (!hasTracking) {
      if (tracked.length) {
        add({ rule: 'no_tracking', severity: 'error', key: '', page: p, sure: proven(p, null),
          text: (scope) => `No tag library loads and no hit is sent ${scope}, while the rest of the site loads ${baseline.containers.length ? baseline.containers.join(', ') : baseline.gtag.length ? `gtag.js ${baseline.gtag.join(', ')}` : 'its tags'}. Visits, conversions and ad audiences from these pages are lost: the template is missing the tag snippet.` });
      }
    } else {
      for (const id of baseline.containers.filter((c) => !containers(p).includes(c))) {
        add({ rule: 'container_missing', severity: 'error', key: id, page: p, sure: proven(p, id),
          text: (scope) => `${id}, the container the rest of the site loads, is missing ${scope}. Every tag managed in it is silent there.` });
      }
      for (const id of containers(p).filter((c) => !baseline.containers.includes(c))) {
        add({ rule: 'unexpected_container', severity: 'warning', key: id, page: p,
          text: (scope) => `${id} loads ${scope}, but not on the rest of the site${baseline.containers.length ? ` (${baseline.containers.join(', ')})` : ''}. An old or test container left in a template sends its own, unreviewed tags.` });
      }
    }

    // A second document in one visit (a reload or a redirect by script): both run their tags, although each tag is installed once.
    const docs = p.documents ?? [];
    if (docs.length > 1 && vendorHits(p, 0).some((h) => h.doc !== undefined && h.doc < Math.max(...vendorHits(p, 0).map((x) => x.doc ?? 0)))) {
      const to = docs[docs.length - 1];
      const same = bare(docs[0]) === bare(to);
      add({ rule: 'page_reloads', severity: 'warning', key: same ? 'reload' : 'redirect', page: p, details: { documents: docs.map(redactUrl) },
        text: (scope) => same
          ? `The page reloads itself after its tags have run ${scope}. One visit counts as ${docs.length} page views.`
          : `Visitors are moved on by a script after the tags have run ${scope} (for example from ${pathOf(docs[0])} to ${pathOf(to)}). One visit counts as ${docs.length} page views.` });
    }

    // The same library twice in one document. A copy in an iframe belongs to another page, and a reload loads everything anew.
    const loads = new Map<string, number>();
    const perDoc = countBy(p.loaders.filter((l) => !l.frame && !l.auto), (l) => `${l.kind}|${l.id}\u0000${l.doc ?? 0}`);
    for (const [k, n] of perDoc) { const id = k.split('\u0000')[0]; loads.set(id, Math.max(n, loads.get(id) ?? 0)); }
    for (const [k, n] of loads) {
      if (n < 2) continue;
      const [kind, id] = k.split('|') as [keyof typeof LOADER_NAME, string];
      add({ rule: 'loaded_twice', severity: 'error', key: k, page: p,
        text: (scope) => `${LOADER_NAME[kind]}${id ? ` ${id}` : ''} is loaded ${n} times ${scope}. Every tag in it can run twice: double page views, double conversions.` });
    }

    // GA4 properties.
    for (const id of ga4Ids(p).filter((x) => baseline.ga4Ids.length && !baseline.ga4Ids.includes(x))) {
      add({ rule: 'ga4_id_drift', severity: 'error', key: id, page: p,
        text: (scope) => `GA4 hits go to ${id} ${scope}, while the rest of the site sends to ${baseline.ga4Ids.join(', ')}. That traffic lands in another property (often a test one) and is missing from reports.` });
    }
    if (siteSendsPageView && hasTracking && !vendorHits(p).some((h) => h.destination === 'ga4' && h.event === 'page_view')) {
      add({ rule: 'no_page_view', severity: 'warning', key: '', page: p,
        text: (scope) => `GA4 receives no page_view ${scope}, although other pages send one. These pages are missing from page and landing-page reports.` });
    }
    // Per account, per document and per phase: two pixels are two accounts, and a site may send its first
    // page view only once the visitor accepts.
    const pageViews = (d: Hit['destination'], name: string) => {
      const out = new Map<string, number>();
      // Copies with the same event id are one event for Meta and TikTok.
      const ids = new Set<string>();
      const fresh = (h: Hit) => { if (d === 'ga4' || !h.eventId) return true; const k = `${h.trackingId}|${h.eventId}`; return ids.has(k) ? false : !!ids.add(k); };
      const n = countBy(vendorHits(p).filter((h) => h.destination === d && h.event.toLowerCase() === name.toLowerCase() && fresh(h)), (h) => `${h.trackingId ?? ''}\u0000${h.stepIndex}|${h.doc ?? 0}`);
      for (const [k, c] of n) { const id = k.split('\u0000')[0]; out.set(id, Math.max(c, out.get(id) ?? 0)); }
      return out;
    };
    const pvById = pageViews('ga4', 'page_view');
    for (const [id, n] of pvById) {
      if (n < 2) continue;
      const mine = vendorHits(p).filter((h) => h.destination === 'ga4' && h.event === 'page_view' && (h.trackingId ?? '') === id);
      const together = mine.map((h) => mine.filter((x) => x.stepIndex === h.stepIndex && x.doc === h.doc)).find((g) => g.length === n) ?? [];
      const cause = doublePageViewCause(together);
      add({ rule: 'duplicate_page_view', severity: 'error', key: `ga4|${id}`, page: p, details: { count: n },
        text: (scope) => `GA4 page_view is sent ${n} times per load to ${id || 'the same property'} ${scope}. Page views and sessions are inflated and engagement rate drops.${cause}` });
    }
    for (const d of ['meta', 'tiktok'] as const) {
      const name = d === 'meta' ? 'PageView' : 'Pageview';
      for (const [id, n] of pageViews(d, name)) {
        if (n < 2) continue;
        add({ rule: 'duplicate_page_view', severity: 'error', key: `${d}|${id}`, page: p, details: { count: n },
          text: (scope) => `${VENDOR_NAME[d]} ${name} is sent ${n} times per load to ${id || 'the same pixel'} ${scope}, so retargeting audiences and frequency data are off.` });
      }
    }

    // Consent on a first visit.
    if (opts.consentRequired) {
      for (const h of vendorHits(p, 0)) {
        const google = h.destination === 'ga4' || h.destination === 'gads';
        let problem = '';
        if (!google) problem = `${VENDOR_NAME[h.destination as VendorDestination]} fires before the visitor answers the cookie banner`;
        else if (!h.consentSignal) problem = `${VENDOR_NAME[h.destination as VendorDestination]} sends without any Consent Mode signal before the visitor answers the banner, so the hit counts as consented`;
        else if (h.consentSignal.adStorage === 'granted' || h.consentSignal.analyticsStorage === 'granted') problem = `${VENDOR_NAME[h.destination as VendorDestination]} reports storage as granted (gcs=${h.consentSignal.raw}) before the visitor answered the banner`;
        if (!problem) continue;
        add({ rule: 'tag_before_consent', severity: 'error', key: `${h.destination}|${google ? (h.consentSignal ? 'granted' : 'nosignal') : 'fired'}`, page: p,
          details: { event: h.event },
          text: (scope) => `${problem} ${scope} (first hit: "${h.event}").` });
      }
      if (crawl.options.consentClick && !p.consentClicked) {
        add({ rule: 'consent_banner_missing', severity: 'warning', key: '', page: p,
          text: (scope) => `The consent banner (${crawl.options.consentClick}) is not shown to a first-time visitor ${scope}. Visitors landing here can't refuse, and tags waiting for consent never fire.` });
      }
    }

    // Personal data.
    const pageUrl = safeDecode(p.finalUrl);
    const inUrl = pageUrl.match(EMAIL_RE)?.[0];
    if (inUrl) {
      const leaked = vendorHits(p).filter((h) => hitFields(h).some(([, v]) => safeDecode(v).includes(inUrl)));
      const vendors = uniq(leaked.map((h) => VENDOR_NAME[h.destination as VendorDestination]));
      add({ rule: 'pii_in_url', severity: 'error', key: '', page: p, perUrl: true,
        text: () => `${pathOf(p.url)} has an email address in the URL${vendors.length ? `, and ${vendors.join(', ')} received it with the page URL` : ''}. The link comes from ${from(p)}; move the address out of the URL (POST or a token).` });
    }
    for (const h of vendorHits(p)) {
      for (const [field, v] of hitFields(h)) {
        const email = safeDecode(v).match(EMAIL_RE)?.[0];
        if (!email || email === inUrl) continue;
        add({ rule: 'pii_leak', severity: 'error', key: `${h.destination}|${field}`, page: p,
          text: (scope) => `${VENDOR_NAME[h.destination as VendorDestination]} receives an email address (${mask(email)}) in "${field}" ${scope}.` });
      }
    }

    for (const e of uniq(p.pageErrors)) {
      add({ rule: 'page_error', severity: 'warning', key: e.slice(0, 120), page: p,
        text: (scope) => `JavaScript error ${scope}: "${e}". Code after the error does not run, including tags pushed from it.` });
    }
  }

  // ---- merge per template ----
  const byTemplate = new Map<string, PageVisit[]>();
  for (const p of visited) byTemplate.set(p.template, [...(byTemplate.get(p.template) ?? []), p]);
  // A problem on (nearly) every tracked template is one site-wide finding: the cause is shared (the tag setup).
  const trackedTemplates = new Set(tracked.map((p) => p.template));
  const siteWide = new Set<string>();
  const templatesOf = new Map<string, Set<string>>();
  for (const r of raw.filter((x) => !x.perUrl)) {
    const k = `${r.rule}|${r.key}`;
    templatesOf.set(k, (templatesOf.get(k) ?? new Set()).add(r.page.template));
  }
  for (const [k, ts] of templatesOf) {
    if (ts.size >= 3 && ts.size >= 0.8 * trackedTemplates.size) siteWide.add(k);
  }

  const groups = new Map<string, Raw[]>();
  for (const r of raw) {
    const wide = !r.perUrl && siteWide.has(`${r.rule}|${r.key}`);
    const k = `${r.rule}|${r.key}|${r.perUrl ? pathOf(r.page.url) : wide ? '*' : r.page.template}`;
    groups.set(k, [...(groups.get(k) ?? []), r]);
  }
  const findings: CrawlFinding[] = [];
  for (const [k, rs] of groups) {
    const r = rs[0];
    if (k.endsWith('|*')) {
      const ts = new Set(rs.map((x) => x.page.template));
      const pages = uniq(rs.map((x) => x.page.url));
      findings.push({
        fingerprint: `crawl|${k}`, rule: r.rule, severity: r.severity,
        message: r.text(`on every page template (${ts.size} of ${trackedTemplates.size} templates, ${pages.length} pages visited)`),
        pages, ...(r.sure === undefined ? {} : { sure: rs.every((x) => x.sure) }), details: { ...r.details, templates: [...ts].sort(), siteWide: true },
      });
      continue;
    }
    const template = r.page.template;
    const all = byTemplate.get(template) ?? [];
    const skipped = crawl.skipped[template] ?? 0;
    const scope = all.length === 1 && !skipped
      ? `on ${pathOf(r.page.url)}`
      : `on ${rs.length} of ${all.length} visited page(s) of template ${template}${skipped ? ` (${skipped} more not visited)` : ''}`;
    findings.push({
      fingerprint: `crawl|${k}`, rule: r.rule, severity: r.severity, message: r.text(scope),
      template: r.perUrl ? undefined : template, pages: uniq(rs.map((x) => x.page.url)), ...(r.sure === undefined ? {} : { sure: rs.every((x) => x.sure) }),
      details: { ...r.details, ...(r.perUrl ? {} : { visited: all.length, skipped }) },
    });
  }
  findings.sort((a, b) => (a.severity === b.severity ? b.pages.length - a.pages.length : a.severity === 'error' ? -1 : 1));

  const templates: TemplateSummary[] = [...byTemplate].map(([template, ps]) => {
    const f = findings.filter((x) => x.template === template || (!x.template && ps.some((p) => x.pages.includes(p.url))));
    return {
      template, visited: ps.length, skipped: crawl.skipped[template] ?? 0, example: ps[0].url,
      containers: uniq(ps.flatMap(containers)), ga4Ids: uniq(ps.flatMap(ga4Ids)),
      pixels: uniq(ps.flatMap((p) => [...pixelIds(p, 'meta').map((x) => `Meta ${x}`), ...pixelIds(p, 'tiktok').map((x) => `TikTok ${x}`)])),
      pageViews: ps.filter(ok).map((p) => vendorHits(p, 0).filter((h: Hit) => h.destination === 'ga4' && h.event === 'page_view').length),
      errors: f.filter((x) => x.severity === 'error').length, warnings: f.filter((x) => x.severity === 'warning').length,
    };
  }).sort((a, b) => b.errors - a.errors || b.warnings - a.warnings || a.template.localeCompare(b.template));

  const errors = findings.filter((f) => f.severity === 'error').length;
  const warnings = findings.length - errors;
  return { findings, templates, baseline, summary: { pages: visited.length, templates: templates.length, errors, warnings, passed: errors === 0 } };
}
