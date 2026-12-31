/**
 * Browsers for sites nobody has looked at before. An audit opens an address somebody typed; that page may loop
 * forever, open window after window or eat memory, by mistake or on purpose. It must cost us one failed step, not the machine.
 */
import { chromium, type Browser, type BrowserContext, type LaunchOptions, type Page, type Request, type Response } from 'playwright';

/** Keep the main document on the approved origin, including HTTP redirect hops.
 * Embedded vendor resources still use the standard audit network policy. */
export async function restrictNavigation(page: Page, origin: string): Promise<void> {
  const session = await page.context().newCDPSession(page);
  const { frameTree } = await session.send('Page.getFrameTree');
  session.on('Fetch.requestPaused', ({ requestId, request, frameId }) => {
    const allowed = frameId !== frameTree.frame.id || (URL.canParse(request.url) && new URL(request.url).origin === origin);
    const action = allowed
      ? session.send('Fetch.continueRequest', { requestId })
      : session.send('Fetch.failRequest', { requestId, errorReason: 'BlockedByClient' });
    void action.catch(() => { /* page closed */ });
  });
  await session.send('Fetch.enable', { patterns: [{ resourceType: 'Document', requestStage: 'Request' }] });
}

export interface LaunchSettings {
  /** Send all browser traffic through this proxy (the audit's private-network guard). */
  proxy?: string;
  /** The sites are strangers': run Chromium in its own sandbox where the system allows it, and with a memory limit per page. */
  contain?: boolean;
}

/** Playwright options for these settings; `args` only fit Chromium. */
export function launchOptions(headed: boolean | undefined, o: LaunchSettings): LaunchOptions & { args: string[] } {
  return {
    headless: !headed,
    // `<-loopback>`: by default browsers bypass the proxy for localhost, which is what the guard must see.
    ...(o.proxy ? { proxy: { server: o.proxy, bypass: '<-loopback>' } } : {}),
    args: [
      ...(o.proxy ? ['--force-webrtc-ip-handling-policy=disable_non_proxied_udp'] : []),
      ...(o.contain ? ['--js-flags=--max-old-space-size=768'] : []),
    ],
  };
}

export async function launchChromium(headed: boolean | undefined, o: LaunchSettings): Promise<Browser> {
  const options = launchOptions(headed, o);
  if (o.contain) {
    // Containers and some Linux systems do not allow the sandbox (see "Hosting" in the README): then go on without it.
    try { return await chromium.launch({ ...options, chromiumSandbox: true }); } catch { /* below */ }
  }
  return chromium.launch(options);
}

export interface WatchLimits {
  /** A page that answers nothing for this long is stuck. */
  silentMs: number;
  popups: number;
  /** Requests of one document. Heavy real pages stay far below 1,000. */
  requests: number;
  /** What one visit may send to tracking tools and push to the dataLayer: all of it is kept until the report is written. */
  hits: number;
  hitBytes: number;
}
const LIMITS: WatchLimits = { silentMs: 30_000, popups: 10, requests: 3_000, hits: 20_000, hitBytes: 20 * 1024 * 1024 };

export interface Watch {
  /** Why the visit was ended, in words that follow "the page". */
  reason?: string;
  /** Counts a recorded hit of this size. */
  hit(bytes: number): void;
  stop(): void;
}

/**
 * Ends a visit whose page runs away, by closing its context: every pending call on the page then fails at once,
 * including the ones Playwright has no timeout for (reading the page while its script loops).
 */
export function watchPage(context: BrowserContext, page: Page, limits: Partial<WatchLimits> = {}): Watch {
  const l = { ...LIMITS, ...limits };
  let popups = 0;
  let requests = 0;
  let hits = 0;
  let hitBytes = 0;
  let stopped = false;
  let timer: NodeJS.Timeout | undefined;
  const watch: Watch = {
    stop() { stopped = true; clearTimeout(timer); },
    hit(bytes) { if (++hits > l.hits || (hitBytes += bytes) > l.hitBytes) end('sends tracking data without stopping'); },
  };
  const end = (reason: string) => {
    if (stopped) return;
    watch.reason = reason;
    watch.stop();
    context.close().catch(() => undefined);
  };
  context.on('page', (p) => {
    if (p === page) return;
    if (++popups > l.popups) end('keeps opening new windows');
  });
  page.on('crash', () => end('uses more memory than a browser allows'));
  page.on('framenavigated', (f) => { if (f === page.mainFrame()) requests = 0; });
  context.on('request', () => { if (++requests > l.requests) end('sends thousands of requests without stopping'); });
  const beat = () => {
    if (stopped) return;
    const late = setTimeout(() => end('stops responding: a script on it never finishes'), l.silentMs);
    timer = late;
    // An error (the page is just changing) is an answer too.
    page.evaluate('1').catch(() => undefined).then(() => {
      clearTimeout(late);
      if (!stopped) timer = setTimeout(beat, Math.min(3_000, l.silentMs));
    });
  };
  timer = setTimeout(beat, Math.min(3_000, l.silentMs));
  context.on('close', () => watch.stop());
  return watch;
}

export const pause = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

/**
 * Many sites load their tags only when the visitor first moves the mouse or touches the page, to look faster.
 * A visitor who does nothing at all does not exist, so every page gets a small mouse movement. No click and no
 * scrolling: some cookie banners take a scroll for an answer.
 */
export async function moveMouse(page: Page): Promise<void> {
  const { width, height } = page.viewportSize() ?? { width: 800, height: 600 };
  await page.mouse.move(Math.round(width * 0.4), Math.round(height * 0.55)).catch(() => undefined);
  await page.mouse.move(Math.round(width * 0.45), Math.round(height * 0.6), { steps: 3 }).catch(() => undefined);
}

const TAG_LIBRARY = /\/gtm\.js|\/gtag\/(js|destination)|\/fbevents\.js|\/signals\/config\/|\/pixel\/(events\.js|static\/)/;
/**
 * Waits until the tags of a page have had their time. On a slow site, or a busy machine, a library can arrive after
 * any fixed wait has ended, and a page whose tags are late looks exactly like a page without tags.
 */
export function tagClock(context: BrowserContext): { settle: (page: Page, ms: number) => Promise<void> } {
  const open = new Set<Request>();
  let last = 0;
  context.on('request', (r) => { if (TAG_LIBRARY.test(r.url())) open.add(r); });
  const done = (r: Request) => { if (open.delete(r)) last = Date.now(); };
  context.on('requestfinished', done);
  context.on('requestfailed', done);
  return {
    async settle(page, ms) {
      const t0 = Date.now();
      await page.waitForTimeout(ms);
      while ((open.size > 0 || Date.now() - last < ms) && Date.now() - t0 < ms + 10_000) await page.waitForTimeout(100);
    },
  };
}

/** Is this answer a firewall's bot check instead of the page? Such a page has no tags, which says nothing about the site. */
export function isBotCheck(r: Response): boolean {
  const h = r.headers();
  return h['cf-mitigated'] === 'challenge' || /challenge|captcha/.test(h['x-amzn-waf-action'] ?? '');
}
/** Calls back with every answer to a navigation of the page itself, redirects left out: the last one is the page the visitor sees. */
export function onDocument(page: Page, seen: (r: Response) => void): void {
  page.on('response', (r) => {
    if (!r.request().isNavigationRequest() || (r.status() >= 300 && r.status() < 400)) return;
    try { if (r.frame() === page.mainFrame()) seen(r); } catch { /* a page that is already gone */ }
  });
}
