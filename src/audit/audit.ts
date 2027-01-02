/**
 * `tagproof audit <url>`: a full tracking and consent check that needs nothing but the address.
 *
 * 1. Open the start page as a new visitor; find the cookie banner, platform and links.
 * 2. In parallel: refuse cookies and browse on; look for a product that can be bought.
 * 3. Accept cookies and walk to the checkout on a computer and on a phone, while a crawl samples the other pages.
 * 4. Analyse the recorded requests; write findings, and journeys + plan for daily monitoring.
 */
import { auditCrawl } from '../crawl/audit.js';
import { crawl, type CrawlResult } from '../crawl/crawler.js';
import { normalizeUrl } from '../crawl/discover.js';
import type { StepDef } from '../config.js';
import { BrowserPool, Session, type SessionOptions } from '../runner.js';
import { VERSION } from '../scan.js';
import { VENDOR_NAME } from '../vendors.js';
import { findBanner, type Banner } from './consent.js';
import { analyse, buildMatrix, visitName, type VisitData } from './findings.js';
import { compare } from './compare.js';
import { hide, hider, hideStep, hideUrl, privateIn } from '../hide.js';
import { cartLink, facts, scoutProduct, sendTestLead, step, walk, type Visit } from './funnel.js';
import { guardedFetchText, PrivateAddressError, resolvePublic, startGuardProxy, type GuardProxy } from './guard.js';
import { siteProfile, probeButtons } from './actions.js';
import { contactPath } from './leads.js';
import { SHOP_VENDORS } from './events.js';
import { monitorFiles } from './monitor.js';
import { ticket } from './ticket.js';
import { trackerName } from './trackers.js';
import type { Part } from '../types.js';
import type { AuditReport, StepAction, VisitSummary } from './types.js';

export interface AuditOptions {
  sameOrigin?: boolean;
  url: string;
  /** Directory for step screenshots; none are taken without it. */
  outDir?: string;
  /** Devices for the accepting visit (default: a computer and an Android phone). */
  devices?: string[];
  maxPages?: number;
  /** Skip the shop walk. */
  funnel?: boolean;
  /** Selectors and product page, when the automatic search picks the wrong thing. */
  accept?: string;
  reject?: string;
  /** An address on the audited site, or a path. Another site is refused. */
  product?: string;
  /** Allow localhost and private networks (your own staging site). Never set for URLs typed by strangers. */
  allowPrivate?: boolean;
  /** Wait after each step. GA4 sends events in batches up to 5 seconds late. */
  settleMs?: number;
  bannerWaitMs?: number;
  /** Answer vendor libraries locally (offline fixtures). */
  stubLibraries?: boolean;
  headed?: boolean;
  /**
   * Fill in the contact form and send it once, as "TagProof Test". Only for your own site, or with the owner's
   * permission: the message really arrives.
   */
  testLead?: boolean;
  /** An earlier audit of the site: its pages are opened first, and the report says what became of its findings. */
  compareWith?: AuditReport;
  /** Page with the form, when the automatic search picks the wrong one. */
  formPage?: string;
  /** Something is certain already, long before the report is ready. */
  onSeen?: (fact: string) => void;
  /** The parts of the audit, several at a time, and how far each got. */
  onPart?: (part: Part) => void;
  onProgress?: (percent: number, message: string) => void;
}

/** The site could not be audited: the message is for the person who typed the address. */
export class AuditError extends Error {}

/** After this long no new step or page is started: a slow site gets a report about what was seen, not an error. */
const BUDGET_MS = 5 * 60_000;

export const USER_AGENT_SUFFIX = 'TagProof/1.0 (+https://github.com/ChungKiet/tagproof)';

/** Links that change something (log out, add to cart, delete) or lead into private areas are never followed. */
const CRAWL_EXCLUDE = /(log-?out|sign-?out|log-?in|sign-?in|register|add[-_]?to[-_]?(cart|wishlist|compare)|remove|delete|unsubscribe|\/(cart|basket|checkout|account|my-account|customer|wishlist|compare|wp-admin|admin|gio-hang)(\/|$|\?|\.)|[?&](add|action|orderby|sort|filter|sort_by|replytocom)[^=]*=)/i;

