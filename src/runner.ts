import { devices as pwDevices, firefox, webkit, type Browser, type BrowserContext, type BrowserContextOptions, type BrowserType, type Page, type Request, type Route } from 'playwright';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import { restrictNavigation, isBotCheck, launchChromium, launchOptions, moveMouse, onDocument, tagClock, watchPage, type LaunchSettings, type Watch, type WatchLimits } from './browser.js';
import { cookieOwner, trackerOf, unknownReceiver } from './audit/trackers.js';
import type { JourneyDef, JourneyFile, Plan, PlanEventDef, StepDef } from './config.js';
import { isPlanned, stepLabel, valueChecks } from './config.js';
import { isVendorScript, loaderOf } from './crawl/loaders.js';
import { hider, isSecretCookie } from './hide.js';
import { isOrderEvent, standsForOrder } from './orders.js';
import { takePicture } from './picture.js';
import { closingHook, holdNextPage, type ClosingRequest, type Leaving } from './leaving.js';
import { isTrackingUrl, parseRequest, vendorOf } from './parsers/index.js';
import type { ConsentState, Destination, Hit, ParamValue, Part, RunResult, StepResult, TimelineEntry, TrackedItem, TrackerHit } from './types.js';
import { parseMoney, safeDecode } from './util.js';
import { VENDOR_NAME } from './vendors.js';

/**
 * Calls back when the page itself (not an iframe) switches to a new document. That moment is the only right border:
 * the old document keeps sending while the next one is being fetched, and a message from the new document can come
 * after its first requests. A change of address without a new document (single-page apps) does not count.
 */
export function onNewDocument(page: Page, cb: () => void): void {
  let fetching = false;
  page.on('request', (r) => { try { if (r.isNavigationRequest() && r.frame() === page.mainFrame()) fetching = true; } catch { /* no frame yet */ } });
  page.on('framenavigated', (f) => { if (fetching && f === page.mainFrame()) { fetching = false; cb(); } });
}

type BrowserName = 'chromium' | 'webkit' | 'firefox';

interface DeviceProfile {
  browser: BrowserName;
  options: BrowserContextOptions;
}

/** Short names for the profiles most tracking bugs show up on. Any Playwright device name also works. */
const ALIASES: Record<string, () => DeviceProfile> = {
  'desktop-chrome': () => ({ browser: 'chromium', options: { ...pwDevices['Desktop Chrome'], viewport: { width: 1366, height: 768 } } }),
  'desktop-safari': () => ({ browser: 'webkit', options: { ...pwDevices['Desktop Safari'], viewport: { width: 1440, height: 900 } } }),
  'desktop-firefox': () => ({ browser: 'firefox', options: { ...pwDevices['Desktop Firefox'], viewport: { width: 1366, height: 768 } } }),
  iphone: () => ({ browser: 'webkit', options: pwDevices['iPhone 13'] }),
  android: () => ({ browser: 'chromium', options: pwDevices['Pixel 7'] }),
  ipad: () => ({ browser: 'webkit', options: pwDevices['iPad (gen 7)'] }),
};

export function resolveDevice(name: string): DeviceProfile {
  const alias = ALIASES[name];
  if (alias) return alias();
  const d = pwDevices[name];
  if (!d) {
    throw new Error(`Unknown device "${name}". Use one of: ${Object.keys(ALIASES).join(', ')}, or a Playwright device name such as "iPhone 15 Pro".`);
  }
  const { defaultBrowserType, ...options } = d;
  return { browser: defaultBrowserType, options };
}

