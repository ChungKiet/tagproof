/**
 * Tag libraries a page loads, read from its network requests: which GTM containers, which gtag.js IDs,
 * which pixels. This is what tells you that the blog template still loads an old container, or that a page
 * loads the same container twice.
 */
export type LoaderKind = 'gtm' | 'gtag' | 'meta' | 'tiktok';

export interface Loader {
  kind: LoaderKind;
  /** GTM-XXXX, G-XXXX / AW-XXXX / GT-XXXX, Meta pixel id, TikTok sdkid. Empty when the library has no id in its URL. */
  id: string;
  url: string;
  /** First-party host (server-side tagging) rather than the vendor's. */
  firstParty: boolean;
  /** Loaded inside an iframe: another page's tag, not a second copy in this one. */
  frame?: boolean;
  /** Fetched by Google's own tag for an account it is connected to, not installed on the page. */
  auto?: boolean;
  /** Which document of the visit loaded it (a page may reload or redirect itself). */
  doc?: number;
}

export const LOADER_NAME: Record<LoaderKind, string> = {
  gtm: 'GTM container',
  gtag: 'gtag.js',
  meta: 'Meta Pixel library',
  tiktok: 'TikTok Pixel library',
};

/** Recognise a tag library request. Works for first-party (server-side GTM) hosts too, by path. */
export function loaderOf(raw: string): Loader | null {
  let u: URL;
  try { u = new URL(raw); } catch { return null; }
  const host = u.hostname;
  const id = u.searchParams.get('id') ?? '';
  // GTM web container: /gtm.js?id=GTM-XXXX on googletagmanager.com or a server-side tagging domain.
  if (/\/gtm\.js$/.test(u.pathname) && /^GTM-[A-Z0-9]+$/i.test(id)) {
    return { kind: 'gtm', id: id.toUpperCase(), url: raw, firstParty: !/(^|\.)googletagmanager\.com$/.test(host) };
  }
  if (/\/gtag\/js$/.test(u.pathname) && /^(G|AW|GT|DC)-[A-Z0-9]+$/i.test(id)) {
    return { kind: 'gtag', id: id.toUpperCase(), url: raw, firstParty: !/(^|\.)googletagmanager\.com$/.test(host), ...(u.searchParams.get('cx') === 'c' ? { auto: true } : {}) };
  }
  if (/(^|\.)facebook\.net$/.test(host)) {
    const cfg = /\/signals\/config\/(\d+)/.exec(u.pathname);
    if (cfg) return { kind: 'meta', id: cfg[1], url: raw, firstParty: false };
    if (/\/fbevents\.js$/.test(u.pathname)) return { kind: 'meta', id: '', url: raw, firstParty: false };
  }
  if (/(^|\.)tiktok\.com$/.test(host) && /\/pixel\/events\.js$/.test(u.pathname)) {
    return { kind: 'tiktok', id: u.searchParams.get('sdkid') ?? '', url: raw, firstParty: false };
  }
  return null;
}

/** Vendor hosts whose scripts the crawler answers locally, so a crawl never depends on (or pings) the vendors. */
export function isVendorScript(raw: string): boolean {
  const l = loaderOf(raw);
  return !!l && !l.firstParty;
}
