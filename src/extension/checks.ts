/** What the extension keeps of each tracking request, and what it can tell is wrong from them. Pure. */
import { EVENTS, SHOP_VENDORS } from '../audit/events.js';
import { parseRequest } from '../parsers/index.js';
import { hitFields } from '../rules/privacy.js';
import type { Hit, ParamValue, TrackedItem, VendorDestination } from '../types.js';
import { EMAIL_RE, mask, safeDecode } from '../util.js';
import { VENDOR_NAME } from '../vendors.js';

export interface LiveHit {
  id: string;
  /** Chrome's id of the request, to mark it as blocked later. */
  requestId: string;
  at: number;
  /** Which page load it belongs to. */
  load: number;
  page: string;
  destination: VendorDestination;
  event: string;
  params: Record<string, ParamValue>;
  items?: TrackedItem[];
  trackingId?: string;
  consent?: { ads: string; analytics: string };
  /** Fields that carry an email address, with the value masked. */
  personal: { field: string; value: string }[];
  /** An ad blocker, or the network, stopped it. */
  blocked?: boolean;
}

export interface LiveFinding { id: string; severity: 'error' | 'warning'; title: string; detail: string; hits: string[] }

export function toLiveHits(r: { requestId: string; url: string; body: string | null; at: number; load: number; page: string }): LiveHit[] {
  return parseRequest(r.url, r.body).map((e, i) => {
    const fields = hitFields({ request: { url: r.url, method: '', body: r.body ?? undefined } } as Hit);
    const personal = fields.flatMap(([field, raw]) => {
      const email = safeDecode(raw).match(EMAIL_RE)?.[0];
      return email ? [{ field, value: mask(email) }] : [];
    });
    return {
      id: `${r.requestId}.${i}`, requestId: r.requestId, at: r.at, load: r.load, page: clean(e.pageUrl ?? r.page),
      destination: e.destination as VendorDestination, event: e.event, params: hide(e.params), items: hide(e.items), trackingId: e.trackingId,
      consent: e.consentSignal && { ads: e.consentSignal.adStorage, analytics: e.consentSignal.analyticsStorage }, personal,
    };
  });
}

/** Addresses found in the data are masked before anything is stored. */
const clean = (s: string) => (safeDecode(s).search(EMAIL_RE) < 0 ? s : safeDecode(s).replace(EMAIL_RE, (m) => mask(m)));
function hide<T>(v: T): T {
  if (typeof v === 'string') return clean(v) as T;
  if (Array.isArray(v)) return v.map(hide) as T;
  if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, hide(x)])) as T;
  return v;
}

const PURCHASE: Record<string, string> = { ga4: 'purchase', meta: 'Purchase', tiktok: 'CompletePayment' };
const isPurchase = (h: LiveHit) => h.event === PURCHASE[h.destination] || (h.destination === 'tiktok' && /^(Purchase|PlaceAnOrder)$/.test(h.event));
const isShopEvent = (h: LiveHit) => isPurchase(h) || SHOP_VENDORS.some((v) => v === h.destination && Object.entries(EVENTS[v]).some(([stage, e]) => stage !== 'page' && e === h.event));

/** Two copies this close together come from two tags or a tag that runs twice, not from a visitor who clicks again. */
const TWICE_MS = 2000;

const signature = (h: LiveHit) => JSON.stringify([h.destination, h.trackingId, h.event, h.page,
  Object.entries(h.params).filter(([k]) => !k.startsWith('_') && k !== 'engagement_time_msec').sort(([a], [b]) => (a < b ? -1 : 1)), h.items ?? null]);