/** Injected before any page script: reports every dataLayer.push, even if the page replaces window.dataLayer. */
export const DATALAYER_HOOK = `(() => {
  if (window.__tagproofHooked) return;
  window.__tagproofHooked = true;
  // A copy of what was pushed, taken at that moment. An object used in several places or pushes is copied each time;
  // only one that contains itself is cut. The budget keeps a huge object from slowing down the page.
  const copy = (value, path, budget) => {
    if (value === null || typeof value !== 'object') return typeof value === 'function' ? '[function]' : value;
    if (path.includes(value)) return '[circular]';
    if (path.length > 6) return '[too deep]';
    if (budget.left-- <= 0) return '[too large]';
    if (typeof Element !== 'undefined' && value instanceof Element) return '[element ' + value.tagName.toLowerCase() + ']';
    const inside = path.concat([value]);
    if (Array.isArray(value)) return value.map((v) => copy(v, inside, budget));
    const out = {};
    for (const k of Object.keys(value)) out[k] = copy(value[k], inside, budget);
    return out;
  };
  const report = (entry) => {
    try {
      const budget = { left: 5000 };
      const isArgs = Object.prototype.toString.call(entry) === '[object Arguments]';
      const payload = isArgs ? { __gtag: Array.from(entry).map((v) => copy(v, [], budget)) } : copy(entry, [], budget);
      window.__tagproofDL(payload);
    } catch (e) { /* never break the page */ }
  };
  const wrap = (arr) => {
    if (!Array.isArray(arr) || arr.__tagproof) return arr;
    for (const entry of arr) report(entry);
    const original = arr.push;
    Object.defineProperty(arr, '__tagproof', { value: true });
    arr.push = function (...args) { for (const a of args) report(a); return original.apply(this, args); };
    return arr;
  };
  let current = wrap([]);
  Object.defineProperty(window, 'dataLayer', {
    configurable: true,
    get() { return current; },
    set(v) { current = wrap(v); },
  });
  // Page lifecycle of the main frame, in order with the pushes (GTM's gtm.js / gtm.dom / gtm.load moments).
  if (window === window.top) {
    const life = (kind) => { try { window.__tagproofDL({ __tagproof_lifecycle: kind, url: location.href, referrer: document.referrer }); } catch (e) {} };
    life('page');
    document.addEventListener('DOMContentLoaded', () => life('dom'));
    window.addEventListener('load', () => life('load'));
  }
})();`;

function flatten(obj: Record<string, unknown>, prefix = '', out: Record<string, ParamValue> = {}, depth = 0): Record<string, ParamValue> {
  for (const [k, v] of Object.entries(obj)) {
    const key = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === 'object' && !Array.isArray(v) && depth < 3) flatten(v as Record<string, unknown>, key, out, depth + 1);
    else out[key] = v as ParamValue;
  }
  return out;
}

export function dataLayerToHit(entry: unknown): Pick<Hit, 'event' | 'params' | 'items'> | null {
  if (!entry || typeof entry !== 'object') return null;
  const e = entry as Record<string, unknown>;
  if (Array.isArray(e.__gtag)) {
    const [command, name, params] = e.__gtag as unknown[];
    // gtag('event', ...) is a command to the Google tag, not a dataLayer event the site pushed for GTM:
    // keep it apart so a plan's dataLayer "purchase" only matches { event: 'purchase' } pushes.
    if (command === 'event' && typeof name === 'string') {
      const p = params && typeof params === 'object' ? (params as Record<string, unknown>) : {};
      const items = Array.isArray(p.items) ? (p.items as TrackedItem[]) : undefined;
      return { event: 'gtag.event', params: flatten({ event_name: name, ...p }), items };
    }
    return { event: `gtag.${String(command)}`, params: flatten({ args: (e.__gtag as unknown[]).slice(1) }) };
  }
  const { event, ...rest } = e;
  const ecommerce = rest.ecommerce as Record<string, unknown> | undefined;
  const items = ecommerce && Array.isArray(ecommerce.items) ? (ecommerce.items as TrackedItem[]) : undefined;
  return { event: typeof event === 'string' ? event : '(message)', params: flatten(rest), items };
}

interface AwaitedEvents { events: { destination: Destination; event: string; tracking_id?: string; min: number }[]; forMs: number; repeats: boolean }

export interface RunOptions {
  headed?: boolean;
  outDir?: string;
  /** Which event each plan id stands for: lets a step wait for an expected event that comes late. */
  plan?: Plan;
  onStep?: (journey: string, device: string, step: StepResult) => void;
  onPart?: (part: Part) => void;
  /** End a visit whose page runs away. */
  watch?: boolean | Partial<WatchLimits>;
  /** Hosts the network guard turned down. */
  refused?: ReadonlySet<string>;
}

export class BrowserPool {
  private browsers = new Map<BrowserName, Promise<Browser>>();
  constructor(private headed = false, private launch: LaunchSettings = {}) {}

  get(name: BrowserName): Promise<Browser> {
    let b = this.browsers.get(name);
    if (!b) {
      if (name === 'chromium') b = launchChromium(this.headed, this.launch);
      else {
        const type: BrowserType = name === 'webkit' ? webkit : firefox;
        b = type.launch({ ...launchOptions(this.headed, this.launch), args: [] });
      }
      this.browsers.set(name, b);
    }
    return b;
  }