/** Path of a product page that a person picked. */
export function productPathOf(given: string, start: URL, asked: string): string {
  const bare = (h: string) => h.toLowerCase().replace(/^www\./, '');
  let u: URL;
  try { u = new URL(/^[a-z][a-z0-9+.-]*:\/\//i.test(given) || given.startsWith('/') ? given : `https://${given}`, start.origin); } catch { throw new AuditError(`"${given}" is not the address of a product page.`); }
  if (!/^https?:$/.test(u.protocol)) throw new AuditError(`"${given}" is not the address of a product page.`);
  if (![bare(start.hostname), bare(asked)].includes(bare(u.hostname))) throw new AuditError(`The product is on ${u.hostname}, but ${start.hostname} is being checked. Choose a product of the same site.`);
  if (u.pathname === '/' && !u.search) throw new AuditError('The product address leads to the start page. Open the product in the shop and copy its address.');
  return u.pathname + u.search;
}

const LABELS: Record<string, string> = { 'desktop-chrome': 'computer', 'desktop-safari': 'computer (Safari)', 'desktop-firefox': 'computer (Firefox)', android: 'phone', iphone: 'iPhone', ipad: 'tablet' };
const actionOf = ({ goto, click, fill, select, consent }: StepDef): StepAction => ({ ...(goto === undefined ? {} : { goto: hideStep(goto) }), click, fill, select, consent });
export const deviceLabel = (d: string) => LABELS[d] ?? d;

/** Accept what people type: "shop.com", "https://shop.com/path". */
export function parseSiteUrl(raw: string): URL {
  const text = raw.trim();
  let u: URL;
  try { u = new URL(/^[a-z][a-z0-9+.-]*:\/\//i.test(text) ? text : `https://${text}`); } catch { throw new AuditError(`"${raw}" is not a web address.`); }
  if (!/^https?:$/.test(u.protocol)) throw new AuditError('Only http and https addresses can be audited.');
  if (u.username || u.password) throw new AuditError('Leave the user name and password out of the address.');
  if (!u.hostname.includes('.') && u.hostname !== 'localhost' && !u.hostname.startsWith('[')) throw new AuditError(`"${raw}" is not a web address.`);
  u.hash = '';
  return u;
}

export function friendly(err: string, host: string): string {
  if (err.startsWith('RUNAWAY ')) return `The page of ${host} ${err.slice(8)}, so it could not be checked.`;
  if (err.startsWith('BOTCHECK ')) return `${host} does not let automated visitors in (HTTP ${err.slice(9)}). If it is your site, allow the user agent "TagProof" in its bot protection and try again.`;
  if (/ERR_TOO_MANY_REDIRECTS/.test(err)) return `${host} sends visitors in circles: its redirects never reach a page.`;
  if (/Download is starting/.test(err)) return `${host} offers a file to download instead of a web page.`;
  if (/ERR_NAME_NOT_RESOLVED|ENOTFOUND|EAI_AGAIN/.test(err)) return `${host} was not found on the internet. Check the spelling.`;
  if (/ERR_CONNECTION_REFUSED|ERR_CONNECTION_RESET|ERR_EMPTY_RESPONSE|ERR_TUNNEL|ERR_PROXY|ERR_CONNECTION_CLOSED/.test(err)) return `${host} did not accept the connection.`;
  if (/Timeout|ERR_TIMED_OUT|ERR_CONNECTION_TIMED_OUT/i.test(err)) return `${host} took too long to answer.`;
  if (/ERR_SSL|ERR_CERT/.test(err)) return `${host} does not open with HTTPS, or its certificate has a problem. If the site has no HTTPS, type the address with http:// in front.`;
  const code = /ERR_[A-Z_]+/.exec(err)?.[0];
  return `${host} could not be opened. Check the address, then try again.${code ? ` (${code})` : ''}`;
}

export async function audit(o: AuditOptions): Promise<{ report: AuditReport; files: { journeys: string; plan: string } | null }> {
  const started = Date.now();
  const progress = (p: number, m: string) => o.onProgress?.(p, hide(m));
  const seen = (fact: string) => o.onSeen?.(hide(fact));
  const names: Record<string, string> = {};
  const part = (id: string, state: Part['state'], note?: string, name?: string) => { names[id] = name ?? names[id]; o.onPart?.({ id, name: names[id], state, ...(note ? { note: hide(note) } : {}) }); };
  let start = parseSiteUrl(o.url);
  const asked = start.hostname;
  const restrictOrigin = o.sameOrigin ? start.origin : undefined;
  let guard: GuardProxy | undefined;
  if (!o.allowPrivate) {
    try { await resolvePublic(start.hostname); } catch (err) {
      if (err instanceof PrivateAddressError) throw new AuditError(err.message);
      throw new AuditError(friendly(String((err as NodeJS.ErrnoException).code ?? err), start.hostname));
    }
    guard = await startGuardProxy();
  }
  const pool = new BrowserPool(o.headed, { proxy: guard?.url, contain: true });
  const open: Session[] = [];
  try {
    const settleMs = o.settleMs ?? 5500;
    const devices = o.devices?.length ? o.devices : ['desktop-chrome', 'android'];
    const session = async (device: string, extra: Partial<SessionOptions> = {}) => {
      const s = await Session.open(pool, device, {
        baseUrl: start.origin, restrictOrigin, blockHits: true, vendorScripts: o.stubLibraries ? 'stub' : 'load', settleMs, clickThroughOverlays: true,
        recordTrackers: true, stranger: true, watch: true, deadline: started + BUDGET_MS, userAgentSuffix: USER_AGENT_SUFFIX, ...extra,
      });
      open.push(s);
      return s;
    };
    const shots = (prefix: string) => (o.outDir ? { dir: o.outDir, prefix } : undefined);
    const pathOf = (u: URL) => u.pathname + u.search;

    // ---- 1. First look, as a new visitor ----
    progress(3, `Opening ${start.hostname}`);
    part('home', 'running', undefined, 'Open the site');
    part('banner', 'waiting', undefined, 'Look for the cookie banner');
    if (o.funnel !== false) part('product', 'waiting', undefined, 'Look for a product');
    devices.forEach((d) => part(`visit-${d}`, 'waiting', undefined, `Visit on a ${deviceLabel(d)}`));
    if (o.maxPages !== 0) part('pages', 'waiting', undefined, 'Open more pages');
    if (o.testLead) part('enquiry', 'waiting', undefined, 'Send one test enquiry');
    part('report', 'waiting', undefined, 'Write the report');
    const first = await session('desktop-chrome');
    let status = 0;
    first.page.on('response', (r) => { if (r.request().isNavigationRequest() && r.frame() === first.page.mainFrame() && (r.status() < 300 || r.status() >= 400)) status = r.status(); });
    const refuse: Visit = { session: first, steps: [], roles: [], reached: new Set(), addConfirmed: false };
    let res = await step(refuse, 'home', { name: 'Open the start page', goto: pathOf(start) }, shots('refuse'));
    if (!restrictOrigin && !res.ok && start.protocol === 'https:' && !/^https:/i.test(o.url.trim()) && /ERR_(CONNECTION|SSL|CERT|TUNNEL|EMPTY)/.test(res.error ?? '')) {
      // Typed without a scheme and there is no HTTPS: try plain HTTP.
      start = new URL(start.href.replace(/^https:/, 'http:'));
      refuse.steps.length = 0; refuse.roles.length = 0;
      first.steps.length = 0; first.hits.length = 0; first.trackers.length = 0;
      res = await step(refuse, 'home', { name: 'Open the start page', goto: start.href }, shots('refuse'));
    }
    if (!res.ok) {
      if (restrictOrigin && /BLOCKED_BY_CLIENT/.test(res.error ?? '')) throw new AuditError('Use the final approved website address. This check cannot follow a redirect to a different site.');
      if (guard?.refused.size) throw new AuditError(`${[...guard.refused][0]} is a private or local address and cannot be audited.`);
      throw new AuditError(friendly(res.error ?? 'unknown error', start.hostname));
    }
    const landed = new URL(first.page.url()).hostname;
    if (guard?.refused.has(landed)) throw new AuditError(`${start.hostname} forwards visitors to ${landed}, a private or local address that cannot be audited.`);
    const home = await facts(first);
    if (first.runaway) throw new AuditError(friendly(`RUNAWAY ${first.runaway}`, start.hostname));
    if (!home || home.challenge || [401, 403, 429, 503].includes(status)) {
      throw new AuditError(`${start.hostname} does not let automated visitors in${status >= 400 ? ` (HTTP ${status})` : ''}. If it is your site, allow the user agent "TagProof" in its bot protection and try again.`);
    }
    if (status >= 400) throw new AuditError(`${start.href} answers with HTTP ${status}. Check the address.`);
    const type = await first.page.evaluate(() => document.contentType).catch(() => 'text/html');
    if (!/html/.test(type)) throw new AuditError(`${start.hostname} did not answer with a web page (${type}). Check the address.`);
    // The site decides its real address (www, https, language folder).
    start = new URL(first.page.url());
    start.hash = '';
    if (!/^https?:$/.test(start.protocol)) throw new AuditError(`${o.url} did not open a web page.`);
    if (/\/password\/?$/.test(start.pathname) && (home.platform === 'Shopify' || await first.page.locator('form[action$="/password"]').count().catch(() => 0))) throw new AuditError('The shop is protected by a password. Remove the password page, or audit it after launch.');
    if (restrictOrigin && start.origin !== restrictOrigin) throw new AuditError('The final storefront address must match the approved address.');
    const movedTo = start.hostname.replace(/^www\./, '') !== asked.replace(/^www\./, '') ? start.hostname : null;
    refuse.steps[0].goto = pathOf(start);
    const chosen = o.product ? productPathOf(o.product.trim(), start, asked) : undefined;

    progress(12, 'Looking for the cookie banner');
    part('home', 'done');
    part('banner', 'running');
    const found = await findBanner(first.page, o.bannerWaitMs ?? 6000);
    const given = (selector: string | undefined, auto: Banner['accept']) => (selector ? { selector, text: auto?.text ?? selector, disabled: false } : auto);
    const accept = given(o.accept, found?.accept ?? null);
    const reject = given(o.reject, found?.reject ?? null);
    const banner: Banner | null = found || accept || reject ? { cmp: found?.cmp ?? null, accept, reject } : null;

    seen(banner ? `Cookie banner: ${banner.cmp ?? 'found'}${banner.accept && !banner.reject ? ', without a visible reject button' : ''}` : 'Cookie banner: none seen');
    const early = [...new Set([...first.hits.filter((h) => h.destination !== 'datalayer').map((h) => VENDOR_NAME[h.destination]), ...first.trackers.map((t) => trackerName(t.key))])];
    if (early.length) seen(`Active on the first page: ${early.slice(0, 6).join(', ')}${early.length > 6 ? ` and ${early.length - 6} more` : ''}`);

    // ---- 2. The other pages, and a product ----
    const sameSite = [...new Set(home.links.map((l) => normalizeUrl(l.href, start.origin)).filter((x): x is string => !!x))]
      .map((x) => pathOf(new URL(x))).filter((p) => p !== pathOf(start) && !CRAWL_EXCLUDE.test(p));
    const fetchText = guard ? (url: string) => guardedFetchText(url, undefined, restrictOrigin) : undefined;
    let crawled: CrawlResult | undefined;
    const maxPages = o.maxPages ?? 15;
    progress(18, banner ? `Cookie banner found${banner.cmp ? ` (${banner.cmp})` : ''}. Looking for products` : 'No cookie banner found. Looking for products');
    let pagesDone = 0;
    part('banner', 'done', banner ? 'Found' : 'None seen');
    if (maxPages > 0) part('pages', 'running');
    const crawling = maxPages < 1 ? Promise.resolve() : crawl({
      url: start.href, restrictOrigin, maxPages, perTemplate: 2, maxDepth: 3, concurrency: 3, settleMs: Math.min(settleMs, 4000), device: 'desktop-chrome',
      consentClick: banner?.accept?.selector, sitemap: true, stubLibraries: o.stubLibraries, proxy: guard?.url, fetchText,
      // The pages of the earlier audit first, so that the same ones are compared.
      first: o.compareWith?.pages.opened?.filter((u) => !u.includes('***')),
      userAgentSuffix: USER_AGENT_SUFFIX, headed: o.headed, exclude: CRAWL_EXCLUDE, recheck: true, contain: true, maxMs: BUDGET_MS / 2,
      onPage: () => { pagesDone++; part('pages', 'running', `${pagesDone} ${pagesDone > 1 ? 'pages' : 'page'}`); progress(30 + Math.round((pagesDone / maxPages) * 55), `Checked ${pagesDone} page${pagesDone > 1 ? 's' : ''}`); },
    }).then((r) => { crawled = r; part('pages', r.cutShort ? 'stopped' : 'done', `${r.pages.length} ${r.pages.length === 1 ? 'page' : 'pages'}`); });
    // A failure is handled where it is awaited, below.
    crawling.catch(() => part('pages', 'stopped', 'The other pages could not be opened'));

    const refusing = (async () => {
      if (!banner?.reject) return;
      part('refuse', 'running', undefined, 'Visit that refuses cookies');
      const clicked = await step(refuse, 'reject', { name: 'Refuse cookies', click: banner.reject.selector, consent: 'denied' }, shots('refuse'));
      if (!clicked.ok) { part('refuse', 'stopped', 'The button to refuse could not be clicked'); return; }
      await step(refuse, 'browse', { name: 'Open the start page again', goto: pathOf(start) }, shots('refuse'));
      if (sameSite[0]) await step(refuse, 'browse', { name: 'Open another page', goto: sameSite[0] }, shots('refuse'));
      part('refuse', 'done');
    })();

    let productPath: string | null = null;
    let price: number | null = null;
    let isShop = false;
    if (o.funnel !== false) {
      part('product', 'running');
      const scout = await session('desktop-chrome', { settleMs: 600 });
      await scout.perform({ goto: pathOf(start), expect: [], expect_none: [] });
      if (banner?.accept) await scout.perform({ click: banner.accept.selector, consent: 'granted', expect: [], expect_none: [] });
      const r = await scoutProduct(scout, home, { product: chosen, sitemap: [] });
      productPath = r.product?.path ?? null;
      price = r.product?.facts.price ?? null;
      isShop = r.shop || !!r.product;
      await scout.close();
      part('product', productPath || !isShop ? 'done' : 'stopped', productPath ? productPath.slice(0, 80) : isShop ? 'No product could be put in the cart' : 'Not an online shop');
      progress(30, productPath ? 'Found a product. Walking to the checkout on each device' : chosen ? 'The product you chose could not be put in the cart' : isShop ? 'No product to add to the cart was found' : 'Not an online shop. Checking pages');
    }

    const formPath = o.formPage ? pathOf(new URL(o.formPage, start.origin)) : contactPath(home.links, pathOf(start));
    seen(productPath ? `Online shop${home.platform ? ` (${home.platform})` : ''}. Product used for the check: ${productPath.slice(0, 80)}` : isShop ? 'Online shop, but no product that can be put in the cart' : `Not an online shop${home.platform ? ` (${home.platform})` : ''}. Checking how visitors get in touch`);

    // ---- 3. Accept cookies and walk to the checkout ----
    const ended = (id: string, v: Visit) => part(id, v.stopped ? 'stopped' : 'done', v.stopped ?? `${v.steps.length} ${v.steps.length === 1 ? 'step' : 'steps'}`);
    const go = async (device: string, i: number, prefix = '') => {
      const s = await session(device), id = `visit-${device}`, again = prefix ? 'Second look. ' : '';
      part(id, 'running', again || undefined);
      const v = await walk(s, { onStep: (name) => part(id, 'running', again + name), leads: isShop ? undefined : { contactPath: formPath, tryEmptyForm: i === 0 }, homePath: pathOf(start), acceptSelector: o.accept, productPath, cartPath: cartLink(home.links), otherPath: sameSite[0], shots: shots(prefix + deviceLabel(device).replace(/\W+/g, '-')) });
      if (!prefix) ended(id, v);
      return v;
    };
    if (o.testLead) part('enquiry', 'running');
    const testing = o.testLead ? session('desktop-chrome').then((s) => sendTestLead(s, { homePath: pathOf(start), formPath: formPath ?? pathOf(start), acceptSelector: o.accept, shots: shots('enquiry') })) : undefined;
    testing?.catch(() => undefined);
    const visits = await Promise.all(devices.map((d, i) => go(d, i)));
    const asData = (v: Visit, label: string): VisitData => ({ label, run: v.session.result(label), roles: v.roles, reached: v.reached, addConfirmed: v.addConfirmed, stopped: v.stopped, leads: v.leads });
    // A step that one device reports and the other does not is looked at twice before anybody is told about it.
    const repeated: string[] = [];
    const gaps = (vs: Visit[]) => {
      const cells = buildMatrix(vs.map((v, i) => asData(v, deviceLabel(devices[i]))), SHOP_VENDORS).filter((c) => c.stage !== 'page');
      return cells.filter((c) => c.count === 0 && cells.some((x) => x.vendor === c.vendor && x.stage === c.stage && x.count));
    };
    const doubtful = [...new Set(gaps(visits).map((c) => c.device))];
    if (doubtful.length && Date.now() - started < BUDGET_MS * 0.6) {
      progress(80, `Looking again at the ${doubtful.join(' and the ')}: a step was not reported there`);
      await Promise.all(doubtful.map(async (label) => {
        const i = devices.findIndex((d) => deviceLabel(d) === label);
        const again = await go(devices[i], i, 'again-').finally(() => ended(`visit-${devices[i]}`, visits[i]));
        if (again.steps.length < visits[i].steps.length || again.stopped) return; // got less far: proves nothing
        repeated.push(label);
        const swapped = visits.map((v, j) => (j === i ? again : v));
        if (gaps(swapped).filter((c) => c.device === label).length < gaps(visits).filter((c) => c.device === label).length) visits[i] = again;
      }));
    }
    // A separate, sealed visit keeps exploratory clicks out of the normal journeys.
    const byDevice = visits.map((v, i) => (v.buttons ?? []).map(b => ({ ...b, device: deviceLabel(devices[i]) })));
    const buttons = byDevice.flat();
    const buttonHits = (await Promise.all(visits.map(async (v, i) => {
      const found = byDevice[i];
      if (!found.length || Date.now() - started > BUDGET_MS * 0.8 || (banner && !v.reached.has('accept'))) return [];
      part('buttons-' + i, 'running', undefined, 'Check buttons on a ' + deviceLabel(devices[i]));
      const isolated = await session(devices[i], { clickThroughOverlays: false, blockServiceWorkers: true }).catch(() => null);
      if (!isolated) { part('buttons-' + i, 'stopped'); return []; }
      const hits = await probeButtons(isolated, found, pathOf(start), accept?.selector, Math.min(settleMs, 5500));
      part('buttons-' + i, found.every(b => b.status === 'untested') ? 'stopped' : 'done');
      return hits;
    }))).flat();
    const lead = await testing;
    if (lead) part('enquiry', lead.stopped ? 'stopped' : 'done', lead.stopped);
    await refusing;
    await crawling.catch(() => undefined);

    // ---- 4. Findings ----
    progress(92, 'Writing the report');
    part('report', 'running');
    const visitData = visits.map((v, i) => asData(v, deviceLabel(devices[i])));
    const leadData = lead && asData(lead, 'computer');
    const refuseData = asData(refuse, 'computer');
    const crawlInput = crawled ? { result: crawled, audit: auditCrawl(crawled, { consentRequired: !!banner?.accept }) } : undefined;
    const a = analyse({ buttonHits, buttons, origin: start.origin, banner, visits: visitData, refuse: refuseData, lead: leadData, repeated, crawl: crawlInput, isShop, productFound: !!productPath, chosenProduct: chosen, price, policyBlocked: ([[refuse, refuseData], ...visits.map((v, i) => [v, visitData[i]]), ...(lead ? [[lead, leadData]] : [])] as [Visit, VisitData][]).flatMap(([v, visit]) => v.session.policyBlocked.map((b) => ({ ...b, visit }))), crawlFailed: maxPages > 0 && !crawled?.pages.some((p) => !p.error),
      unknown: [...new Set(refuse.session.unknown.filter((x) => refuse.roles[x.stepIndex] === 'home').map((x) => x.host))].sort() });
    if (crawled?.cutShort) a.limits.push(crawled.pages.some((p) => /bot check/.test(p.error ?? '')) ? 'The site started to ask for a bot check, so the audit stopped opening more of its pages.' : `The site answers slowly, so only ${crawled.pages.length} of its pages were opened.`);
    if (movedTo) a.limits.unshift(`${asked} forwards visitors to ${movedTo}, so ${movedTo} was checked.`);
    const files = monitorFiles({
      origin: start.origin, title: home.title, settleMs, hasBanner: !!banner?.accept,
      visits: visits.map((v, i) => ({ ...visitData[i], steps: v.steps, device: devices[i] })),
      refuse: { ...refuseData, steps: refuse.steps, device: 'desktop-chrome' },
    });
    const summary = (v: VisitData, name: string, steps?: StepDef[]): VisitSummary => ({
      name, device: v.label, stopped: v.stopped,
      steps: v.run.steps.map((s, i) => ({
        name: s.label, role: v.roles[i], ...(steps?.[i] ? { action: actionOf(steps[i]) } : {}), ok: s.ok, error: s.error && hide(s.error), url: hideUrl(s.url), screenshot: s.screenshot,
        hits: v.run.hits.filter((h) => h.stepIndex === i && h.destination !== 'datalayer').map((h) => ({ destination: h.destination, event: h.event, ...(h.consentSignal ? { consent: h.consentSignal.raw } : {}) })),
        trackers: [...new Set((v.run.trackers ?? []).filter((t) => t.stepIndex === i).map((t) => t.key))],
      })),
    });
    const errors = a.findings.filter((f) => f.severity === 'error').length;
    const raw: AuditReport = {
      tool: { name: 'tagproof', version: VERSION },
      url: start.href, origin: start.origin, title: home.title, startedAt: new Date(started).toISOString(), durationMs: Date.now() - started,
      platform: home.platform, isShop, profile: siteProfile(isShop, buttons, a.leads), product: productPath ? { path: productPath, chosen: !!chosen } : null,
      banner: { found: !!banner, cmp: banner?.cmp ?? null, accept: banner?.accept?.selector ?? null, reject: banner?.reject?.selector ?? null, acceptText: banner?.accept?.text ?? null, rejectText: banner?.reject?.text ?? null },
      tools: a.tools, findings: a.findings, areas: a.areas, matrix: a.matrix, leads: a.leads, devices: visitData.map((v) => v.label),
      visits: [...visitData.map((v, i) => summary(v, visitName({ banner }, 'walk'), visits[i].steps)), summary(refuseData, visitName({ banner }, 'refuse'), refuse.steps), ...(leadData ? [summary(leadData, visitName({ banner }, 'lead'))] : [])],
      pages: { visited: crawled?.pages.length ?? 0, templates: crawlInput?.audit.templates.length ?? 0, skipped: Object.values(crawled?.skipped ?? {}).reduce((n, x) => n + x, 0), opened: (crawled?.pages ?? []).filter((p) => !p.error).map((p) => hideUrl(p.url)), ...(crawled?.gone ? { gone: crawled.gone.map(hideUrl) } : {}) },
      limits: a.limits,
      summary: { errors, warnings: a.findings.length - errors, checks: a.findings.filter((f) => f.certainty === 'check').length, complete: a.complete, passed: errors === 0 && a.complete, next: a.next, notChecked: a.notChecked },
    };
    // Selectors and the paths of steps are needed as they are, to repeat the visits; `actionOf` hid what is private in them.
    const safe = hider([...privateIn(start.href), ...open.flatMap((s) => [...s.secrets])]);
    const report: AuditReport = {
      ...safe(raw), product: raw.product && { ...raw.product, path: hideStep(raw.product.path) }, banner: raw.banner,
      visits: raw.visits.map((v) => ({ ...safe(v), steps: v.steps.map((s) => ({ ...safe(s), ...(s.action ? { action: s.action } : {}) })) })),
    };
    for (const f of report.findings) f.ticket = ticket(f, report);
    if (o.compareWith) report.compared = compare(o.compareWith, report);
    progress(100, 'Done');
    return { report, files };
  } finally {
    await Promise.all(open.map((s) => s.close()));
    await pool.close();
    await guard?.close();
  }
}

