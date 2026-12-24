import type { ParamValue, TrackedItem } from '../types.js';
import type { ParsedEvent } from './ga4.js';

/** TikTok Pixel posts JSON to analytics.tiktok.com/api/v2/pixel (single event) or .../pixel/batch. */
export function isTikTokUrl(url: URL): boolean {
  return /(^|\.)tiktok\.com$/.test(url.hostname) && /^\/api\/v2\/pixel(\/(batch|act|track))?\/?$/.test(url.pathname);
}

type Json = Record<string, unknown>;
const isObj = (v: unknown): v is Json => typeof v === 'object' && v !== null && !Array.isArray(v);

function item(c: unknown): TrackedItem | null {
  if (!isObj(c)) return null;
  const out: TrackedItem = {};
  const map: Record<string, string> = {
    content_id: 'item_id', content_name: 'item_name', content_category: 'item_category',
    brand: 'item_brand', price: 'price', quantity: 'quantity',
  };
  for (const [k, v] of Object.entries(c)) {
    if (typeof v === 'string' || typeof v === 'number') out[map[k] ?? k] = v;
  }
  return out;
}

function one(e: Json): ParsedEvent | null {
  const event = typeof e.event === 'string' ? e.event : null;
  if (!event) return null;
  const context = isObj(e.context) ? e.context : {};
  const props = isObj(e.properties) ? e.properties : {};
  const params: Record<string, ParamValue> = {};
  for (const [k, v] of Object.entries(props)) {
    if (k !== 'contents') params[k] = v as ParamValue;
  }
  const user = isObj(context.user) ? context.user : {};
  const matchKeys = Object.keys(user).filter((k) => ['email', 'phone_number', 'external_id'].includes(k));
  if (matchKeys.length) params.__user_data_keys = matchKeys;
  const contents = Array.isArray(props.contents) ? props.contents.map(item).filter((i): i is TrackedItem => i !== null) : undefined;
  const pixel = isObj(context.pixel) ? context.pixel : {};
  const page = isObj(context.page) ? context.page : {};
  return {
    destination: 'tiktok',
    event,
    params,
    items: contents,
    trackingId: typeof pixel.code === 'string' ? pixel.code : undefined,
    eventId: typeof e.event_id === 'string' && e.event_id ? e.event_id : undefined,
    pageUrl: typeof page.url === 'string' ? page.url : undefined,
  };
}

export function parseTikTok(_url: URL, body?: string | null): ParsedEvent[] {
  if (!body) return [];
  let data: unknown;
  try { data = JSON.parse(body); } catch { return []; }
  const events = isObj(data) && Array.isArray(data.batch) ? data.batch : [data];
  return events.filter(isObj).map(one).filter((e): e is ParsedEvent => e !== null);
}