  async close(): Promise<void> {
    await Promise.all([...this.browsers.values()].map(async (b) => (await b).close().catch(() => undefined)));
    this.browsers.clear();
  }
}

export interface SessionOptions {
  blockServiceWorkers?: boolean;
  restrictOrigin?: string;
  baseUrl: string;
  /** Answer tracking hits locally (true) or let them reach the vendors. */
  blockHits: boolean;
  /** Fetch gtm.js, fbevents.js... from the vendors, or answer them with an empty file. */
  vendorScripts: 'load' | 'stub';
  settleMs: number;
  clickThroughOverlays?: boolean;
  /** Also record (and block) hits of other marketing tools, and tracking cookies per step. */
  recordTrackers?: boolean;
  /** The visit places one order: nothing that could send it a second time is done. */
  placesOrder?: boolean;
  /** Appended to the browser's user agent, so site owners can recognise and allow the traffic. */
  userAgentSuffix?: string;
  /** Nobody has looked at this site before: a refusal (403, 429, 503) is an answer to us, not to a visitor. */
  stranger?: boolean;
  /** Hosts the network guard turned down: a step that leads to one has failed, also when the browser shows an empty page. */
  refused?: ReadonlySet<string>;
  /** End the visit when the page runs away (never stops, floods windows or requests, eats memory). */
  watch?: boolean | Partial<WatchLimits>;
  /** Moment (ms since 1970) after which no further step is started. */
  deadline?: number;
}

/**
 * One visitor in one browser: opens pages, performs journey steps and records everything the page sends,
 * each hit with the step it happened in and the consent choice at that moment.
 */
export class Session {
  readonly hits: Hit[] = [];
  readonly steps: StepResult[] = [];
  readonly timeline: TimelineEntry[] = [];
  readonly trackers: TrackerHit[] = [];
  readonly sensitiveValues: string[] = [];
  /** Values of cookies that stand for this visitor: never shown. */
  readonly secrets = new Set<string>();
  private readonly hide = hider();
  readonly started = Date.now();
  page!: Page;
  consent: ConsentState = 'unknown';
  private stepIndex = 0;
  private doc = 0;
  /** Servers that received something like a tracking request, but whose tool is unknown. */
  readonly unknown: { host: string; stepIndex: number }[] = [];
  /** Tracking requests the browser refused to send because of the site's own Content-Security-Policy. */
  readonly policyBlocked: { tool: string; host: string; stepIndex: number }[] = [];
  private counter = 0;
  /** HTTP status of the bot check or refusal shown instead of the page, or 0. */
  private turnedAway = 0;
  /** Host of the last page that the visit was on its way to. */
  private headedTo = '';
  private watching?: Watch;
  private context!: BrowserContext;
  private clock!: ReturnType<typeof tagClock>;
  private leaving!: Leaving;
  /** Step whose events are still in the queue while the page that a later step opened is held back. */
  private queuedFrom?: number;
  /** The running step opens a page itself (goto, reload) instead of clicking something on the open one. */
  private opening = false;
  /** The open page is the answer to a sent form. */
  private answersForm = false;
  private browserName: BrowserName = 'chromium';

  private constructor(readonly device: string, private o: SessionOptions) {}

  static async open(pool: BrowserPool, device: string, o: SessionOptions): Promise<Session> {
    const s = new Session(device, o);
    const profile = resolveDevice(device);
    s.browserName = profile.browser;
    const browser = await pool.get(profile.browser);
    const ua = o.userAgentSuffix && profile.options.userAgent ? { userAgent: `${profile.options.userAgent} ${o.userAgentSuffix}` } : {};
    s.context = await browser.newContext({ ...profile.options, ...ua, ignoreHTTPSErrors: !o.restrictOrigin, ...(o.restrictOrigin || o.blockServiceWorkers ? { serviceWorkers: 'block' as const } : {}) });
    try { await s.capture(); } catch (err) { await s.context.close(); throw err; }
    return s;
  }

  private push(partial: Omit<Hit, 'id' | 'stepIndex' | 'userConsent' | 'timestamp'>): Hit {
    const hit: Hit = { ...partial, id: `h${++this.counter}`, stepIndex: this.queuedFrom ?? this.stepIndex, userConsent: this.consent, timestamp: Date.now(), doc: this.doc };
    if (this.watching?.reason) return hit; // the visit is over; what still arrives would only fill the memory
    this.hits.push(hit);
    this.watching?.hit(hit.request.url.length + (hit.request.body?.length ?? 0));
    return hit;
  }

