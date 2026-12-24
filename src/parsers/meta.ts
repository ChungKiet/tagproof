import type { ParamValue } from '../types.js';
import type { ParsedEvent } from './ga4.js';

export function isMetaUrl(url: URL): boolean {
  return /(^|\.)facebook\.com$/.test(url.hostname) && /^\/tr\/?$/.test(url.pathname);
}

function coerce(value: string): ParamValue {
  if (/^-?\d+(\.\d+)?$/.test(value)) return Number(value);
  if (/^[[{]/.test(value)) {
    try { return JSON.parse(value) as ParamValue; } catch { /* keep string */ }
  }
  return value;
}

/** Parse a Meta Pixel hit (GET query string or url-encoded POST body). */
export function parseMeta(url: URL, body?: string | null): ParsedEvent[] {
  const all = new URLSearchParams(url.search);
  if (body && !body.startsWith('--') && body.includes('=')) {
    new URLSearchParams(body).forEach((v, k) => all.set(k, v));
  }
  const event = all.get('ev');
  if (!event) return [];
  const params: Record<string, ParamValue> = {};
  all.forEach((value, key) => {
    const m = /^cd\[(.+)\]$/.exec(key);
    if (m) params[m[1]] = coerce(value);
  });
  const hashedUserData = [...all.keys()].filter((k) => k.startsWith('ud['));
  if (hashedUserData.length) params.__user_data_keys = hashedUserData;
  return [{
    destination: 'meta',
    event,
    params,
    trackingId: all.get('id') ?? undefined,
    eventId: all.get('eid') ?? undefined,
    pageUrl: all.get('dl') ?? undefined,
  }];
}
