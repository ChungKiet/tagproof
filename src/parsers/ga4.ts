import type { ParamValue, SignalState, TrackedItem, VendorDestination } from '../types.js';

/** Raw event before it is attached to a journey step. */
export interface ParsedEvent {
  destination: VendorDestination;
  event: string;
  params: Record<string, ParamValue>;
  items?: TrackedItem[];
  trackingId?: string;
  eventId?: string;
  consentSignal?: { raw: string; adStorage: SignalState; analyticsStorage: SignalState };
  pageUrl?: string;
  /** GA4 only: sent by an event call or event tag (true), or by the Google tag on its own (false). */
  explicit?: boolean;
}

/** GA4 short item keys used in `pr1`, `pr2` ... */
const ITEM_KEYS: Record<string, string> = {
  id: 'item_id', nm: 'item_name', br: 'item_brand', ca: 'item_category', c2: 'item_category2',
  c3: 'item_category3', c4: 'item_category4', c5: 'item_category5', va: 'item_variant',
  pr: 'price', qt: 'quantity', cp: 'coupon', ds: 'discount', af: 'affiliation',
  ln: 'item_list_name', li: 'item_list_id', lp: 'index', lo: 'location_id',
};
const NUMERIC_ITEM_FIELDS = new Set(['price', 'quantity', 'discount', 'index']);

/** Top-level GA4 wire keys that map to documented event parameters. */
const TOP_LEVEL: Record<string, string> = {
  cu: 'currency', dl: 'page_location', dt: 'page_title', dr: 'page_referrer', uid: 'user_id',
};

export function isGa4Url(url: URL): boolean {
  // Works for google-analytics.com, regional endpoints and server-side GTM on custom domains.
  if (!url.pathname.endsWith('/g/collect')) return false;
  return url.searchParams.get('v') === '2' || (url.searchParams.get('tid') ?? '').startsWith('G-');
}

export function decodeGcs(raw: string | null): ParsedEvent['consentSignal'] {
  // Format: G1<ad_storage><analytics_storage>, each '1' granted, '0' denied, '-' not set.
  if (!raw || !/^G1[01-][01-]$/.test(raw)) return undefined;
  const state = (c: string): SignalState => (c === '1' ? 'granted' : c === '0' ? 'denied' : 'unset');
  return { raw, adStorage: state(raw[2]), analyticsStorage: state(raw[3]) };
}

/**
 * Does a Google request carry a refusal in `gcd`, its newer consent parameter? Google does not document the
 * letters, so they are only ever used in the site's favour: denied by default (p, q) or by an update (m, u).
 */
export function gcdDenied(request: string): boolean {
  if (/[;?&]gcs=G1/.test(request)) return false;
  return /[;?&]gcd=1\d[pqmu]\d[pqmu]/.test(request);
}

export function parseItem(encoded: string): TrackedItem {
  const item: TrackedItem = {};
  for (const part of encoded.split('~')) {
    if (part.length < 2) continue;
    const key = part.slice(0, 2);
    const value = part.slice(2);
    const field = ITEM_KEYS[key];
    if (field) {
      item[field] = NUMERIC_ITEM_FIELDS.has(field) && value !== '' && !Number.isNaN(Number(value)) ? Number(value) : value;
    } else if (/^k\d$/.test(key)) {
      // custom item params come as k0name~v0value pairs; resolved below
      item[`__k${key[1]}`] = value;
    } else if (/^v\d$/.test(key)) {
      item[`__v${key[1]}`] = value;
    }
  }
  for (const k of Object.keys(item)) {
    const m = /^__k(\d)$/.exec(k);
    if (m) {
      const v = item[`__v${m[1]}`];
      item[String(item[k])] = v;
      delete item[`__v${m[1]}`];
      delete item[k];
    }
  }
  return item;
}

function eventFrom(shared: URLSearchParams, own: URLSearchParams): ParsedEvent | null {
  const all = new URLSearchParams(shared);
  own.forEach((v, k) => all.set(k, v));
  const event = all.get('en');
  if (!event) return null;
  const params: Record<string, ParamValue> = {};
  const items: TrackedItem[] = [];
  all.forEach((value, key) => {
    if (key.startsWith('ep.')) params[key.slice(3)] = value;
    else if (key.startsWith('epn.')) params[key.slice(4)] = Number(value);
    else if (TOP_LEVEL[key]) params[TOP_LEVEL[key]] = value;
    else if (/^pr\d+$/.test(key)) items[Number(key.slice(2)) - 1] = parseItem(value);
  });
  return {
    destination: 'ga4',
    event,
    params,
    items: items.length ? items.filter(Boolean) : undefined,
    trackingId: all.get('tid') ?? undefined,
    consentSignal: decodeGcs(all.get('gcs')),
    pageUrl: all.get('dl') ?? undefined,
    // Not documented by Google; seen on every event sent by a command and on none the tag sends by itself.
    explicit: own.get('_ee') === '1' || shared.get('_ee') === '1',
  };
}

/**
 * Parse one GA4 request. A single request can carry several events:
 * shared params live in the URL, and each line of the POST body is one event.
 */
export function parseGa4(url: URL, body?: string | null): ParsedEvent[] {
  const lines = (body ?? '').split('\n').map((l) => l.trim()).filter(Boolean);
  if (lines.length === 0) {
    const e = eventFrom(url.searchParams, new URLSearchParams());
    return e ? [e] : [];
  }
  return lines.map((l) => eventFrom(url.searchParams, new URLSearchParams(l))).filter((e): e is ParsedEvent => e !== null);
}