  private record(request: Hit['request'], frameUrl: string): Hit[] {
    return parseRequest(request.url, request.body).map((ev) => this.push({ ...ev, request, pageUrl: ev.pageUrl ?? frameUrl }));
  }

  /** What the page that just closed sent at the end. It belongs to the click that left it, or to the step before a goto. */
  private takeClosing(r: ClosingRequest, stepIndex: number, unread: Set<Destination>): void {
    const url = new URL(r.url);
    const tool = trackerOf(url);
    if (tool && this.o.recordTrackers && !tool.silent && !tool.refused?.(r.url, r.body ?? '')) this.trackers.push({ key: tool.key, url: r.url, stepIndex, userConsent: this.consent });
    const vendor = vendorOf(r.url);
    if (!vendor) return;
    if (r.unread) { unread.add(vendor); return; }
    const from = this.hits.length;
    for (const hit of this.record({ url: r.url, method: r.method, body: r.body }, r.page)) Object.assign(hit, { stepIndex, timestamp: r.at, doc: this.doc - 1 });
    // GA4 measures by itself how long a page was open. Every page sends that, and it says nothing about the setup.
    this.hits.splice(from, Infinity, ...this.hits.slice(from).filter((h) => !(h.destination === 'ga4' && h.event === 'user_engagement' && !h.explicit)));
  }

  private async capture(): Promise<void> {
    const { context, o } = this;
    // Playwright tries the last matching route first, so the vendors that are parsed are registered last.
    if (o.recordTrackers) {
      await context.route((u) => !!trackerOf(u), async (route) => {
        const url = route.request().url();
        const t = trackerOf(new URL(url));
        if (t && !t.silent && !t.refused?.(url, route.request().postData() ?? '')) this.trackers.push({ key: t.key, url, stepIndex: this.stepIndex, userConsent: this.consent });
        if (o.blockHits) await route.fulfill({ status: 204, body: '' });
        else await route.continue();
      });
    }
    await context.route((url) => isTrackingUrl(url), async (route) => {
      const req = route.request();
      const body = req.postData();
      let frameUrl = '';
      try { frameUrl = req.frame().url(); } catch { /* service worker or detached frame */ }
      this.record({ url: req.url(), method: req.method(), body: body ?? undefined }, frameUrl);
      if (o.blockHits) await route.fulfill({ status: 204, body: '' });
      else await route.continue();
    });
    if (o.vendorScripts === 'stub') {
      await context.route((u) => isVendorScript(u.toString()), (route) =>
        route.fulfill({ status: 200, contentType: 'text/javascript', body: '/* answered locally by tagproof */' }));
    }
    await context.exposeBinding('__tagproofDL', (source, entry: unknown) => {
      const { stepIndex, consent } = this;
      const life = entry && typeof entry === 'object' ? (entry as Record<string, unknown>).__tagproof_lifecycle : undefined;
      if (life === 'page' || life === 'dom' || life === 'load') {
        const e = entry as { url?: string; referrer?: string };
        this.timeline.push({ kind: life, url: e.url ?? source.frame.url(), referrer: e.referrer || undefined, stepIndex, consent });
        return;
      }
      const parsed = dataLayerToHit(entry);
      if (!parsed) return;
      this.leaving.active();
      const hit = this.push({
        destination: 'datalayer',
        ...parsed,
        request: { url: 'dataLayer.push', method: 'JS', body: JSON.stringify(entry) },
        pageUrl: source.frame.url(),
      });
      if (source.frame === source.page?.mainFrame()) this.timeline.push({ kind: 'push', hitId: hit.id, stepIndex, consent });
    });
    // Registered last, so it sees a page change first.
    this.leaving = await holdNextPage(context, () => this.page, (holding) => { this.queuedFrom = holding && this.opening ? Math.max(0, this.stepIndex - 1) : undefined; });
    await context.addInitScript(closingHook({ allTools: !!o.recordTrackers, block: o.blockHits, record: true }));
    await context.addInitScript(DATALAYER_HOOK);
    this.clock = tagClock(context);
    this.page = await context.newPage();
    if (o.restrictOrigin) await restrictNavigation(this.page, o.restrictOrigin);
    if (o.watch) this.watching = watchPage(context, this.page, o.watch === true ? {} : o.watch);
    onNewDocument(this.page, () => { this.doc++; });
    this.page.on('request', (r) => { try { if (r.isNavigationRequest() && r.frame() === this.page.mainFrame()) this.answersForm = r.method() !== 'GET'; } catch { /* no frame yet */ } });
    // Noted when it starts: WebKit on Linux takes a refused tunnel for a download, and never says how that request ended.
    if (o.refused) this.page.on('request', (r) => { try { if (r.isNavigationRequest() && r.frame() === this.page.mainFrame()) this.headedTo = new URL(r.url()).hostname; } catch { /* a page that is already gone */ } });
    // On a stranger's site a refusal is an answer to the audit, not to a visitor.
    onDocument(this.page, (r) => { this.turnedAway = isBotCheck(r) || (o.stranger && [403, 429, 503].includes(r.status())) ? r.status() : 0; });
    if (o.recordTrackers) {
      const site = new URL(o.baseUrl).hostname;
      this.page.on('request', (r) => {
        const u = new URL(r.url());
        const host = trackerOf(u) || isTrackingUrl(u) ? null : unknownReceiver(u, r.resourceType(), r.method(), site);
        if (host && !this.unknown.some((x) => x.host === host)) this.unknown.push({ host, stepIndex: this.stepIndex });
      });
      this.page.on('requestfailed', (r) => {
        if (r.failure()?.errorText !== 'csp') return;
        const u = new URL(r.url());
        const gone = this.unknown.findIndex((x) => x.host === u.hostname);
        if (gone >= 0) this.unknown.splice(gone, 1);
        const t = trackerOf(u);
        const vendor = isTrackingUrl(u) ? parseRequest(r.url(), r.postData())[0]?.destination : loaderOf(r.url())?.kind;
        const tool = t && !t.silent ? t.name : vendor === 'gtm' ? 'Google Tag Manager' : vendor === 'gtag' ? 'Google tag (gtag.js)' : vendor ? VENDOR_NAME[vendor] : null;
        if (tool && !this.policyBlocked.some((x) => x.tool === tool && x.host === u.hostname)) this.policyBlocked.push({ tool, host: u.hostname, stepIndex: this.stepIndex });
      });
    }
  }

