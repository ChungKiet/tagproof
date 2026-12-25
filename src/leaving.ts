/**
 * What happens to tracking when the visitor leaves a page.
 *
 * GA4 collects events for up to five seconds and sends what is left at the moment the page closes. A browser tool no
 * longer sees requests of that moment, and cannot stop them: the event looks missing although it was sent, and it
 * reaches the vendor although hits are meant to be answered locally. So the next page is held back until the queue
 * has gone out by itself, and what a page still sends while closing is dropped inside the page.
 */
import type { BrowserContext, Page, Request } from 'playwright';
import { TRACKERS } from './audit/trackers.js';
import { pause } from './browser.js';
import { loaderOf } from './crawl/loaders.js';

/** GA4 sends its queue five seconds after the first event in it. */
const GA4_QUEUE_MS = 5_300;

const TRACKING = [
  /\/g\/collect$/, /(^|\.)facebook\.com\/tr\/?$/, /(^|\.)tiktok\.com\/api\/v2\/pixel/,
  /(^|\.)(googleadservices\.com|googleads\.g\.doubleclick\.net|google\.com)\/pagead\/([\w-]*conversion|1p-user-list)\//,
];

/** Injected into every page: from `pagehide` on, requests to tracking tools go nowhere. Anything else still works. */
export function dropWhenClosing(allTools: boolean): string {
  const list = [...TRACKING, ...(allTools ? TRACKERS.map((t) => t.hit) : [])].map((r) => [r.source, r.flags]);
  return `(() => {
  const list = ${JSON.stringify(list)}.map(([s, f]) => new RegExp(s, f));
  const tracks = (raw) => { try { const u = new URL(raw, location.href); return list.some((r) => r.test(u.hostname + u.pathname)); } catch (e) { return false; } };
  let restore = null;
  addEventListener('pagehide', () => {
    if (restore) return;
    const { fetch } = window, { sendBeacon } = Navigator.prototype, { open, send } = XMLHttpRequest.prototype;
    window.fetch = function (input, init) {
      return tracks(input && input.url || input) ? Promise.resolve(new Response(null, { status: 204 })) : fetch.apply(this, arguments);
    };
    Navigator.prototype.sendBeacon = function (url) { return tracks(url) || sendBeacon.apply(this, arguments); };
    const dropped = new WeakSet();
    XMLHttpRequest.prototype.open = function (method, url) { if (tracks(url)) dropped.add(this); return open.apply(this, arguments); };
    XMLHttpRequest.prototype.send = function () { if (!dropped.has(this)) return send.apply(this, arguments); };
    restore = () => { window.fetch = fetch; Navigator.prototype.sendBeacon = sendBeacon; Object.assign(XMLHttpRequest.prototype, { open, send }); restore = null; };
  }, true);
  // Back from the browser's page cache: a normal page again.
  addEventListener('pageshow', () => { if (restore) restore(); }, true);
})();`;
}

export interface Leaving {
  /** Something happened on the page (a click, a dataLayer push) that may have put an event in the queue. */
  active(): void;
  /** Resolves once the page change that has begun, if any, is over: the new page is there, or it never came. */
  done(): Promise<void>;
  /** Page changes begun so far. */
  readonly count: number;
}

/** Longest wait for a page to answer after it was let through. */
const ANSWER_MS = 15_000;

/** Holds the next document back while the open one may still have GA4 events in its queue. */
export async function holdNextPage(context: BrowserContext, page: () => Page | undefined, onHold: (holding: boolean) => void): Promise<Leaving> {
  let google = false;
  let last = 0;
  let count = 0;
  let current: { over: () => void } | undefined;
  let change: Promise<void> = Promise.resolve();
  const isMain = (r: Request) => { try { return r.isNavigationRequest() && r.frame() === page()?.mainFrame(); } catch { return false; /* a window that is just opening */ } };
  const over = () => { current?.over(); current = undefined; };

  context.on('request', (r) => {
    const kind = loaderOf(r.url())?.kind;
    if ((kind === 'gtag' || kind === 'gtm') && !google) { google = true; last = Date.now(); }
  });
  context.on('requestfailed', (r) => { if (current && isMain(r)) over(); });
  // A download or an empty answer leaves the visitor where they are.
  context.on('response', (r) => { if (current && isMain(r.request()) && (r.status() === 204 || /attachment/i.test(r.headers()['content-disposition'] ?? ''))) over(); });
  context.on('page', (p) => p.on('framenavigated', (f) => {
    if (p !== page() || f !== p.mainFrame() || !current) return;
    google = false;
    over();
  }));
  context.on('close', over);

  await context.route('**/*', async (route) => {
    const request = route.request();
    if (!isMain(request)) return route.fallback();
    over();
    count++;
    const mine = { over: (): void => undefined };
    change = new Promise((done) => { mine.over = done; });
    current = mine;
    const wait = google ? last + GA4_QUEUE_MS - Date.now() : 0;
    if (wait > 0) {
      onHold(true);
      await pause(wait);
      onHold(false);
    }
    setTimeout(mine.over, ANSWER_MS).unref();
    await route.fallback().catch(() => undefined);
  });
  return { active: () => { last = Date.now(); }, done: () => change, get count() { return count; } };
}
