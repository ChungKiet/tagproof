/**
 * Marketing tools that TagProof recognises by their hit URL but does not parse. An audit lists them and checks
 * that they respect the cookie banner, and it answers their hits locally so an audit leaves no data in these tools.
 */
import { gcdDenied } from '../parsers/ga4.js';

export type TrackerCategory = 'analytics' | 'ads' | 'session' | 'email';

export interface Tracker {
  key: string;
  name: string;
  category: TrackerCategory;
  /** Matched against `host/path` of a request. Only hits, never the library itself. */
  hit: RegExp;
  /** Blocked but not reported: side requests of Google tags, whose main hit is already parsed. */
  silent?: boolean;
  /** Does this request itself say that the visitor refused (Consent Mode)? Then it is allowed, and not reported. */
  refused?: (url: string, body: string) => boolean;
  /** This tool can count without recognising anybody: it only tracks a visitor when one of its cookies is stored. */
  cookie?: RegExp;
}

export const TRACKERS: Tracker[] = [
  { key: 'google_side', name: 'Google (side requests)', category: 'ads', silent: true,
    hit: /^(stats\.g\.doubleclick\.net\/|(www\.)?google\.[a-z.]+\/(ccm\/|ads\/ga-audiences|rmkt\/collect|pagead\/|measurement\/|gmp\/)|ad\.doubleclick\.net\/ccm\/|adservice\.google\.com\/|(www\.)?googleadservices\.com\/|googleads\.g\.doubleclick\.net\/|(www\.)?googletagmanager\.com\/(a|td)$|pagead2\.googlesyndication\.com\/(ccm|pagead)\/)/ },
  { key: 'floodlight', name: 'Google Campaign Manager (Floodlight)', category: 'ads', hit: /(^|\.)(fls|ad)\.doubleclick\.net\/(activity|ddm\/)/,
    refused: (url, body) => /[;?&]gcs=G10/.test(`${url}&${body}`) || gcdDenied(`${url}&${body}`) },
  // Shopify and Haravan count visits themselves. Some of these requests are technical, so only their cookies are evidence.
  { key: 'shopify', name: 'Shopify analytics', category: 'analytics', silent: true, hit: /^monorail-edge\.shopifysvc\.com\// },
  { key: 'haravan', name: 'Haravan analytics', category: 'analytics', silent: true, hit: /^stats\.hstatic\.net\/analytics/ },
  { key: 'ua', name: 'Universal Analytics (retired by Google)', category: 'analytics', hit: /(^|\.)google-analytics\.com\/([jr]\/)?collect$/ },
  { key: 'bing', name: 'Microsoft Ads (UET)', category: 'ads', hit: /^bat\.bing\.(com|net)\/actionp?\//,
    // asc: ad_storage consent, G(ranted) or D(enied).
    refused: (url) => /[?&]asc=D/.test(url) },
  { key: 'clarity', name: 'Microsoft Clarity', category: 'session', hit: /(^|\.)clarity\.ms\/(collect|c\.gif)/, cookie: /^_clck$/ },
  { key: 'hotjar', name: 'Hotjar', category: 'session', hit: /^(in|ws|surveystats|metrics|content|events)[\w-]*\.hotjar\.(com|io)\// },
  { key: 'fullstory', name: 'FullStory', category: 'session', hit: /^(rs|edge)\.fullstory\.com\/(rec|s\/page)/ },
  { key: 'linkedin', name: 'LinkedIn Insight', category: 'ads', hit: /^px\d?\.ads\.linkedin\.com\// },
  { key: 'pinterest', name: 'Pinterest Tag', category: 'ads', hit: /^ct\.pinterest\.com\/(v3|user|md)/ },
  { key: 'snap', name: 'Snap Pixel', category: 'ads', hit: /^tr\d?\.snapchat\.com\// },
  { key: 'x', name: 'X (Twitter) Pixel', category: 'ads', hit: /^(analytics\.twitter\.com|analytics\.x\.com|t\.co)\/(1\/)?i\/adsct/ },
  { key: 'reddit', name: 'Reddit Pixel', category: 'ads', hit: /^alb\.reddit\.com\//, refused: (url) => /[?&]opt_out=1/.test(url) },
  { key: 'criteo', name: 'Criteo', category: 'ads', hit: /^(sslwidget|widget|dis|gum)[\w.-]*\.criteo\.com\/(event|dis|sync)/ },
  { key: 'taboola', name: 'Taboola', category: 'ads', hit: /^trc(-events)?\.taboola\.com\// },
  { key: 'outbrain', name: 'Outbrain', category: 'ads', hit: /^tr\.outbrain\.com\// },
  { key: 'klaviyo', name: 'Klaviyo', category: 'email', hit: /^(a|a-forms|static-tracking|telemetrics)\.klaviyo\.com\/(client\/(events|profiles)|api\/(track|identify)|onsite\/track|v1\/metric)/ },
  { key: 'hubspot', name: 'HubSpot', category: 'email', hit: /^track[\w-]*\.hubspot\.com\// },
  { key: 'mixpanel', name: 'Mixpanel', category: 'analytics', hit: /^api[\w-]*\.mixpanel\.com\/(track|engage)/ },
  { key: 'amplitude', name: 'Amplitude', category: 'analytics', hit: /^api\d?(\.eu)?\.amplitude\.com\// },
  { key: 'segment', name: 'Segment', category: 'analytics', hit: /^api\.segment\.(io|com)\/v1\/(t|p|i|track|page|identify|batch)/ },
  { key: 'yandex', name: 'Yandex Metrica', category: 'analytics', hit: /^mc\.yandex\.(ru|com)\/(watch|webvisor)/ },
  { key: 'heap', name: 'Heap', category: 'analytics', hit: /^heapanalytics\.com\/(h|api\/track)$/ },
  { key: 'posthog', name: 'PostHog', category: 'analytics', hit: /^(us|eu|app)(\.i)?\.posthog\.com\/(e|s|i\/v0\/e|batch|capture)\/?$/ },
  { key: 'contentsquare', name: 'Contentsquare', category: 'session', hit: /^[ck][\w-]*(\.\w+)?\.contentsquare\.net\/(v2\/)?(pageview|recording|events)/ },
  { key: 'amazon', name: 'Amazon Ads', category: 'ads', hit: /^(s|aax[\w-]*)\.amazon-adsystem\.com\/(s\/)?iu3/ },
  { key: 'tradedesk', name: 'The Trade Desk', category: 'ads', hit: /^insight\.adsrvr\.org\/track\// },
  { key: 'spotify', name: 'Spotify Pixel', category: 'ads', hit: /^pixels\.spotify\.com\/v1\/ingest/ },
  { key: 'openai', name: 'OpenAI Ads pixel', category: 'ads', hit: /^bzr\.openai\.com\/v1\/sdk\/events/ },
  { key: 'sixsense', name: '6sense', category: 'ads', hit: /^b\.6sc\.co\/v1\/beacon/ },
  { key: 'matomo', name: 'Matomo', category: 'analytics', hit: /\/(matomo|piwik)\.php$/, cookie: /^_pk_id/ },
  { key: 'adobe', name: 'Adobe Analytics', category: 'analytics', hit: /\/b\/ss\/[^/]+\// },
];

export function trackerOf(url: URL): Tracker | undefined {
  const target = url.hostname + url.pathname;
  return TRACKERS.find((t) => t.hit.test(target));
}

/** Does the tool recognise this visitor, given the names of the cookies in the browser? */
export const recognises = (key: string, cookies: string[]): boolean => {
  const re = TRACKERS.find((t) => t.key === key)?.cookie;
  return !re || cookies.some((c) => re.test(c));
};

export const trackerName = (key: string): string => TRACKERS.find((t) => t.key === key)?.name ?? key;

/** First-party cookies that identify a visitor for analytics or ads. Needs consent in the EU and the UK. */
const COOKIES: [RegExp, string][] = [
  [/^(_ga|_ga_[A-Z0-9]+|_gid|_gat.*)$/, 'Google Analytics'],
  [/^(_gcl_(au|aw|dc|gb|gs))$/, 'Google Ads'],
  [/^_fb[pc]$/, 'Meta Pixel'],
  [/^(_ttp|_tt_enable_cookie|ttcsid.*)$/, 'TikTok Pixel'],
  [/^_uet(sid|vid)$/, 'Microsoft Ads'],
  [/^_cl(ck|sk)$/, 'Microsoft Clarity'],
  [/^_hj(SessionUser|Session|id).*$/i, 'Hotjar'],
  [/^_pin_unauth$/, 'Pinterest Tag'],
  [/^_scid(_r)?$/, 'Snap Pixel'],
  [/^_rdt_uuid$/, 'Reddit Pixel'],
  [/^__hstc$|^hubspotutk$/, 'HubSpot'],
  [/^__kla_id$/, 'Klaviyo'],
  [/^_ym_(uid|d)$/, 'Yandex Metrica'],
  [/^_pk_id/, 'Matomo'],
  [/^mp_.*_mixpanel$/, 'Mixpanel'],
  [/^_shopify_(y|s|analytics|marketing)$/, 'Shopify analytics'],
  [/^_twpid$/, 'X (Twitter) Pixel'],
  [/^li_fat_id$/, 'LinkedIn Insight'],
  [/^ajs_(anonymous|user)_id$/, 'Segment'],
  [/^AMP_[0-9a-f]{10}$|^amplitude_id/, 'Amplitude'],
  [/^_hp2_id\./, 'Heap'],
  [/^ph_.*_posthog$/, 'PostHog'],
  [/^_cs_id$/, 'Contentsquare'],
  [/^_ce\.s$/, 'Crazy Egg'],
  [/^_vwo_uuid(_v2)?$/, 'VWO'],
  [/^__obref$/, 'OpenAI Ads pixel'],
  [/^_gd_s?visitor$/, '6sense'],
];

export function cookieOwner(name: string): string | undefined {
  return COOKIES.find(([re]) => re.test(name))?.[1];
}

/** Part of a host that belongs to one owner: shop.example.co.uk → example.co.uk. Good enough to tell own from foreign. */
export function ownerOf(host: string): string {
  const p = host.split('.');
  const two = p.length > 2 && /^(com?|net|org|gov|edu|ac)$/.test(p[p.length - 2]) && p[p.length - 1].length === 2;
  return p.slice(two ? -3 : -2).join('.');
}

/** Consent tools must run before the choice, and payment, captcha, map and font services are not trackers. */
const NOT_JUDGED = /(^|\.)(usercentrics\.eu|cookiebot\.com|cookielaw\.org|onetrust\.com|axept\.io|cookieyes\.com|didomi\.io|iubenda\.com|osano\.com|trustarc\.com|termly\.io|privacy-mgmt\.com|ketchcdn\.com|ketchjs\.com|transcend\.io|transcend-cdn\.com|cookiehub\.(net|eu)|gstatic\.com|googleapis\.com|recaptcha\.net|hcaptcha\.com|stripe\.(com|network)|paypal\.com|paypalobjects\.com|shopifysvc\.com|shopify\.com|sentry\.io|nr-data\.net|cloudflareinsights\.com|accounts\.google\.com)$/;

/**
 * Does this request look like it reports a visit to somebody TagProof does not know? Used only to name the server
 * in the report's list of what was not judged, never as a finding.
 */
export function unknownReceiver(url: URL, type: string, method: string, siteHost: string): string | null {
  if (!/^https?:$/.test(url.protocol) || ownerOf(url.hostname) === ownerOf(siteHost) || NOT_JUDGED.test(url.hostname)) return null;
  const beacon = type === 'ping' || (/^(fetch|xhr)$/.test(type) && method === 'POST')
    || (type === 'image' && url.search.length > 30 && !/\.(png|jpe?g|webp|svg|avif|ico)$/i.test(url.pathname));
  return beacon ? url.hostname : null;
}
