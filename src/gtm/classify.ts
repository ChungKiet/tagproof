/**
 * What a GTM tag does, independent of how it is implemented
 * (built-in tag type, community template, Custom HTML or custom image).
 */
import type { Destination } from '../types.js';
import { bool, mapList, refsIn, strings, value, type Container, type RawTag, type RawTemplate } from './container.js';

export type TagVendor = Exclude<Destination, 'datalayer'> | 'ua' | 'other';

export type TagKind =
  | 'config'        // Google tag / GA4 configuration / pixel base code (init + PageView)
  | 'event'         // sends one or more named events
  | 'conversion'    // Google Ads conversion
  | 'remarketing'   // Google Ads remarketing
  | 'linker'        // Conversion Linker
  | 'consent'       // sets Consent Mode defaults or updates
  | 'unknown';

export type Source = 'builtin' | 'template' | 'html' | 'image';

export interface TagInfo {
  tag: RawTag;
  vendor: TagVendor;
  kind: TagKind;
  source: Source;
  /** Event names sent (GA4 event name, Meta / TikTok event, Google Ads conversion label). */
  events: string[];
  /** Measurement / pixel / conversion ids as written (literal or {{Variable}}). */
  trackingIds: string[];
  /** Parameter names the tag sends, normalised to GA4-style names where there is an equivalent. */
  params: Set<string>;
  /** False when the parameter list could not be read (unknown template), so param checks are skipped. */
  paramsKnown: boolean;
  /** GA4: items/value/currency/transaction_id come from the dataLayer ecommerce object. */
  ecommerceFromDataLayer: boolean;
  /** Meta eventID / TikTok event_id is set. */
  hasEventId: boolean;
  /** Sets Consent Mode defaults (must run on Consent Initialization). */
  setsConsentDefault: boolean;
  /** Code of a Custom HTML tag, or the URL of a custom image tag. */
  code?: string;
  /** Name of the GA4 configuration tag an event tag points to (old-style TAG_REFERENCE). */
  configTagRef?: string;
}

/** Events that represent a completed purchase, per vendor. */
const PURCHASE: Record<string, Set<string>> = {
  ga4: new Set(['purchase']),
  meta: new Set(['Purchase']),
  tiktok: new Set(['CompletePayment', 'PlaceAnOrder', 'Purchase']),
};

export function isPurchase(t: TagInfo): boolean {
  if (t.kind === 'conversion') return true;
  return t.events.some((e) => PURCHASE[t.vendor]?.has(e));
}

export const GA4_ECOMMERCE_EVENTS = new Set([
  'view_item_list', 'select_item', 'view_item', 'add_to_wishlist', 'add_to_cart', 'remove_from_cart', 'view_cart',
  'begin_checkout', 'add_shipping_info', 'add_payment_info', 'purchase', 'refund', 'view_promotion', 'select_promotion',
]);

/** Fields GA4 reads from the dataLayer `ecommerce` object when "Send Ecommerce data" is on. */
const ECOMMERCE_FIELDS = ['items', 'value', 'currency', 'transaction_id', 'shipping', 'tax', 'coupon', 'affiliation'];

function base(tag: RawTag, vendor: TagVendor, kind: TagKind, source: Source): TagInfo {
  return {
    tag, vendor, kind, source, events: [], trackingIds: [], params: new Set(), paramsKnown: true,
    ecommerceFromDataLayer: false, hasEventId: false, setsConsentDefault: false,
  };
}

const vendorOfId = (id: string): TagVendor => (/^G-/i.test(id) ? 'ga4' : /^AW-/i.test(id) ? 'gads' : 'other');

/** The value of a Constant variable when `id` is exactly one {{Variable}} reference, else `id` itself. */
export function resolveConstant(id: string, c: Container): string {
  const refs = refsIn(id);
  if (refs.length !== 1 || id.trim() !== `{{${refs[0]}}}`) return id;
  const v = c.variables.find((x) => x.name === refs[0]);
  return v?.type === 'c' ? value(v.parameter, 'value') ?? id : id;
}

/** Matches a quoted id, a bare id or a {{Variable}} passed as an argument. */
const ARG = String.raw`(?:['"]([^'"]+)['"]|(\{\{[^{}]+\}\})|([^'",)\s]+))`;
const argOf = (m: RegExpMatchArray, from: number) => m[from] ?? m[from + 1] ?? m[from + 2];

// ---------- Custom HTML ----------

/** The `{...}` object literal that starts at or after `from`, balanced by braces (good enough for tag code). */
function objectAfter(code: string, from: number, limit = 400): string {
  const open = code.indexOf('{', from);
  const close = code.indexOf(')', from);
  if (open < 0 || (close >= 0 && close < open) || open - from > limit) return '';
  let depth = 0;
  for (let i = open; i < code.length; i++) {
    if (code[i] === '{') depth++;
    else if (code[i] === '}' && --depth === 0) return code.slice(open, i + 1);
  }
  return '';
}