  /**
   * Cut the page off from the outside: nothing it sends arrives anywhere (tracking hits are still recorded).
   * `attempts` counts what it tried to send or open meanwhile.
   */
  async seal(): Promise<{ attempts: () => number; open: () => Promise<void> }> {
    let n = 0;
    const handler = async (route: Route) => {
      const r = route.request();
      if (isTrackingUrl(r.url()) || trackerOf(new URL(r.url()))) return route.fallback();
      if (r.isNavigationRequest() || r.method() !== 'GET' || /^(xhr|fetch|ping)$/.test(r.resourceType())) n++;
      await route.abort('aborted').catch(() => undefined);
    };
    await this.context.route('**/*', handler);
    return { attempts: () => n, open: () => this.context.unroute('**/*', handler) };
  }

  /** Go to a page. A page whose `load` never fires (a hanging image, a chat widget) still counts once its DOM is ready. */
  private async navigate(go: (o: { waitUntil: 'domcontentloaded' }) => Promise<unknown>): Promise<void> {
    await go({ waitUntil: 'domcontentloaded' });
    await this.page.waitForLoadState('load', { timeout: 15_000 }).catch(() => undefined);
    await moveMouse(this.page);
  }

  private async click(selector: string): Promise<void> {
    const target = this.page.locator(selector).first();
    this.leaving.active();
    try {
      // Without waiting for a page it opens: that one may be held back longer than a click may take.
      await target.click({ timeout: this.o.clickThroughOverlays ? 5_000 : 10_000, noWaitAfter: true });
    } catch (err) {
      // Something (a newsletter popup, a chat bubble) covers the element: the page still handles a DOM click.
      if (!this.o.clickThroughOverlays || !(await target.isVisible().catch(() => false))) throw err;
      // Where an order is placed, only a click that surely never arrived is made again.
      if (this.o.placesOrder && (!/intercepts pointer events/.test(String(err)) || /click action done/.test(String(err)))) throw err;
      await target.evaluate((el) => (el as HTMLElement).click());
    }
    this.leaving.active();
  }

