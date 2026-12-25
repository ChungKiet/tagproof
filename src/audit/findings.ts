/**
 * Turns what the audit visits recorded into findings a shop owner can act on. Pure: no browser, no network.
 *
 * Rule for every check: report only what the recorded requests prove. A step that was not reached, or a click
 * that may have failed, gives "not checked", never "not tracked".
 */
import type { CrawlAudit, CrawlFinding } from '../crawl/audit.js';
import type { CrawlResult } from '../crawl/crawler.js';
import { LOADER_NAME } from '../crawl/loaders.js';
import type { Hit, RunResult, Severity, VendorDestination } from '../types.js';
import { gcdDenied } from '../parsers/ga4.js';
import { CONSENT_MODE_VENDORS, VENDOR_NAME } from '../vendors.js';
import { cookieOwner, trackerName } from './trackers.js';
import { EVENTS, isEvent, SHOP_VENDORS, STAGES, stageOf, type FunnelStage, type ShopVendor } from './events.js';
import type { Role } from './funnel.js';
import { AREAS, type Area, type AreaResult, type AuditFinding, type AuditTool, type MatrixCell } from './types.js';

/** One recorded visit, without the browser. */
export interface VisitData {
  /** "computer", "phone": how the report calls it. */
  label: string;
  run: RunResult;
  roles: Role[];
  reached: Set<Role>;
  addConfirmed: boolean;
  stopped?: string;
}

export interface AnalysisInput {
  origin: string;
  banner: { cmp: string | null; accept: { text: string } | null; reject: { text: string } | null } | null;
  /** Visits that accept cookies (or have no banner to accept). */
  visits: VisitData[];
  /** The visit that refuses cookies: home, reject, then more pages. Without a reject button it only has the start page. */
  refuse: VisitData;
  crawl?: { result: CrawlResult; audit: CrawlAudit };
  isShop: boolean;
  productFound: boolean;
  price: number | null;
  /** Servers of unknown tools that were contacted before the visitor chose anything. */
  unknown?: string[];
  /** Tools the site's own Content-Security-Policy keeps from sending. */
  policyBlocked?: { tool: string; host: string }[];
  /** The look at the other pages broke off without a result. */
  crawlFailed?: boolean;
}

export interface Analysis {
  findings: AuditFinding[];
  areas: AreaResult[];
  matrix: MatrixCell[];
  tools: AuditTool[];
  limits: string[];
}