/** The first two object arguments of a call, e.g. fbq('track', 'Purchase', {data}, {eventID}). */
function callObjects(after: string): [string, string] {
  const first = objectAfter(after, 0);
  if (!first) return ['', ''];
  return [first, objectAfter(after, after.indexOf(first) + first.length)];
}

/** Keys of an object literal; GTM {{Variable}} references inside it are ignored. */
const keysOf = (obj: string) =>
  new Set([...obj.replace(/\{\{[^{}]*\}\}/g, '0').matchAll(/["']?([A-Za-z_][\w]*)["']?\s*:/g)].map((m) => m[1]));

function fromHtml(tag: RawTag, code: string, resolve: (id: string) => string): TagInfo {
  const found: TagInfo[] = [];
  const add = (vendor: TagVendor, kind: TagKind) => {
    let t = found.find((f) => f.vendor === vendor && f.kind === kind);
    if (!t) found.push((t = base(tag, vendor, kind, 'html')));
    return t;
  };

  for (const m of code.matchAll(new RegExp(String.raw`fbq\(\s*['"]init['"]\s*,\s*${ARG}`, 'g'))) add('meta', 'config').trackingIds.push(argOf(m, 1));
  for (const m of code.matchAll(/fbq\(\s*['"](track|trackCustom)['"]\s*,\s*['"]([^'"]+)['"]/g)) {
    const kind = m[2] === 'PageView' && found.some((f) => f.vendor === 'meta' && f.kind === 'config') ? 'config' : 'event';
    const t = add('meta', kind);
    t.events.push(m[2]);
    const objs = callObjects(code.slice(m.index! + m[0].length));
    for (const k of keysOf(objs[0])) t.params.add(k);
    if (/eventID\s*:/.test(objs.join(''))) t.hasEventId = true;
  }

  for (const m of code.matchAll(new RegExp(String.raw`ttq\.load\(\s*${ARG}`, 'g'))) add('tiktok', 'config').trackingIds.push(argOf(m, 1));
  if (/ttq\.page\(\s*\)/.test(code)) add('tiktok', 'config').events.push('Pageview');
  for (const m of code.matchAll(/ttq\.track\(\s*['"]([^'"]+)['"]/g)) {
    const t = add('tiktok', 'event');
    t.events.push(m[1]);
    const objs = callObjects(code.slice(m.index! + m[0].length));
    for (const k of keysOf(objs[0])) t.params.add(k);
    if (/event_id\s*:/.test(objs.join(''))) t.hasEventId = true;
  }

  for (const m of code.matchAll(new RegExp(String.raw`gtag\(\s*['"]config['"]\s*,\s*${ARG}`, 'g'))) {
    const id = argOf(m, 1);
    add(vendorOfId(resolve(id)), 'config').trackingIds.push(id);
  }
  for (const m of code.matchAll(/gtag\(\s*['"]event['"]\s*,\s*['"]([^'"]+)['"]/g)) {
    const obj = objectAfter(code, m.index! + m[0].length);
    const sendTo = /send_to['"]?\s*:\s*['"](AW-\d+)\/([^'"]+)['"]/.exec(obj);
    if (sendTo) {
      const t = add('gads', 'conversion');
      t.events.push(sendTo[2]);
      t.trackingIds.push(sendTo[1]);
      for (const k of keysOf(obj)) t.params.add(k);
    } else {
      const t = add('ga4', 'event');
      t.events.push(m[1]);
      for (const k of keysOf(obj)) t.params.add(k);
    }
  }
  if (/gtag\(\s*['"]consent['"]\s*,\s*['"]default['"]/.test(code)) add('other', 'consent').setsConsentDefault = true;
  else if (/gtag\(\s*['"]consent['"]\s*,\s*['"]update['"]/.test(code)) add('other', 'consent');

  // Meta and TikTok call the item list "contents".
  for (const f of found) if (f.params.has('contents')) f.params.add('items');
  if (!found.length) return { ...base(tag, 'other', 'unknown', 'html'), code };
  // A tag that does several things is reported as its most specific part (events before base code).
  const order: TagKind[] = ['conversion', 'event', 'config', 'consent'];
  found.sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind));
  const main = found[0];
  for (const other of found.slice(1)) {
    if (other.vendor === main.vendor) main.trackingIds.push(...other.trackingIds);
    if (other.setsConsentDefault) main.setsConsentDefault = true;
  }
  return { ...main, code };
}

// ---------- community templates ----------

function templateOf(tag: RawTag, templates: RawTemplate[]): RawTemplate | undefined {
  // Template tags have type "cvt_<containerId>_<templateId>" (or "cvt_<templateId>").
  return templates.find((t) => tag.type === `cvt_${t.templateId}` || tag.type.endsWith(`_${t.templateId}`));
}

function fromTemplate(tag: RawTag, template: RawTemplate | undefined): TagInfo {
  const text = `${template?.name ?? ''} ${template?.galleryReference?.owner ?? ''} ${template?.galleryReference?.repository ?? ''} ${template?.templateData ?? ''}`.toLowerCase();
  const p = tag.parameter;
  if (/setdefaultconsentstate|consent mode/.test(text)) {
    const t = base(tag, 'other', 'consent', 'template');
    t.setsConsentDefault = /setdefaultconsentstate/.test(text) || /default/.test(value(p, 'command') ?? 'default');
    return t;
  }
  const vendor: TagVendor = /facebook|fbq|meta pixel/.test(text) ? 'meta' : /tiktok|ttq/.test(text) ? 'tiktok' : 'other';
  const event = ['standardEventName', 'customEventName', 'event', 'eventName', 'event_name']
    .map((k) => value(p, k))
    .find((v) => v && !['standard', 'custom', 'Standard', 'Custom'].includes(v));
  const t = base(tag, vendor, event ? 'event' : 'config', 'template');
  if (event) t.events.push(event);
  const id = ['pixelId', 'pixel_id', 'pixelCode', 'pixel_code', 'id'].map((k) => value(p, k)).find(Boolean);
  if (id) t.trackingIds.push(id);
  t.hasEventId = strings(p).some(([k, v]) => /(^|\.)event_?id$/i.test(k) && v.trim() !== '');
  const props = ['objectPropertyList', 'parameters', 'properties', 'eventParameters']
    .flatMap((k) => mapList(p, k))
    .map((r) => r.name ?? r.key ?? r.parameter)
    .filter((n): n is string => !!n);
  props.forEach((n) => t.params.add(n));
  if (t.params.has('contents')) t.params.add('items');
  t.paramsKnown = props.length > 0;
  if (vendor === 'meta' && event === 'PageView') t.kind = 'config';
  return t;
}

// ---------- entry point ----------

export function classify(tag: RawTag, c: Container): TagInfo {
  const p = tag.parameter;
  switch (tag.type) {
    case 'googtag': {
      const id = value(p, 'tagId') ?? '';
      const t = base(tag, vendorOfId(resolveConstant(id, c)), 'config', 'builtin');
      if (id) t.trackingIds.push(id);
      return t;
    }
    case 'gaawc': {
      const t = base(tag, 'ga4', 'config', 'builtin');
      const id = value(p, 'measurementId');
      if (id) t.trackingIds.push(id);
      return t;
    }
    case 'gaawe': {
      const t = base(tag, 'ga4', 'event', 'builtin');
      const name = value(p, 'eventName');
      if (name) t.events.push(name);
      const override = value(p, 'measurementIdOverride');
      const ref = p?.find((x) => x.key === 'measurementId');
      if (override) t.trackingIds.push(override);
      else if (ref?.type === 'TAG_REFERENCE' && ref.value) t.configTagRef = ref.value;
      else if (ref?.value) t.trackingIds.push(ref.value);
      for (const row of mapList(p, 'eventParameters')) if (row.name) t.params.add(row.name);
      if (bool(p, 'sendEcommerceData')) {
        t.ecommerceFromDataLayer = true;
        ECOMMERCE_FIELDS.forEach((f) => t.params.add(f));
      }
      if (value(p, 'eventSettingsVariable')) t.paramsKnown = false; // parameters come from a settings variable
      return t;
    }
    case 'awct': {
      const t = base(tag, 'gads', 'conversion', 'builtin');
      const id = value(p, 'conversionId');
      if (id) t.trackingIds.push(/^AW-/i.test(id) ? id : `AW-${id}`);
      const label = value(p, 'conversionLabel');
      if (label) t.events.push(label);
      if (value(p, 'orderId')) t.params.add('transaction_id');
      if (value(p, 'conversionValue')) t.params.add('value');
      if (value(p, 'currencyCode')) t.params.add('currency');
      return t;
    }
    case 'sp': {
      const t = base(tag, 'gads', 'remarketing', 'builtin');
      const id = value(p, 'conversionId');
      if (id) t.trackingIds.push(/^AW-/i.test(id) ? id : `AW-${id}`);
      return t;
    }
    case 'gclidw':
      return base(tag, 'gads', 'linker', 'builtin');
    case 'ua':
      return base(tag, 'ua', 'event', 'builtin');
    case 'html':
      return fromHtml(tag, value(p, 'html') ?? '', (id) => resolveConstant(id, c));
    case 'img': {
      const url = value(p, 'url') ?? '';
      const t = base(tag, /facebook\.com\/tr/.test(url) ? 'meta' : /googleadservices|doubleclick/.test(url) ? 'gads' : 'other', 'unknown', 'image');
      return { ...t, code: url };
    }
    default:
      if (tag.type.startsWith('cvt_')) return fromTemplate(tag, templateOf(tag, c.templates));
      return base(tag, 'other', 'unknown', 'builtin');
  }
}
