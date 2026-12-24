import { chromium, devices as pwDevices, firefox, webkit, type Browser, type BrowserContextOptions, type BrowserType } from 'playwright';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import type { JourneyDef, JourneyFile } from './config.js';
import { stepLabel } from './config.js';
import { isVendorScript } from './crawl/loaders.js';
import { isTrackingUrl, parseRequest } from './parsers/index.js';
import type { ConsentState, Hit, ParamValue, RunResult, StepResult, TimelineEntry, TrackedItem } from './types.js';
import { parseMoney } from './util.js';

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
  const seen = new WeakSet();
  const safe = (value, depth = 0) => {
    if (value === null || typeof value !== 'object') return typeof value === 'function' ? '[function]' : value;
    if (depth > 6 || seen.has(value)) return '[circular]';
    if (typeof Element !== 'undefined' && value instanceof Element) return '[element ' + value.tagName.toLowerCase() + ']';
    seen.add(value);
    if (Array.isArray(value)) return value.map((v) => safe(v, depth + 1));
    const out = {};
    for (const k of Object.keys(value)) out[k] = safe(value[k], depth + 1);
    return out;
  };
  const report = (entry) => {
    try {
      const isArgs = Object.prototype.toString.call(entry) === '[object Arguments]';
      const payload = isArgs ? { __gtag: Array.from(entry).map((v) => safe(v)) } : safe(entry);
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

export interface RunOptions {
  headed?: boolean;
  outDir?: string;
  onStep?: (journey: string, device: string, step: StepResult) => void;
}

export class BrowserPool {
  private browsers = new Map<BrowserName, Promise<Browser>>();
  constructor(private headed = false) {}

  get(name: BrowserName): Promise<Browser> {
    let b = this.browsers.get(name);
    if (!b) {
      const type: BrowserType = name === 'webkit' ? webkit : name === 'firefox' ? firefox : chromium;
      b = type.launch({ headless: !this.headed });
      this.browsers.set(name, b);
    }
    return b;
  }

  async close(): Promise<void> {
    await Promise.all([...this.browsers.values()].map(async (b) => (await b).close().catch(() => undefined)));
    this.browsers.clear();
  }
}

export async function runJourney(
  file: JourneyFile,
  journey: JourneyDef,
  deviceName: string,
  pool: BrowserPool,
  opts: RunOptions = {},
): Promise<RunResult> {
  const profile = resolveDevice(deviceName);
  const browser = await pool.get(profile.browser);
  const context = await browser.newContext({ ...profile.options, ignoreHTTPSErrors: true });
  const started = Date.now();
  const hits: Hit[] = [];
  const steps: StepResult[] = [];
  const sensitiveValues: string[] = [];
  let stepIndex = 0;
  let consent: ConsentState = 'unknown';
  let counter = 0;

  const timeline: TimelineEntry[] = [];
  const push = (partial: Omit<Hit, 'id' | 'stepIndex' | 'userConsent' | 'timestamp'>) => {
    const hit: Hit = { ...partial, id: `h${++counter}`, stepIndex, userConsent: consent, timestamp: Date.now() };
    hits.push(hit);
    return hit;
  };

  await context.route((url) => isTrackingUrl(url), async (route) => {
    const req = route.request();
    const body = req.postData();
    let frameUrl = '';
    try { frameUrl = req.frame().url(); } catch { /* service worker or detached frame */ }
    for (const ev of parseRequest(req.url(), body)) {
      push({
        destination: ev.destination,
        event: ev.event,
        params: ev.params,
        items: ev.items,
        trackingId: ev.trackingId,
        eventId: ev.eventId,
        consentSignal: ev.consentSignal,
        request: { url: req.url(), method: req.method(), body: body ?? undefined },
        pageUrl: ev.pageUrl ?? frameUrl,
      });
    }
    if (file.block_vendor_requests) await route.fulfill({ status: 204, body: '' });
    else await route.continue();
  });

  if (file.block_vendor_requests) {
    // Vendor libraries (gtag.js, fbevents.js, events.js) are answered locally too: journeys never depend on the vendors.
    await context.route((u) => isVendorScript(u.toString()), (route) =>
      route.fulfill({ status: 200, contentType: 'text/javascript', body: '/* answered locally by tagproof */' }));
  }
  await context.exposeBinding('__tagproofDL', (source, entry: unknown) => {
    const life = entry && typeof entry === 'object' ? (entry as Record<string, unknown>).__tagproof_lifecycle : undefined;
    if (life === 'page' || life === 'dom' || life === 'load') {
      const e = entry as { url?: string; referrer?: string };
      timeline.push({ kind: life, url: e.url ?? source.frame.url(), referrer: e.referrer || undefined, stepIndex, consent });
      return;
    }
    const parsed = dataLayerToHit(entry);
    if (!parsed) return;
    const hit = push({
      destination: 'datalayer',
      ...parsed,
      request: { url: 'dataLayer.push', method: 'JS', body: JSON.stringify(entry) },
      pageUrl: source.frame.url(),
    });
    if (source.frame === source.page?.mainFrame()) timeline.push({ kind: 'push', hitId: hit.id, stepIndex, consent });
  });
  await context.addInitScript(DATALAYER_HOOK);

  const page = await context.newPage();
  const base = file.base_url.endsWith('/') ? file.base_url : `${file.base_url}/`;

  for (let i = 0; i < journey.steps.length; i++) {
    const step = journey.steps[i];
    stepIndex = i;
    const t0 = Date.now();
    const result: StepResult = { index: i, label: stepLabel(step, i), ok: true, url: '', durationMs: 0, at: t0 };
    try {
      // The click on a consent banner *is* the user's choice, so hits it triggers carry the new state.
      if (step.consent) consent = step.consent;
      if (step.goto !== undefined) {
        await page.goto(new URL(step.goto.replace(/^\//, ''), base).toString(), { waitUntil: 'load' });
      } else if (step.click !== undefined) {
        await page.locator(step.click).first().click({ timeout: 10_000 });
      } else if (step.fill) {
        await page.locator(step.fill.selector).first().fill(step.fill.value, { timeout: 10_000 });
        if (step.fill.pii && step.fill.value.trim().length >= 4) sensitiveValues.push(step.fill.value.trim());
      } else if (step.select) {
        await page.locator(step.select.selector).first().selectOption(step.select.value, { timeout: 10_000 });
      } else if (step.reload) {
        await page.reload({ waitUntil: 'load' });
      } else if (step.wait !== undefined) {
        await page.waitForTimeout(step.wait);
      }
      await page.waitForLoadState('load').catch(() => undefined);
      await page.waitForTimeout(file.settle_ms);
      if (step.expect_value) {
        const text = await page.locator(step.expect_value.selector).first().textContent({ timeout: 5_000 }).catch(() => null);
        result.domValues = { [step.expect_value.selector]: text === null ? null : parseMoney(text) };
      }
    } catch (err) {
      result.ok = false;
      result.error = (err instanceof Error ? err.message : String(err)).split('\n')[0];
    }
    result.url = page.url();
    result.durationMs = Date.now() - t0;
    if (file.screenshots && opts.outDir) {
      const dir = path.join(opts.outDir, 'screenshots');
      await mkdir(dir, { recursive: true });
      const name = `${slug(journey.name)}--${slug(deviceName)}--${i + 1}.png`;
      await page.screenshot({ path: path.join(dir, name) }).catch(() => undefined);
      result.screenshot = `screenshots/${name}`;
    }
    steps.push(result);
    opts.onStep?.(journey.name, deviceName, result);
    if (!result.ok) break;
  }

  await context.close();
  return {
    journey: journey.name,
    device: deviceName,
    browser: profile.browser,
    steps,
    hits,
    sensitiveValues,
    timeline,
    startedAt: new Date(started).toISOString(),
    durationMs: Date.now() - started,
  };
}

export function slug(s: string): string {
  return s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
}