export function review(hits: LiveHit[]): LiveFinding[] {
  const out = new Map<string, LiveFinding>();
  const add = (f: Omit<LiveFinding, 'hits'>, ...ids: string[]) => {
    const old = out.get(f.id);
    if (old) old.hits.push(...ids.filter((i) => !old.hits.includes(i)));
    else out.set(f.id, { ...f, hits: ids });
  };
  hits.forEach((h, i) => {
    const tool = VENDOR_NAME[h.destination];
    const before = hits.slice(0, i);
    for (const p of h.personal) {
      add({ id: `personal|${h.destination}|${p.field}`, severity: 'error', title: `${tool} receives an email address`, detail: `The field "${p.field}" contains ${p.value}. The terms of these tools forbid it. Remove it from the page address or from the tag.` }, h.id);
    }
    const order = h.params.transaction_id;
    if (isPurchase(h) && order !== undefined && order !== '') {
      const first = before.find((o) => isPurchase(o) && o.destination === h.destination && o.trackingId === h.trackingId && o.params.transaction_id === order);
      if (first) add({ id: `order|${h.destination}|${order}`, severity: 'error', title: `${tool} gets the same order more than once`, detail: `Order ${order} was sent again. Send the purchase once, also when the confirmation page is reloaded.` }, first.id, h.id);
    }
    // Google Ads sends one conversion to several of its own addresses: copies are normal there.
    const twin = h.destination === 'gads' ? undefined : before.find((o) => o.load === h.load && h.at - o.at < TWICE_MS && signature(o) === signature(h));
    if (twin && !(isPurchase(h) && order)) {
      add({ id: `twice|${h.destination}|${h.event}`, severity: 'error', title: `${tool} gets "${h.event}" twice`, detail: 'Two identical events arrived within two seconds. Usually the tag is installed in two places, for example in the theme and in Google Tag Manager.' }, twin.id, h.id);
    }
    const { value, currency } = h.params;
    if (h.destination !== 'gads' && isShopEvent(h)) {
      if (value !== undefined && (currency === undefined || currency === '')) {
        add({ id: `currency|${h.destination}|${h.event}`, severity: 'error', title: `${tool} "${h.event}" has a value but no currency`, detail: 'The tool cannot use the amount. Add the currency, for example EUR.' }, h.id);
      }
      if (value !== undefined && typeof value !== 'number') {
        add({ id: `number|${h.destination}|${h.event}`, severity: 'warning', title: `${tool} "${h.event}" sends its value as text`, detail: `It sent ${JSON.stringify(value)}. Send a plain number, for example 29.9.` }, h.id);
      }
      if (isPurchase(h) && value === undefined) {
        add({ id: `value|${h.destination}`, severity: 'error', title: `${tool} gets a purchase without an amount`, detail: 'Revenue and return on ad spend cannot be calculated. Add value and currency.' }, h.id);
      }
      if (h.destination === 'ga4' && isPurchase(h) && !order) {
        add({ id: 'orderid', severity: 'error', title: 'GA4 gets a purchase without an order number', detail: 'Without transaction_id, GA4 cannot drop repeats.' }, h.id);
      }
      const ids = h.params.content_ids ?? h.params.contents ?? h.params.content_id;
      if (!h.items?.length && !(Array.isArray(ids) ? ids.length : ids) && !(h.destination === 'meta' && h.event === 'InitiateCheckout')) {
        add({ id: `items|${h.destination}|${h.event}`, severity: 'warning', title: `${tool} "${h.event}" does not say which product`, detail: h.destination === 'ga4' ? 'Add the items list, or product reports stay empty.' : 'Add content_ids, or catalogue ads cannot use the event.' }, h.id);
      }
    }
  });
  return [...out.values()].sort((a, b) => Number(a.severity === 'warning') - Number(b.severity === 'warning'));
}

/** Hosts where every customer has a subdomain: permission is asked for the one shop only. */
const SHARED = /\.(myshopify\.com|myharavan\.com|mysapo\.net|wixsite\.com|webflow\.io|github\.io|vercel\.app|netlify\.app|pages\.dev|web\.app|herokuapp\.com)$/;

/** Match patterns for a site and its subdomains (a tagging server is often on one). */
export function originsOf(pageUrl: string): { host: string; origins: string[] } | null {
  let u: URL;
  try { u = new URL(pageUrl); } catch { return null; }
  if (!/^https?:$/.test(u.protocol) || !u.hostname) return null;
  const h = u.hostname;
  if (/^[\d.]+$|^\[|^[^.]+$/.test(h)) return { host: h, origins: [`*://${h}/*`] };
  const parts = h.split('.');
  const keep = SHARED.test(h) ? parts.length : parts.length > 2 && parts.at(-1)!.length === 2 && /^(com?|net|org|gov|edu|ac|gob|or|ne)$/.test(parts.at(-2)!) ? 3 : 2;
  const base = parts.slice(-keep).join('.');
  return { host: h, origins: [`*://*.${base}/*`] };
}

/** Rebuild the text of a request from what chrome.webRequest gives. */
export function bodyText(b?: { raw?: { bytes?: ArrayBuffer }[]; formData?: Record<string, string[]> } | null): string | null {
  if (b?.formData) {
    const q = new URLSearchParams();
    for (const [k, vs] of Object.entries(b.formData)) for (const v of vs) q.append(k, String(v));
    return q.toString();
  }
  const parts = (b?.raw ?? []).flatMap((r) => (r.bytes ? [r.bytes] : []));
  if (!parts.length) return null;
  const dec = new TextDecoder();
  return parts.map((p) => dec.decode(p, { stream: true })).join('') + dec.decode();
}