  /** Perform one journey step and record its outcome. */
  async perform(step: StepDef, screenshot?: { dir: string; name: string }, awaited?: AwaitedEvents): Promise<StepResult> {
    const { page, o } = this;
    const i = this.steps.length;
    this.stepIndex = i;
    this.opening = step.goto !== undefined || !!step.reload;
    const leftFrom = this.opening ? Math.max(0, i - 1) : i;
    const t0 = Date.now();
    const result: StepResult = { index: i, label: stepLabel(step, i), ok: true, url: '', durationMs: 0, at: t0 };
    const base = o.baseUrl.endsWith('/') ? o.baseUrl : `${o.baseUrl}/`;
    try {
      if (this.watching?.reason) throw new Error(`RUNAWAY ${this.watching.reason}`);
      if (o.deadline && t0 > o.deadline) throw new Error('RUNAWAY did not get its turn: the site answers too slowly to check everything');
      // The click on a consent banner *is* the user's choice, so hits it triggers carry the new state.
      if (step.consent) this.consent = step.consent;
      if (step.goto !== undefined) {
        const url = new URL(step.goto.replace(/^\//, ''), base);
        // Whoever writes the steps need not be who owns this computer: a file of it would end up in the pictures.
        if (!/^https?:$/.test(url.protocol)) throw new Error(`Only http and https addresses can be opened, not "${url.protocol}"`);
        await this.navigate((w) => page.goto(url.toString(), w));
      } else if (step.click !== undefined) {
        if (o.placesOrder && this.hits.some((h) => isOrderEvent(h.event))) throw new Error('The order was already sent. Another click could place a second one');
        await this.click(step.click);
      } else if (step.fill) {
        await page.locator(step.fill.selector).first().fill(step.fill.value, { timeout: 10_000 });
        if (step.fill.pii && step.fill.value.trim().length >= 4) this.sensitiveValues.push(step.fill.value.trim());
      } else if (step.select) {
        await page.locator(step.select.selector).first().selectOption(step.select.value, { timeout: 10_000 });
      } else if (step.reload) {
        if (this.o.placesOrder && this.answersForm) throw new Error('This page is the direct answer to the order form. Reloading it would send the form, and maybe the order, a second time');
        await this.navigate((w) => page.reload(w));
      } else if (step.wait !== undefined) {
        await page.waitForTimeout(step.wait);
      }
      this.opening = false;
      // A page change can begin a moment after the action, and one page can lead straight to the next.
      for (let seen = -1, n = 0; seen !== this.leaving.count && n < 5; n++) {
        seen = this.leaving.count;
        await this.leaving.done();
        await page.waitForLoadState('load', { timeout: 15_000 }).catch(() => undefined);
        await this.clock.settle(page, o.settleMs);
      }
      const unread = new Set<Destination>();
      for (const r of await this.leaving.collect()) this.takeClosing(r, leftFrom, unread);
      if (unread.size) (this.steps[leftFrom] ?? result).unread = [...unread];
      if (o.refused?.has(this.headedTo)) throw new Error(`PRIVATE ${this.headedTo}`);
      if (this.turnedAway) throw new Error(`BOTCHECK ${this.turnedAway}`);
      if (awaited) await this.awaitEvents(i, awaited);
      for (const { selector } of valueChecks(step)) {
        const text = await page.locator(selector).first().textContent({ timeout: 5_000 }).catch(() => null);
        result.domValues = { ...result.domValues, [selector]: text === null ? null : parseMoney(text) };
      }
    } catch (err) {
      result.ok = false;
      result.error = this.watching?.reason ? `RUNAWAY ${this.watching.reason}` : o.refused?.has(this.headedTo) ? `PRIVATE ${this.headedTo}` : (err instanceof Error ? err.message : String(err)).split('\n')[0];
    }
    result.url = page.url();
    const cookies = await this.context.cookies().catch(() => []);
    for (const c of cookies) if (!cookieOwner(c.name)) for (const v of [c.value, safeDecode(c.value)]) if (isSecretCookie(v)) this.secrets.add(v);
    if (o.recordTrackers) {
      result.trackingCookies = [...new Set(cookies.map((c) => c.name).filter((n) => cookieOwner(n)))].sort();
    }
    result.durationMs = Date.now() - t0;
    if (screenshot) {
      await mkdir(path.join(screenshot.dir, 'screenshots'), { recursive: true });
      this.hide.add([...this.sensitiveValues, ...this.secrets]);
      if (await takePicture(page, this.context, path.join(screenshot.dir, 'screenshots', screenshot.name), (t) => this.hide(t) !== t)) result.screenshot = `screenshots/${screenshot.name}`;
    }
    this.steps.push(result);
    return result;
  }

  /** A tag manager can be slow: an expected event is called missing only after it had `forMs` more to arrive. */
  private async awaitEvents(step: number, { events, forMs, repeats }: AwaitedEvents): Promise<void> {
    const here = events.filter((e) => e.min > 0);
    const missing = () => here.some((e) => this.hits.filter((h) => h.stepIndex === step && isPlanned(e, h)).length < e.min);
    // An order may be sent again seconds later, and the next step would close the page before that.
    if (repeats) return this.page.waitForTimeout(forMs);
    if (!missing()) return;
    const end = Date.now() + forMs;
    while (missing() && Date.now() < end) await this.page.waitForTimeout(100);
    if (!missing()) await this.page.waitForTimeout(300); // its repeat, if there is one, comes right behind it
  }

  /** Texts to cover in pictures, also before they are typed. */
  neverShow(values: string[]): void { this.hide.add(values); }

  /** More time for the tags of the page that is open; what they send still belongs to the last step. */
  settle(): Promise<void> { return this.clock.settle(this.page, this.o.settleMs); }

  /** Why the visit was ended, when its page ran away. */
  get runaway(): string | undefined { return this.watching?.reason; }

  async close(): Promise<void> {
    this.watching?.stop();
    await this.context.close().catch(() => undefined);
  }

  result(journey: string): RunResult {
    return {
      journey,
      device: this.device,
      browser: this.browserName,
      steps: this.steps,
      hits: this.hits,
      sensitiveValues: this.sensitiveValues,
      secrets: [...this.secrets],
      timeline: this.timeline,
      ...(this.o.recordTrackers ? { trackers: this.trackers } : {}),
      startedAt: new Date(this.started).toISOString(),
      durationMs: Date.now() - this.started,
    };
  }
}

const isOrder = (e: PlanEventDef) => e.destination === 'gads' || standsForOrder(e);

/** The events a step expects, by what they look like on the wire, and whether it must (not) send an order. */
function awaitedBy(step: StepDef, plan: Plan | undefined, forMs?: number): AwaitedEvents | undefined {
  if (!plan || forMs === 0) return undefined;
  const named = [...step.expect.map((x) => (typeof x === 'string' ? x : x.event)), ...step.expect_none];
  const repeats = plan.events.some((e) => named.includes(e.id) && isOrder(e));
  if (!step.expect.length && !repeats) return undefined;
  const events = step.expect.flatMap((x) => {
    const def = plan.events.find((e) => e.id === (typeof x === 'string' ? x : x.event));
    return def ? [{ destination: def.destination, event: def.event, tracking_id: def.tracking_id, min: typeof x === 'string' ? 1 : x.min }] : [];
  });
  return { events, forMs: forMs ?? (repeats ? 10_000 : 5_000), repeats };
}

export async function runJourney(
  file: JourneyFile,
  journey: JourneyDef,
  deviceName: string,
  pool: BrowserPool,
  opts: RunOptions = {},
): Promise<RunResult> {
  const session = await Session.open(pool, deviceName, {
    baseUrl: file.base_url,
    blockHits: file.block_vendor_requests,
    vendorScripts: file.vendor_scripts,
    settleMs: file.settle_ms,
    clickThroughOverlays: file.click_through_overlays,
    recordTrackers: file.other_tools,
    placesOrder: !!journey.places_order,
    watch: opts.watch,
    refused: opts.refused,
  });
  session.neverShow(journey.steps.flatMap((s) => (s.fill?.pii ? [s.fill.value] : [])));
  try {
    for (let i = 0; i < journey.steps.length; i++) {
      const shot = file.screenshots && opts.outDir
        ? { dir: opts.outDir, name: `${slug(journey.name)}--${slug(deviceName)}--${i + 1}.png` }
        : undefined;
      const result = await session.perform(journey.steps[i], shot, awaitedBy(journey.steps[i], opts.plan, file.late_events_ms));
      opts.onStep?.(journey.name, deviceName, result);
      if (!result.ok) break;
    }
  } finally {
    await session.close();
  }
  return session.result(journey.name);
}

export function slug(s: string): string {
  return s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
}
