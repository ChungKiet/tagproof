/**
 * What happens to tracking when the visitor leaves a page.
 *
 * GA4 collects events for up to five seconds and sends what is left at the moment the page closes. A browser tool no
 * longer sees requests of that moment, and cannot stop them: the event looks missing although it was sent, and it
 * reaches the vendor although hits are meant to be answered locally. So the next page is held back until the queue
 * has gone out by itself, and what a page still sends while closing is noted and stopped inside the page.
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

/** Where a closing page leaves what it sent, for the visit to read once the next page is there. */
const KEY = '__tagproof_closing_';

/** A request to a tracking tool made while its page was closing. */
export interface ClosingRequest {
  url: string;
  method: string;
  body?: string;
  /** There was a body, but not in a form that can be read at that moment. */
  unread?: boolean;
  page: string;
  at: number;
}

/**
 * Injected into every page. The functions that send are wrapped from the start, because a library may keep its own
 * reference to them; until `pagehide` the wrappers only pass on. From then on, requests to tracking tools are noted
 * (`record`) and go nowhere (`block`). Anything else still works.
 */
export function closingHook(o: { allTools: boolean; block: boolean; record: boolean }): string {
  const list = [...TRACKING, ...(o.allTools ? TRACKERS.map((t) => t.hit) : [])].map((r) => [r.source, r.flags]);
  return `(() => {
  if (window.__tagproofClosing) return;
  let closing = false;
  Object.defineProperty(window, '__tagproofClosing', { value: () => closing });
  // A script of the closing page may use the functions of a frame inside it.
  const over = () => { if (closing) return true; try { return window.top.__tagproofClosing(); } catch (e) { return false; } };
  addEventListener('pagehide', () => { closing = true; }, true);
  addEventListener('pageshow', () => { closing = false; }, true); // back from the browser's page cache

  const list = ${JSON.stringify(list)}.map(([s, f]) => new RegExp(s, f));
  const address = (raw) => { try { return new URL(raw && raw.url || raw, document.baseURI); } catch (e) { return null; } };
  const tracks = (raw) => { const u = address(raw); return !!u && list.some((r) => r.test(u.hostname + u.pathname)); };

  const key = '${KEY}' + Math.random().toString(36).slice(2);
  const noted = [];
  const blobs = new WeakMap();
  const text = (b) => {
    if (b === undefined || b === null) return '';
    if (typeof b === 'string') return b;
    if (b instanceof URLSearchParams) return b.toString();
    if (b instanceof FormData) return new URLSearchParams([...b].map(([k, v]) => [k, typeof v === 'string' ? v : ''])).toString();
    if (b instanceof ArrayBuffer || ArrayBuffer.isView(b)) return new TextDecoder().decode(b);
    return blobs.get(b);
  };
  const note = (raw, method, body) => {
    if (!${o.record}) return;
    try {
      const t = text(body);
      noted.push({ url: address(raw).href, method, ...(t === undefined ? { unread: true } : t ? { body: t } : {}), page: location.href, at: Date.now() });
      localStorage.setItem(key, JSON.stringify(noted));
    } catch (e) { /* no storage here */ }
  };
  try {
    for (const k of Object.keys(localStorage)) {
      if (k.startsWith('${KEY}') && !(JSON.parse(localStorage.getItem(k))[0].at > Date.now() - 120000)) localStorage.removeItem(k);
    }
  } catch (e) { /* no storage here */ }

  const wrap = (owner, name, apply) => { if (typeof owner[name] === 'function') owner[name] = new Proxy(owner[name], { apply }); };
  // The body of a blob cannot be read while a page closes, so remember the text it was made of.
  const RealBlob = window.Blob;
  window.Blob = new Proxy(RealBlob, { construct(target, args, self) {
    const blob = Reflect.construct(target, args, self);
    if (Array.isArray(args[0]) && blob.size < 65536 && args[0].every((p) => typeof p === 'string')) blobs.set(blob, args[0].join(''));
    return blob;
  } });
  RealBlob.prototype.constructor = window.Blob;
  wrap(window, 'fetch', (send, self, args) => {
    if (!over() || !tracks(args[0])) return Reflect.apply(send, self, args);
    const [input, init] = args, request = input instanceof Request ? input : null;
    note(input, init && init.method || request && request.method || 'GET', init && init.body !== undefined ? init.body : request && request.body);
    return ${o.block} ? Promise.resolve(new Response(null, { status: 204 })) : Reflect.apply(send, self, args);
  });
  wrap(Navigator.prototype, 'sendBeacon', (send, self, args) => {
    if (!over() || !tracks(args[0])) return Reflect.apply(send, self, args);
    note(args[0], 'POST', args[1]);
    return ${o.block} || Reflect.apply(send, self, args);
  });
  const opened = new WeakMap();
  wrap(XMLHttpRequest.prototype, 'open', (open, self, args) => { opened.set(self, args); return Reflect.apply(open, self, args); });
  wrap(XMLHttpRequest.prototype, 'send', (send, self, args) => {
    const [method, url] = opened.get(self) || [];
    if (!over() || !url || !tracks(url)) return Reflect.apply(send, self, args);
    note(url, method, args[0]);
    if (!${o.block}) return Reflect.apply(send, self, args);
  });
  const src = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, 'src');
  Object.defineProperty(HTMLImageElement.prototype, 'src', { ...src, set(url) {
    if (over() && tracks(url)) { note(url, 'GET'); if (${o.block}) return; }
    src.set.call(this, url);
  } });
})();`;
}

export interface Leaving {
  /** Something happened on the page (a click, a dataLayer push) that may have put an event in the queue. */
  active(): void;
  /** Resolves once the page change that has begun, if any, is over: the new page is there, or it never came. */
  done(): Promise<void>;
  /** Page changes begun so far. */
  readonly count: number;
  /** What closed pages sent at the end, each request once. Only pages of the sites visited, not frames of others. */
  collect(): Promise<ClosingRequest[]>;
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
  let collected = 0;
  const read = new Map<string, number>();
  const collect = async () => {
    if (collected === count) return [];
    collected = count;
    const { origins } = await context.storageState().catch(() => ({ origins: [] }));
    return origins.flatMap((x) => x.localStorage).filter((x) => x.name.startsWith(KEY)).flatMap(({ name, value }) => {
      try {
        const all = JSON.parse(value) as ClosingRequest[];
        const fresh = all.slice(read.get(name) ?? 0);
        read.set(name, all.length);
        return fresh;
      } catch { return []; }
    });
  };
  return { active: () => { last = Date.now(); }, done: () => change, get count() { return count; }, collect };
}