const uniq = <T>(xs: T[]) => [...new Set(xs)];
/** Names in a title: all of a few, a number when there are many (the evidence lists every one). */
const some = (xs: string[]) => (xs.length > 4 ? `${xs.length} tools` : list(xs));
const list = (xs: string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`);
const isVendor = (h: Hit) => h.destination !== 'datalayer';
const nameOf = (h: Hit) => VENDOR_NAME[h.destination as VendorDestination];

/** Why a Google hit counts as "tracked", or null when Consent Mode marks it as refused. */
function googleProblem(h: Hit): string | null {
  if (!h.consentSignal && gcdDenied(`${h.request.url}&${h.request.body ?? ''}`)) return null;
  if (!h.consentSignal) return 'no Consent Mode signal, so Google treats the visitor as having agreed';
  if (h.consentSignal.analyticsStorage === 'granted' || h.consentSignal.adStorage === 'granted') return `it tells Google the visitor agreed (gcs=${h.consentSignal.raw})`;
  return null;
}

/** Google Ads conversions are identified by a label that says nothing to a reader. */
const eventText = (h: Hit) => (h.destination === 'gads' && /[A-Z0-9]/.test(h.event) && h.event.length > 12 ? `a conversion (label ${h.event})` : `"${h.event}"`);

interface Offence { tool: string; google: boolean; text: string }

/** Everything that tracks the visitor in the given steps although they have not agreed. */
function offences(v: VisitData, steps: (i: number) => boolean): Offence[] {
  const out = new Map<string, Offence>();
  for (const h of v.run.hits) {
    if (!isVendor(h) || !steps(h.stepIndex) || h.userConsent === 'granted') continue;
    const google = CONSENT_MODE_VENDORS.has(h.destination);
    const why = google ? googleProblem(h) : '';
    if (why === null) continue;
    const key = h.destination + why;
    if (!out.has(key)) out.set(key, { tool: nameOf(h), google, text: `${nameOf(h)} sent ${eventText(h)}${h.trackingId ? ` to ${h.trackingId}` : ''}${why ? `: ${why}` : ''} (${v.label})` });
  }
  for (const t of v.run.trackers ?? []) {
    if (!steps(t.stepIndex) || t.userConsent === 'granted' || out.has(t.key)) continue;
    out.set(t.key, { tool: trackerName(t.key), google: false, text: `${trackerName(t.key)} received data (${v.label})` });
  }
  return [...out.values()];
}

function cookiesAt(v: VisitData, stepIndex: number): string[] {
  return v.run.steps[stepIndex]?.trackingCookies ?? [];
}

const cookieText = (names: string[]) => `Tracking cookies stored: ${names.map((n) => `${n} (${cookieOwner(n) ?? 'tracking'})`).join(', ')}`;

/** Merge per-device texts that only differ in the trailing "(computer)" / "(phone)". */
function mergeDevices(lines: string[]): string[] {
  const m = new Map<string, string[]>();
  for (const l of lines) {
    const [, text, dev] = /^(.*) \((computer|phone|tablet|[^()]*)\)$/s.exec(l) ?? [null, l, ''];
    m.set(text!, uniq([...(m.get(text!) ?? []), dev!].filter(Boolean)));
  }
  return [...m].map(([t, d]) => (d.length ? `${t} (${d.join(', ')})` : t));
}

export function buildMatrix(visits: VisitData[], vendors: ShopVendor[]): MatrixCell[] {
  const out: MatrixCell[] = [];
  for (const v of visits) {
    for (const s of STAGES) {
      const steps = new Set(v.roles.flatMap((r, i) => (s.roles.includes(r) && v.run.steps[i]?.ok ? [i] : [])));
      const main = s.stage === 'page' ? 'home' : s.stage;
      const reached = v.reached.has(main as Role);
      const inSteps = v.run.hits.filter((h) => steps.has(h.stepIndex));
      const seenAnywhere = inSteps.some((h) => stageOf(h) === s.stage || (h.destination === 'datalayer' && h.event === EVENTS.ga4[s.stage]));
      for (const vendor of vendors) {
        const count = inSteps.filter((h) => isEvent(h, vendor, s.stage)).length;
        // An unconfirmed add-to-cart that no tool noticed may simply not have worked.
        const unsure = s.stage === 'add_to_cart' && !v.addConfirmed && !seenAnywhere;
        out.push({ vendor, stage: s.stage, device: v.label, count: count || (reached && !unsure) ? count : null });
      }
    }
  }
  return out;
}

function toolsOf(input: AnalysisInput): AuditTool[] {
  const tools = new Map<string, AuditTool>();
  const add = (key: string, name: string, id: string | undefined, hits: number) => {
    const t = tools.get(key) ?? { key, name, ids: [], hits: 0 };
    if (id && !t.ids.includes(id)) t.ids.push(id);
    t.hits += hits;
    tools.set(key, t);
  };
  for (const p of input.crawl?.result.pages ?? []) {
    for (const l of p.loaders) if (l.kind === 'gtm') add('gtm', 'Google Tag Manager', l.id, 0);
    for (const h of p.hits) if (isVendor(h)) add(h.destination, nameOf(h), h.trackingId, 0);
  }
  for (const v of [...input.visits, input.refuse]) {
    for (const h of v.run.hits) if (isVendor(h)) add(h.destination, nameOf(h), h.trackingId, 1);
    for (const t of v.run.trackers ?? []) add(t.key, trackerName(t.key), undefined, 1);
  }
  const order = ['gtm', 'ga4', 'gads', 'meta', 'tiktok'];
  return [...tools.values()].sort((a, b) => (order.indexOf(a.key) + 1 || 99) - (order.indexOf(b.key) + 1 || 99) || a.name.localeCompare(b.name));
}

export function analyse(input: AnalysisInput): Analysis {
  const { visits, refuse, banner, crawl } = input;
  const findings: AuditFinding[] = [];
  const limits: string[] = [];
  const add = (f: AuditFinding) => findings.push({ ...f, evidence: uniq(f.evidence) });
  const tools = toolsOf(input);

  // ---------- Consent ----------
  const all = [...visits, refuse];
  const homeOffences = all.flatMap((v) => offences(v, (i) => v.roles[i] === 'home'));
  const homeCookies = uniq(all.flatMap((v) => v.roles.flatMap((r, i) => (r === 'home' ? cookiesAt(v, i) : [])))).sort();
  const consentTools = uniq(homeOffences.map((o) => o.tool));
  const googleFix = 'For Google tags, set Consent Mode to "denied" by default, before the Google tag loads, and update it when the visitor accepts.';
  const otherFix = 'In your cookie tool or Google Tag Manager, make these tags wait for the visitor to accept.';
  const fixFor = (o: Offence[]) => [o.some((x) => !x.google) ? otherFix : '', o.some((x) => x.google) ? googleFix : ''].filter(Boolean).join(' ') || otherFix;
  if (banner) {
    if (homeOffences.length || homeCookies.length) {
      add({
        id: 'consent-before', area: 'consent', severity: 'error',
        title: homeOffences.length ? `${some(consentTools)} ${consentTools.length > 1 ? 'track' : 'tracks'} visitors before they answer the cookie banner` : 'Tracking cookies are stored before visitors answer the cookie banner',
        what: homeOffences.length
          ? 'The banner asks for permission, but these tools already receive data while it is still open.'
          : 'The banner asks for permission, but tracking cookies are already in the browser while it is still open.',
        impact: 'Where consent is required first (the EU, the UK and others), this is a violation regulators fine, and Google can limit ads features for it. The banner gives no real choice.',
        fix: fixFor(homeOffences),
        evidence: [...mergeDevices(homeOffences.map((o) => o.text)), ...(homeCookies.length ? [cookieText(homeCookies)] : [])],
      });
    }
    const rejectAt = refuse.roles.indexOf('reject');
    if (rejectAt >= 0 && refuse.run.steps[rejectAt]?.ok) {
      // Only pages opened after the refusal: a request already on its way when the button was clicked is not a violation.
      const after = offences(refuse, (i) => i > rejectAt);
      const last = refuse.run.steps.length - 1;
      const cookies = last > rejectAt ? cookiesAt(refuse, last) : [];
      if (after.length) {
        const names = uniq(after.map((o) => o.tool));
        add({
          id: 'consent-after-reject', area: 'consent', severity: 'error',
          title: `${some(names)} still ${names.length > 1 ? 'track' : 'tracks'} visitors who refuse cookies`,
          what: `After clicking "${banner.reject?.text || 'reject'}" and opening more pages, these tools keep receiving data as if the visitor had agreed.`,
          impact: 'This is the most serious consent problem: the visitor said no and is tracked anyway. It is what complaints and regulator checks look for first.',
          fix: fixFor(after),
          evidence: [...after.map((o) => o.text), ...(cookies.length ? [cookieText(cookies)] : [])],
        });
      } else if (cookies.length) {
        add({
          id: 'cookies-after-reject', area: 'consent', severity: 'warning',
          title: 'Tracking cookies stay in the browser after a refusal',
          what: `After clicking "${banner.reject?.text || 'reject'}", tracking cookies are still stored.`,
          impact: 'Nothing was sent with them during the check, but storing them without agreement is itself not allowed where consent is required.',
          fix: 'Let the cookie tool delete these cookies on refusal, and do not set them before the choice.',
          evidence: [cookieText(cookies)],
        });
      }
    } else if (banner.reject) limits.push('The reject button could not be used, so what happens after a refusal was not checked.');
    if (banner.accept && !banner.reject) {
      add({
        id: 'no-reject', area: 'consent', severity: 'warning',
        title: 'The cookie banner has no reject button',
        what: `Visitors can click "${banner.accept.text}", but there is no equally easy way to refuse on the first screen.`,
        impact: 'EU and UK regulators expect refusing to be as easy as accepting.',
        fix: 'Turn on the "Reject all" button in the settings of your cookie banner.',
        evidence: [banner.cmp ? `Banner: ${banner.cmp}` : 'Banner made for this site or by an unknown tool'],
      });
      limits.push('Without a reject button, what happens after a refusal could not be checked.');
    }
    // Google still told "denied" on pages opened after accepting.
    const stuck: string[] = [];
    for (const v of visits) {
      const at = v.roles.indexOf('accept');
      if (at < 0 || !v.run.steps[at]?.ok) continue;
      for (const d of ['ga4', 'gads'] as const) {
        const later = v.run.hits.filter((h) => h.destination === d && h.stepIndex > at && h.consentSignal);
        const state = (h: Hit) => (d === 'ga4' ? h.consentSignal!.analyticsStorage : h.consentSignal!.adStorage);
        if (later.length && later.every((h) => state(h) === 'denied')) stuck.push(`${VENDOR_NAME[d]} still receives "denied" (gcs=${later[0].consentSignal!.raw}) on the pages after accepting (${v.label})`);
      }
    }
    if (stuck.length) {
      add({
        id: 'consent-not-updated', area: 'consent', severity: 'error',
        title: 'Google is never told that visitors accepted',
        what: 'Visitors click accept, but Google tags keep reporting that they refused.',
        impact: 'Google Analytics and Google Ads record these visitors only as estimates, so users, sources and conversions are missing from reports.',
        fix: 'Connect your cookie banner to Google Consent Mode so that accepting sends a consent "update", also on the following pages.',
        evidence: mergeDevices(stuck),
      });
    }
    const without = visits.filter((v) => !v.roles.includes('accept') && v.reached.has('home'));
    if (banner.accept && without.length && without.length < visits.length) {
      add({
        id: 'banner-device', area: 'consent', severity: 'warning',
        title: `The cookie banner was not shown on the ${list(without.map((v) => v.label))}`,
        what: 'The banner appears on one device but not on the other.',
        impact: 'Visitors there are not asked, and tags that wait for an answer never run.',
        fix: 'Open the site in a private window on that device and check the banner\'s display rules.',
        evidence: without.map((v) => `No banner within a few seconds (${v.label})`),
      });
    }
  } else if (homeOffences.length || homeCookies.length) {
    const sent = uniq([...consentTools, ...homeCookies.map((c) => cookieOwner(c) ?? 'tracking')]);
    add({
      id: 'no-banner', area: 'consent', severity: 'warning',
      title: 'Visitors are tracked without a cookie banner',
      what: `No cookie banner was found, and ${some(sent)} ${sent.length > 1 ? 'run' : 'runs'} right away.`,
      impact: 'If you have visitors from the EU, the UK or other places that require consent, they must be asked first. If the banner is only shown there, this is fine: the audit saw the site from where it ran.',
      fix: 'Show a cookie banner to visitors from those places, connected to Google Consent Mode.',
      evidence: [...mergeDevices(homeOffences.map((o) => o.text)), ...(homeCookies.length ? [cookieText(homeCookies)] : [])],
    });
  }

  // ---------- Which tools are alive ----------
  const everyHit = [...all.flatMap((v) => v.run.hits), ...(crawl?.result.pages.flatMap((p) => p.hits) ?? [])];
  const active = SHOP_VENDORS.filter((v) => everyHit.some((h) => h.destination === v));
  const loaders = crawl?.result.pages.flatMap((p) => p.loaders) ?? [];
  const accepted = !banner?.accept || visits.some((v) => v.roles.includes('accept') && v.reached.has('accept'));
  const otherTrackers = all.some((v) => v.run.trackers?.length);
  if (!everyHit.some(isVendor)) {
    const loaded = uniq(loaders.map((l) => `${LOADER_NAME[l.kind]}${l.id ? ` ${l.id}` : ''}`));
    if (loaded.length && accepted) {
      add({
        id: 'silent', area: 'pages', severity: 'error',
        title: 'Tracking is installed but sends nothing',
        what: `The site loads ${list(loaded)}, but no visit, page view or event was sent to GA4, Google Ads, Meta or TikTok${banner?.accept ? ', even after accepting cookies' : ''}.`,
        impact: 'Your reports and ad platforms receive no data from this site.',
        fix: 'Check that the container is published with a working Google tag, and that its triggers and consent settings let it run.',
        evidence: loaded,
      });
    } else if (!loaded.length && !otherTrackers) {
      const ownStats = homeCookies.some((c) => cookieOwner(c) === 'Shopify analytics');
      add({
        id: 'no-tracking', area: 'pages', severity: 'warning',
        title: ownStats ? 'Only Shopify\'s own statistics are active' : 'No analytics or ad tracking was found',
        what: `No ${ownStats ? 'other' : 'known'} analytics or advertising tool runs on the pages that were checked.`,
        impact: 'You cannot see where visitors come from or which ads lead to sales.',
        fix: 'If you want these numbers, install Google Analytics 4, for example through Google Tag Manager.',
        evidence: [`${crawl?.result.pages.length ?? visits[0]?.run.steps.length ?? 0} page(s) checked`],
      });
    }
  } else if (accepted) {
    const dead = uniq(loaders.filter((l) => l.id && ((l.kind === 'gtag' && l.id.startsWith('G-') && !active.includes('ga4')) || (l.kind === 'meta' && !active.includes('meta')) || (l.kind === 'tiktok' && !active.includes('tiktok'))))
      .map((l) => `${LOADER_NAME[l.kind]} ${l.id}`));
    if (dead.length) {
      add({
        id: 'silent-tool', area: 'pages', severity: 'warning',
        title: `${list(dead)} ${dead.length > 1 ? 'load' : 'loads'} but sent nothing during the audit`,
        what: 'The code of this tool is on the site, but it sent no page view and no shop event on any page that was checked.',
        impact: 'Unless it is set up to report purchases only, which the audit cannot see, it has no data from this site and its audiences never fill.',
        fix: 'Check the id, and that the tag starts and sends a page view after consent. If the tool is no longer used, remove it.',
        evidence: dead,
      });
    }
  }

  // ---------- Tools the site itself blocks ----------
  const blocked = input.policyBlocked ?? [];
  if (blocked.length) {
    const names = uniq(blocked.map((b) => b.tool));
    add({
      id: 'policy-blocks', area: 'pages', severity: 'warning',
      title: `Your site's own security rules block ${some(names)}`,
      what: `The code of ${list(names)} runs, but the browser refuses to load or send its data, because the site's Content-Security-Policy does not list the server.`,
      impact: 'What it wanted to send there never arrives, and nobody gets an error message.',
      fix: 'If you want this tool, ask your developer to add the servers below to the Content-Security-Policy (script-src, img-src, connect-src). If not, remove its code.',
      evidence: uniq(blocked.map((b) => `${b.tool}: ${b.host} is blocked`)),
    });
  }

  // ---------- Shop events ----------
  const matrix = buildMatrix(visits, active);
  const shopStages = STAGES.filter((s) => s.stage !== 'page');
  const cellsOf = (vendor: ShopVendor, stage: FunnelStage) => matrix.filter((c) => c.vendor === vendor && c.stage === stage);
  const shopChecked = input.isShop && matrix.some((c) => c.stage !== 'page' && c.count !== null);
  const pushes = (stage: FunnelStage) => visits.some((v) => v.run.hits.some((h) => h.destination === 'datalayer' && (h.event === EVENTS.ga4[stage] || (h.event === 'gtag.event' && h.params.event_name === EVENTS.ga4[stage]))));
  if (shopChecked) {
    for (const vendor of active) {
      const seen = shopStages.filter((s) => cellsOf(vendor, s.stage).some((c) => (c.count ?? 0) > 0));
      const name = VENDOR_NAME[vendor];
      const checked = shopStages.filter((s) => cellsOf(vendor, s.stage).some((c) => c.count !== null));
      if (!seen.length) {
        const pushed = vendor === 'ga4' ? checked.filter((s) => pushes(s.stage)) : [];
        add({
          id: `shop-none-${vendor}`, area: 'shop', severity: pushed.length ? 'error' : 'warning',
          title: `${name} does not know about products, carts or checkouts`,
          what: pushed.length
            ? `The shop announces ${list(pushed.map((s) => EVENTS.ga4[s.stage]))} in its data layer, but nothing passes it on to GA4.`
            : `${name} receives page views, but no shop event when a visitor ${list(checked.map((s) => s.action))}.`,
          impact: vendor === 'ga4'
            ? 'You cannot see which products are viewed, or at which step buyers leave.'
            : `${name} cannot show people the products they looked at, or optimise ads for buyers.`,
          fix: pushed.length
            ? 'In Google Tag Manager, add a GA4 event tag triggered by these data layer events, with "Send ecommerce data" turned on.'
            : vendor === 'ga4' ? 'Turn on ecommerce tracking in your shop\'s Google app or plugin, or add the GA4 ecommerce events in Google Tag Manager.' : `Use the official ${name === 'Meta Pixel' ? 'Meta' : 'TikTok'} app or plugin of your shop platform, or add the standard events in Google Tag Manager.`,
          evidence: checked.map((s) => `No ${EVENTS[vendor][s.stage]} when a visitor ${s.action}`),
        });
        continue;
      }
      for (const s of checked) {
        const cells = cellsOf(vendor, s.stage).filter((c) => c.count !== null);
        const missing = cells.filter((c) => c.count === 0).map((c) => c.device);
        if (!missing.length) continue;
        const partly = missing.length < cells.length;
        const ev = EVENTS[vendor][s.stage];
        const works = seen.filter((x) => x.stage !== s.stage).map((x) => EVENTS[vendor][x.stage]);
        const inLayer = vendor === 'ga4' && pushes(s.stage);
        add({
          id: `shop-missing-${vendor}-${s.stage}`, area: 'shop', severity: 'error',
          title: partly ? `${name} misses "${s.label.toLowerCase()}" on the ${list(missing)}` : `${name} is not told when a visitor ${s.action}`,
          what: partly
            ? `${ev} is sent on the ${list(cells.filter((c) => c.count).map((c) => c.device))}, but not on the ${list(missing)}, where the same step was done.`
            : `${works.length ? `${list(works)} ${works.length > 1 ? 'arrive' : 'arrives'}, but ` : ''}${ev} never does${inLayer ? ', although the shop announces it in its data layer' : ''}.`,
          impact: s.stage === 'checkout' ? 'The step before the sale is invisible: you cannot see how many buyers give up in the checkout, or bring them back with ads.'
            : s.stage === 'add_to_cart' ? 'Cart numbers are too low, and ads cannot reach people who left something in the cart.'
              : 'Product reports and product ads work with incomplete data.',
          fix: partly ? `The ${list(missing)} layout probably has its own button or template. Attach the ${ev} event to it as well.`
            : inLayer ? `In Google Tag Manager, check the trigger of the ${ev} tag: the data layer event exists, but the tag does not run or is not published.`
              : `Add the ${ev} event for this step in Google Tag Manager or in your shop's ${name} app.`,
          evidence: cells.map((c) => `${ev}: ${c.count ? `sent ${c.count === 1 ? 'once' : `${c.count} times`}` : 'not sent'} (${c.device})`),
        });
      }
    }
  }

  // ---------- Data quality ----------
  const dupes = new Map<string, { vendor: string; event: string; stage: FunnelStage; lines: string[]; only?: string }>();
  const problems = new Map<string, { vendor: ShopVendor; severity: Severity; lines: string[] }>();
  const mismatches: { severity: Severity; line: string }[] = [];
  const falseAdds = new Map<ShopVendor, string[]>();
  const problem = (vendor: ShopVendor, severity: Severity, line: string) => {
    const k = `${vendor}|${severity}`;
    const p = problems.get(k) ?? { vendor, severity, lines: [] };
    p.lines.push(line);
    problems.set(k, p);
  };
  const GOTO: Role[] = ['home', 'product', 'cart', 'browse'];
  for (const v of visits) {
    v.run.steps.forEach((s, i) => {
      if (!s.ok) return;
      const hits = v.run.hits.filter((h) => h.stepIndex === i && isVendor(h));
      const groups = new Map<string, Hit[]>();
      for (const h of hits) {
        const stage = stageOf(h);
        if (!stage || (stage === 'page' && !GOTO.includes(v.roles[i]))) continue;
        const what = stage === 'page' ? h.pageUrl : JSON.stringify(h.items ?? h.params.content_ids ?? h.params.contents ?? h.params.content_id ?? '');
        // A page that reloads itself sends one page view per load; the crawl reports the reload.
        const k = [h.destination, h.event.toLowerCase(), h.trackingId ?? '', h.userConsent, what, stage === 'page' ? h.doc ?? 0 : ''].join('|');
        groups.set(k, [...(groups.get(k) ?? []), h]);
      }
      for (const g of groups.values()) {
        const h = g[0];
        // Hits that share an event id are counted once by Meta and TikTok.
        const n = h.destination === 'ga4' ? g.length : new Set(g.map((x, j) => x.eventId ?? `#${j}`)).size;
        if (n < 2) continue;
        const stage = stageOf(h)!;
        // Another account of the same tool got it once: only this copy (often the shop platform's own) is doubled.
        const others = stage === 'page' ? [] : hits.filter((x) => x.destination === h.destination && x.event === h.event && x.trackingId !== h.trackingId);
        const only = h.trackingId && others.length && new Set(others.map((x) => x.trackingId)).size === others.length ? h.trackingId : undefined;
        const k = `${h.destination}|${stage}${only ? `|${only}` : ''}`;
        const d = dupes.get(k) ?? { vendor: only ? `${nameOf(h)} account ${only}` : nameOf(h), event: h.event, stage, lines: [], only };
        d.lines.push(`${h.event} sent ${n} times to ${h.trackingId ?? 'the same account'} at "${s.label}" (${v.label})`);
        dupes.set(k, d);
      }

      const firsts = new Map<ShopVendor, Hit>();
      for (const h of hits) {
        const stage = stageOf(h);
        if (!stage || stage === 'page') continue;
        const vendor = h.destination as ShopVendor;
        const where = `(${v.label})`;
        const { value, currency } = h.params;
        // Nothing is added on the way to the checkout. Only when the real one was seen too: a late one may be that.
        if (stage === 'add_to_cart' && (v.roles[i] === 'cart' || v.roles[i] === 'checkout')
          && v.run.hits.some((x) => x.destination === vendor && stageOf(x) === stage && v.roles[x.stepIndex] === 'add_to_cart')) {
          const empty = [value === 0 || value === '0' ? 'the value 0' : '', !h.items?.length && !String(h.params.content_ids ?? '').replace(/[[\]"\s]/g, '') ? 'no product' : ''].filter(Boolean);
          falseAdds.set(vendor, [...(falseAdds.get(vendor) ?? []), `${h.event} sent again at "${s.label}"${empty.length ? `, with ${list(empty)}` : ''} ${where}`]);
          continue;
        }
        if (!firsts.has(vendor)) firsts.set(vendor, h);
        const badCurrency = currency !== undefined && currency !== '' && !/^[A-Z]{3}$/.test(String(currency));
        const noCurrency = currency === undefined || currency === '';
        const num = typeof value === 'number' ? value : value !== undefined && value !== '' ? Number(value) : NaN;
        if (vendor === 'ga4') {
          // Shop platforms often measure the checkout for themselves too: an incomplete copy there is not the shop's loss.
          const complete = !h.items?.length && hits.find((x) => x.destination === vendor && x.event === h.event && x.trackingId !== h.trackingId && x.items?.length);
          if (complete) problem(vendor, 'warning', `${h.event} to ${h.trackingId} has no product (items), while ${complete.trackingId} receives it complete ${where}`);
          else if (!h.items?.length) problem(vendor, 'error', `${h.event} has no product (items) ${where}`);
          else if (h.items.some((it) => !it.item_id && !it.item_name)) problem(vendor, 'error', `${h.event} has a product without item_id or item_name ${where}`);
          if (value === undefined || value === '') problem(vendor, 'warning', `${h.event} has no value ${where}`);
          else if (typeof value === 'string' && !Number.isNaN(num)) problem(vendor, 'warning', `${h.event} sends its value as text ("${value}") instead of a number, so GA4 may not add it up ${where}`);
          if (value !== undefined && value !== '' && noCurrency) problem(vendor, 'error', `${h.event} has a value but no currency, so GA4 ignores the amount ${where}`);
        } else {
          const hasIds = ['content_ids', 'contents', 'content_id'].some((k) => { const x = h.params[k]; return Array.isArray(x) ? x.length > 0 : x !== undefined && x !== ''; }) || (h.items ?? []).some((it) => it.item_id);
          if (!hasIds && stage !== 'checkout') problem(vendor, 'warning', `${h.event} does not say which product (no content id) ${where}`);
          if (stage !== 'product' && (value === undefined || value === '' || noCurrency)) problem(vendor, 'warning', `${h.event} has no ${value === undefined || value === '' ? 'value' : 'currency'} ${where}`);
        }
        if (badCurrency) problem(vendor, 'error', `${h.event} has the currency "${String(currency)}" instead of a three-letter code such as USD ${where}`);
        if (value !== undefined && value !== '' && Number.isNaN(num)) problem(vendor, 'error', `${h.event} has the value "${String(value)}", which is not a number ${where}`);
        if (num === 0 && (input.price ?? 0) > 0) problem(vendor, 'error', `${h.event} has the value 0, but the product costs ${input.price} ${where}`);
        if (stage === 'product' && input.price && num > 0 && (Math.abs(num / input.price - 100) < 0.5)) problem(vendor, 'error', `${h.event} has the value ${num}, 100 times the price of ${input.price} (cents sent as whole units) ${where}`);
      }
      const pairs = [...firsts.values()];
      for (const stage of ['product', 'add_to_cart', 'checkout'] as FunnelStage[]) {
        const same = pairs.filter((h) => stageOf(h) === stage);
        if (same.length < 2) continue;
        const show = (field: 'value' | 'currency') => same.filter((h) => h.params[field] !== undefined && h.params[field] !== '');
        const cur = show('currency');
        if (new Set(cur.map((h) => String(h.params.currency).toUpperCase())).size > 1) {
          mismatches.push({ severity: 'error', line: `${STAGES.find((x) => x.stage === stage)!.label}: ${cur.map((h) => `${nameOf(h)} says ${String(h.params.currency)}`).join(', ')} (${v.label})` });
        }
        const val = show('value').filter((h) => !Number.isNaN(Number(h.params.value)));
        const nums = val.map((h) => Number(h.params.value));
        if (nums.length > 1 && Math.max(...nums) - Math.min(...nums) > 0.011) {
          mismatches.push({ severity: 'warning', line: `${STAGES.find((x) => x.stage === stage)!.label}: ${val.map((h) => `${nameOf(h)} says ${String(h.params.value)}`).join(', ')} (${v.label})` });
        }
      }
    });
  }
  const crawlDup = (crawl?.audit.findings ?? []).filter((f) => f.rule === 'duplicate_page_view');
  for (const [k, d] of dupes) {
    if (d.stage === 'page') {
      const vendor = k.split('|')[0];
      const covered = crawlDup.some((f) => (vendor === 'ga4' ? /^GA4/ : vendor === 'meta' ? /^Meta/ : /^TikTok/).test(f.message));
      if (covered) continue;
    }
    add({
      id: `duplicate-${k.replaceAll('|', '-')}`, area: 'quality', severity: d.only ? 'warning' : 'error',
      title: `${d.vendor} counts "${STAGES.find((s) => s.stage === d.stage)!.label.toLowerCase()}" more than once`,
      what: `One action by the visitor sends ${d.event} several times with the same content.${d.only ? ' Your other account receives it once, as it should.' : ''}`,
      impact: d.stage === 'page' ? 'Visits look busier than they are, and engagement numbers are wrong.' : 'These numbers are too high, so conversion rates and ad results look better or worse than they are.',
      fix: d.only ? 'Check whose account this is. Shop platforms often measure the checkout for themselves; then it is theirs to fix and your own reports are right.' : 'The event is usually sent by two installations at once, for example a shop app and Google Tag Manager. Keep one.',
      evidence: mergeDevices(d.lines),
    });
  }
  for (const [vendor, lines] of falseAdds) {
    const name = VENDOR_NAME[vendor];
    add({
      id: `false-add-${vendor}`, area: 'quality', severity: 'error',
      title: `${name} counts "add to cart" again when buyers go to the checkout`,
      what: 'The visitor added one product once. On the way from the cart to the checkout the event was sent again, although nothing was added.',
      impact: `Add-to-cart numbers in ${name} are too high${vendor === 'ga4' ? '' : ', and ads learn from events that did not happen'}.`,
      fix: 'Usually the shop saves the cart (a note, a quantity) before the checkout opens, and the tag takes any cart update for an added product. Send the event only when a product is really added.',
      evidence: mergeDevices(uniq(lines)),
    });
  }
  for (const p of problems.values()) {
    const name = VENDOR_NAME[p.vendor];
    add({
      id: `params-${p.vendor}-${p.severity}`, area: 'quality', severity: p.severity,
      title: p.severity === 'error' ? `${name} receives shop events with wrong or missing details` : `${name} shop events could carry more detail`,
      what: 'The events arrive, but some of the information in them is missing or unusable.',
      impact: p.vendor === 'ga4' ? 'Product and revenue reports in GA4 stay empty or show wrong amounts.' : `${name} cannot match events to your product catalogue or value them correctly, which weakens ads.`,
      fix: 'Complete the listed fields in the tag, or in the data layer it reads from.',
      evidence: mergeDevices(uniq(p.lines)),
    });
  }
  if (mismatches.length) {
    const severity: Severity = mismatches.some((m) => m.severity === 'error') ? 'error' : 'warning';
    add({
      id: 'tools-disagree', area: 'quality', severity,
      title: 'Your tools receive different amounts for the same action',
      what: 'For one and the same step, the tools were told different values or currencies.',
      impact: 'Reports will never match, and one of the tools works with the wrong amount.',
      fix: 'Let all tags read the amount and currency from the same place. A difference that equals the tax or shipping means one tool gets the net price.',
      evidence: mergeDevices(mismatches.map((m) => m.line)),
    });
  }
  if (all.some((v) => v.run.trackers?.some((t) => t.key === 'ua'))) {
    add({
      id: 'universal-analytics', area: 'quality', severity: 'warning',
      title: 'An old Universal Analytics tag is still running',
      what: 'The site still sends data to Universal Analytics, which Google shut down.',
      impact: 'The data goes nowhere and only slows the page down.',
      fix: 'Remove the old tag (its id starts with UA-) from the site or from Google Tag Manager.',
      evidence: ['Requests to google-analytics.com/collect'],
    });
  }

  // ---------- All pages (crawl) ----------
  const crawlFindings: AuditFinding[] = [];
  if (crawl) for (const f of crawl.audit.findings) {
    const mapped = mapCrawl(f, new URL(input.origin).hostname);
    if (!mapped) continue;
    crawlFindings.push(mapped);
  }
  // Ten broken links, or one double installation seen on ten kinds of page, are one job and not ten findings.
  for (const same of group(crawlFindings, (f) => f.id).values()) {
    if (same.length === 1) { add(same[0]); continue; }
    add({
      ...same[0], severity: same.some((f) => f.severity === 'error') ? 'error' : 'warning',
      what: `${uniq(same.map((f) => f.what)).slice(0, 3).join(' ')}${same.length > 3 ? ` The same was seen in ${same.length - 3} more places.` : ''}`,
      evidence: uniq(same.flatMap((f) => f.evidence)).slice(0, 12),
    });
  }

  // ---------- What was not checked ----------
  limits.unshift('Purchases were not checked: the audit never places an order. To check them, place a test order yourself with the TagProof browser extension open.');
  if (input.isShop && !input.productFound) limits.push('No product page with a working add-to-cart button was found, so shop events were not checked. Give the audit a product address to check them.');
  for (const [text, vs] of group(visits.filter((v) => v.stopped), (v) => v.stopped!)) limits.push(`${text} (${vs.map((v) => v.label).join(', ')}).`);
  if (input.isShop && input.productFound) {
    const unsure = visits.filter((v) => v.reached.has('add_to_cart') && !v.addConfirmed && !v.stopped);
    if (unsure.length) limits.push(`It could not be confirmed that the product reached the cart (${unsure.map((v) => v.label).join(', ')}).`);
  }
  limits.push('Forms were not filled in, so personal data sent from forms was not checked.');
  limits.push('The site was seen from the place where the audit ran. A cookie banner can behave differently in other countries.');
  const unknown = input.unknown ?? [];
  if (unknown.length) limits.push(`Before any choice, the start page also contacted servers TagProof does not know: ${unknown.slice(0, 8).join(', ')}${unknown.length > 8 ? ` and ${unknown.length - 8} more` : ''}. Whether they track visitors was not judged; ask whoever added them.`);
  if (input.crawlFailed) limits.push('The other pages of the site could not be opened during this audit, so only the visits above were judged. Run the audit again later.');
  const failed = crawl?.result.pages.filter((p) => p.error || [401, 403, 429, 503].includes(p.status ?? 0)).length ?? 0;
  if (failed) limits.push(`${failed} page(s) refused the audit or did not load, and were left out.`);

  findings.sort((a, b) => (a.severity === b.severity ? order(a.area) - order(b.area) : a.severity === 'error' ? -1 : 1));
  const areas = (Object.keys(AREAS) as Area[]).map((area): AreaResult => {
    const own = findings.filter((f) => f.area === area);
    const errors = own.filter((f) => f.severity === 'error').length;
    if (errors) return { area, status: 'fail', note: `${errors} problem${errors > 1 ? 's' : ''}` };
    if (own.length) return { area, status: 'warning', note: `${own.length} thing${own.length > 1 ? 's' : ''} to improve` };
    if (area === 'shop' && !shopChecked) return { area, status: 'skipped', note: !input.isShop ? 'Not an online shop' : !active.length ? 'No tool to check' : 'Not checked' };
    if (area === 'quality' && !active.length) return { area, status: 'skipped', note: 'No events to check' };
    if (area === 'consent' && banner && !tools.some((t) => t.key !== 'gtm') && !homeCookies.length) return { area, status: 'skipped', note: 'Banner found, but no known tracking tool that has to wait for it' };
    if (area === 'consent' && !banner) return { area, status: 'pass', note: 'No banner, and no known tracking tool runs' };
    if (area === 'consent' && refuse.roles.indexOf('reject') < 0) return { area, status: 'pass', note: 'Tags wait for the choice' };
    if (area === 'privacy') return { area, status: 'pass', note: 'No email address in any page address or request' };
    if (area === 'pages' && !crawl) return { area, status: 'skipped', note: 'Not checked' };
    return { area, status: 'pass', note: area === 'consent' ? 'Tags wait for the choice and respect a refusal' : area === 'shop' ? 'All checked steps are tracked' : area === 'pages' ? `Same tracking on ${crawl!.result.pages.length} pages` : 'No problem found' };
  });
  return { findings, areas, matrix, tools, limits };
}

const order = (a: Area) => ['consent', 'privacy', 'shop', 'quality', 'pages'].indexOf(a);

function group<T>(xs: T[], key: (x: T) => string): Map<string, T[]> {
  const m = new Map<string, T[]>();
  for (const x of xs) m.set(key(x), [...(m.get(key(x)) ?? []), x]);
  return m;
}

const CRAWL_TEXT: Record<string, Pick<AuditFinding, 'title' | 'impact' | 'fix'> & { area?: Area; severity?: Severity }> = {
  no_tracking: { title: 'Some pages have no tracking at all', impact: 'Visits and sales that start on these pages are missing from your reports and ad audiences.', fix: 'Add the same tag code to this page template as on the rest of the site.' },
  container_missing: { title: 'Some pages miss your tag container', impact: 'Every tag managed in the container is silent on these pages.', fix: 'Add the container code to this page template.' },
  unexpected_container: { title: 'Some pages load a container the rest of the site does not', impact: 'An old or test container can send its own data that nobody checks.', fix: 'Remove it from the template if it is not needed.' },
  loaded_twice: { title: 'A tag library loads twice', severity: 'warning', impact: 'Tags in it can run twice, which doubles page views and conversions.', fix: 'Keep one copy: often a theme, a plugin and a tag manager each add their own.' },
  page_reloads: { title: 'Some pages load twice, or move visitors on after their tags have run', impact: 'The tags run on both loads, so one visit counts as two page views, and visitors wait longer.', fix: 'Let the server redirect old addresses (301) instead of a script, and remove scripts that reload a page.', area: 'quality' },
  ga4_id_drift: { title: 'Some pages send to another GA4 property', impact: 'Their visits are missing from the reports you look at.', fix: 'Change the measurement id in this template to the one used on the rest of the site.' },
  no_page_view: { title: 'Some pages send no page view to GA4', impact: 'These pages are missing from page and landing page reports.', fix: 'Make the Google tag run on these pages too.' },
  duplicate_page_view: { title: 'Page views are counted more than once', area: 'quality', impact: 'Page views are inflated and engagement numbers are wrong.', fix: 'Two installations are active, for example a theme or plugin and Google Tag Manager. Keep one.' },
  consent_banner_missing: { title: 'Some pages do not show the cookie banner', area: 'consent', impact: 'Visitors who land there are not asked, and tags that wait for an answer never run.', fix: 'Load the cookie banner on every page template.' },
  pii_in_url: { title: 'A page address contains an email address', area: 'privacy', impact: 'Analytics and ad tools receive page addresses, so they receive the email address too. Google and Meta forbid this, and it breaks privacy law.', fix: 'Remove the address from the link; use a code instead.' },
  pii_leak: { title: 'An email address is sent to a tracking tool', area: 'privacy', severity: 'warning', impact: 'If it belongs to a customer, this breaks privacy law and the tool\'s terms.', fix: 'Check whose address it is and remove it from the tag.' },
  http_error: { title: 'Broken pages', impact: 'Visitors and ad clicks that land here are lost.', fix: 'Fix or redirect the address, and remove it from links and the sitemap.' },
};

function mapCrawl(f: CrawlFinding, host: string): AuditFinding | null {
  const t = CRAWL_TEXT[f.rule];
  if (!t) return null; // consent is judged from the visits; JavaScript errors are too common to be a finding here
  if (f.rule === 'http_error' && /HTTP (401|403|429|503)/.test(f.message)) return null;
  if (f.rule === 'pii_leak') {
    // The shop's own contact address in a button or in structured data is not personal data.
    const domain = /\*\*\*@([\w.-]+)/.exec(f.message)?.[1]?.toLowerCase();
    if (domain && (host.endsWith(domain) || domain.endsWith(host.replace(/^www\./, '')))) return null;
  }
  return {
    id: `crawl-${f.rule}`, area: t.area ?? 'pages', severity: t.severity ?? f.severity, title: t.title,
    what: plain(f.message), impact: t.impact, fix: t.fix, evidence: f.pages.slice(0, 8).map(cleanUrl),
  };
}

/** The observation only (first sentence), without crawl jargon; why it matters is said separately. */
const plain = (m: string) => m.replace(/\. [A-Z][\s\S]*$/, '.')
  .replace(/on (\d+) of (\d+) visited page\(s\) of template (\S+)( \(\d+ more not visited\))?/, (_a, n: string, all: string, t: string) => `on pages like ${t} (${n} of ${all} checked)`)
  .replace(/on every page template \(.*?(\d+) pages visited\)/, 'on every kind of page ($1 checked)');

const cleanUrl = (u: string) => u.replace(/[A-Z0-9._%+-]+(?:@|%40)([A-Z0-9.-]+\.[A-Z]{2,})/gi, '***@$1');
