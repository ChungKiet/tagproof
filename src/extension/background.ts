/** Records tracking requests of the tabs the user is checking. Nothing leaves the browser. */
import { bodyText, originsOf, toLiveHits } from './checks.js';
import { chrome, drop, read, write, type TabState } from './store.js';
import { isTrackingUrl } from '../parsers/index.js';

const MAX_HITS = 500;

/** One change at a time: requests arrive in bursts and storage is asynchronous. */
let queue: Promise<unknown> = Promise.resolve();
function change(tab: number, f: (s: TabState) => boolean | void): void {
  queue = queue.then(async () => {
    const s = await read(tab);
    if (s && f(s) !== false) await write(tab, s);
  }).catch((e) => console.error(e));
}

chrome.action.onClicked.addListener((tab: { id?: number; url?: string }) => {
  if (tab.id === undefined) return;
  const id = tab.id;
  // Both calls must happen before any await, or Chrome no longer sees the click.
  void chrome.sidePanel.setOptions({ tabId: id, path: `panel.html?tab=${id}`, enabled: true });
  void chrome.sidePanel.open({ tabId: id });
  const site = originsOf(tab.url ?? '');
  queue = queue.then(async () => {
    if (!site) { await write(id, { url: '', host: '', origins: [], on: false, load: 0, hits: [] }); return; }
    const old = await read(id);
    if (old && old.origins.join() === site.origins.join()) return;
    await write(id, { url: tab.url!, ...site, on: false, load: 0, hits: [] });
  }).catch((e) => console.error(e));
});

interface Details { requestId: string; url: string; tabId: number; type: string; frameId: number; timeStamp: number; requestBody?: Parameters<typeof bodyText>[0]; error?: string }

chrome.webRequest.onBeforeRequest.addListener((d: Details) => {
  if (d.tabId < 0) return;
  if (d.type === 'main_frame') {
    change(d.tabId, (s) => { if (!s.on) return false; s.load++; s.url = d.url; });
    return;
  }
  if (!isTrackingUrl(d.url)) return;
  const body = bodyText(d.requestBody);
  change(d.tabId, (s) => {
    // A redirect repeats the request under the same id.
    if (!s.on || s.hits.some((h) => h.requestId === d.requestId)) return false;
    const hits = toLiveHits({ requestId: d.requestId, url: d.url, body, at: d.timeStamp, load: s.load, page: s.url });
    if (!hits.length) return false;
    s.hits = [...s.hits, ...hits].slice(-MAX_HITS);
  });
}, { urls: ['<all_urls>'] }, ['requestBody']);

chrome.webRequest.onErrorOccurred.addListener((d: Details) => {
  // Requests cancelled because the page went away were usually sent; an ad blocker's were not.
  if (d.tabId < 0 || !/BLOCKED_BY/.test(d.error ?? '') || !isTrackingUrl(d.url)) return;
  change(d.tabId, (s) => {
    const hits = s.hits.filter((h) => h.requestId === d.requestId);
    if (!hits.length) return false;
    hits.forEach((h) => { h.blocked = true; });
  });
}, { urls: ['<all_urls>'] });

chrome.tabs.onRemoved.addListener((id: number) => { queue = queue.then(() => drop(id)).catch(() => undefined); });

chrome.runtime.onMessage.addListener((m: { type: string; tab: number }, _from: unknown, reply: (v: unknown) => void) => {
  if (m.type === 'start') {
    change(m.tab, (s) => { s.on = true; s.hits = []; s.load = 0; });
    queue.then(() => chrome.tabs.reload(m.tab)).then(() => reply(true), () => reply(false));
    return true;
  }
  if (m.type === 'clear') {
    change(m.tab, (s) => { s.hits = []; });
    queue.then(() => reply(true));
    return true;
  }
  return undefined;
});
