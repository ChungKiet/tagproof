import type { ParamValue } from '../types.js';
import { decodeGcs, type ParsedEvent } from './ga4.js';

const HOSTS = /(^|\.)(googleadservices\.com|googleads\.g\.doubleclick\.net|google\.com)$/;
const PATH = /^\/pagead\/(conversion|1p-conversion|viewthroughconversion|1p-user-list)\/(\d+)\/?$/;

/** Google Ads conversion and remarketing tags (gtag `send_to: AW-<id>/<label>`). */
export function isGadsUrl(url: URL): boolean {
  return HOSTS.test(url.hostname) && PATH.test(url.pathname);
}

/** Wire keys that map to the names used in gtag and in tracking plans. */
const KEYS: Record<string, string> = {
  value: 'value', currency_code: 'currency', oid: 'transaction_id', url: 'page_location', label: 'label',
};

export function parseGads(url: URL, body?: string | null): ParsedEvent[] {
  const [, kind, id] = PATH.exec(url.pathname)!;
  const all = new URLSearchParams(url.search);
  if (body && body.includes('=') && !body.startsWith('{')) new URLSearchParams(body).forEach((v, k) => all.set(k, v));
  const label = all.get('label');
  const params: Record<string, ParamValue> = { conversion_id: `AW-${id}` };
  for (const [wire, name] of Object.entries(KEYS)) {
    const v = all.get(wire);
    if (v === null || v === '') continue;
    params[name] = name === 'value' && /^-?\d+(\.\d+)?$/.test(v) ? Number(v) : v;
  }
  return [{
    destination: 'gads',
    // A conversion is identified by its label; a hit without one is a remarketing / page_view ping.
    event: label && (kind === 'conversion' || kind === '1p-conversion') ? label : 'remarketing',
    params,
    trackingId: `AW-${id}`,
    consentSignal: decodeGcs(all.get('gcs')),
    pageUrl: all.get('url') ?? undefined,
  }];
}
