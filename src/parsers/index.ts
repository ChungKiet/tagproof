import type { VendorDestination } from '../types.js';
import { isGa4Url, parseGa4, type ParsedEvent } from './ga4.js';
import { isGadsUrl, parseGads } from './gads.js';
import { isMetaUrl, parseMeta } from './meta.js';
import { isTikTokUrl, parseTikTok } from './tiktok.js';

export type { ParsedEvent } from './ga4.js';
export { parseGa4, parseItem, decodeGcs } from './ga4.js';
export { parseMeta } from './meta.js';
export { parseTikTok } from './tiktok.js';
export { parseGads } from './gads.js';

const VENDORS: [(u: URL) => boolean, (u: URL, body?: string | null) => ParsedEvent[], VendorDestination][] = [
  [isGa4Url, parseGa4, 'ga4'],
  [isMetaUrl, parseMeta, 'meta'],
  [isTikTokUrl, parseTikTok, 'tiktok'],
  [isGadsUrl, parseGads, 'gads'],
];

export function isTrackingUrl(raw: string | URL): boolean {
  try {
    const url = typeof raw === 'string' ? new URL(raw) : raw;
    return VENDORS.some(([is]) => is(url));
  } catch {
    return false;
  }
}

/** The tool a request goes to, whether or not its events can be read. */
export function vendorOf(url: string): VendorDestination | undefined {
  const u = new URL(url);
  return VENDORS.find(([is]) => is(u))?.[2];
}

/** Turn one network request into zero or more analytics events. */
export function parseRequest(rawUrl: string, body?: string | null): ParsedEvent[] {
  let url: URL;
  try { url = new URL(rawUrl); } catch { return []; }
  const vendor = VENDORS.find(([is]) => is(url));
  return vendor ? vendor[1](url, body) : [];
}
