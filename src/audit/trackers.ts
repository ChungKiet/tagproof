/**
 * Marketing tools that TagProof recognises by their hit URL but does not parse. An audit lists them and checks
 * that they respect the cookie banner, and it answers their hits locally so an audit leaves no data behind.
 */
export type TrackerCategory = 'analytics' | 'ads' | 'session' | 'email';

export interface Tracker {
  key: string;
  name: string;
  category: TrackerCategory;
  /** Matched against `host/path` of a request. Only hits, never the library itself. */
  hit: RegExp;
  /** Blocked but not reported: side requests of Google tags, whose main hit is already parsed. */
  silent?: boolean;
}

export const TRACKERS: Tracker[] = [
  { key: 'google_side', name: 'Google (side requests)', category: 'ads', silent: true,
    hit: /^(stats\.g\.doubleclick\.net\/|(www\.)?google\.[a-z.]+\/(ccm\/collect|ads\/ga-audiences|rmkt\/collect|pagead\/)|(www\.)?googleadservices\.com\/|googleads\.g\.doubleclick\.net\/|(www\.)?googletagmanager\.com\/(a|td)$|pagead2\.googlesyndication\.com\/(ccm|pagead)\/)/ },
  { key: 'floodlight', name: 'Google Campaign Manager (Floodlight)', category: 'ads', silent: true, hit: /(^|\.)(fls|ad)\.doubleclick\.net\/(activity|ddm\/)/ },
  { key: 'ua', name: 'Universal Analytics (retired by Google)', category: 'analytics', hit: /(^|\.)google-analytics\.com\/([jr]\/)?collect$/ },
  { key: 'bing', name: 'Microsoft Ads (UET)', category: 'ads', hit: /^bat\.bing\.(com|net)\/(action|p\/action|actionp)/ },
  { key: 'clarity', name: 'Microsoft Clarity', category: 'session', hit: /(^|\.)clarity\.ms\/(collect|c\.gif)/ },
  { key: 'hotjar', name: 'Hotjar', category: 'session', hit: /^(in|ws|surveystats|metrics|content|events)[\w-]*\.hotjar\.(com|io)\// },
  { key: 'fullstory', name: 'FullStory', category: 'session', hit: /^(rs|edge)\.fullstory\.com\/(rec|s\/page)/ },
  { key: 'linkedin', name: 'LinkedIn Insight', category: 'ads', hit: /^px\d?\.ads\.linkedin\.com\// },
  { key: 'pinterest', name: 'Pinterest Tag', category: 'ads', hit: /^ct\.pinterest\.com\/(v3|user|md)/ },
  { key: 'snap', name: 'Snap Pixel', category: 'ads', hit: /^tr\d?\.snapchat\.com\// },
  { key: 'x', name: 'X (Twitter) Pixel', category: 'ads', hit: /^(analytics\.twitter\.com|analytics\.x\.com|t\.co)\/(1\/)?i\/adsct/ },
  { key: 'reddit', name: 'Reddit Pixel', category: 'ads', hit: /^alb\.reddit\.com\// },
  { key: 'criteo', name: 'Criteo', category: 'ads', hit: /^(sslwidget|widget|dis|gum)[\w.-]*\.criteo\.com\/(event|dis|sync)/ },
  { key: 'taboola', name: 'Taboola', category: 'ads', hit: /^trc(-events)?\.taboola\.com\// },
  { key: 'outbrain', name: 'Outbrain', category: 'ads', hit: /^tr\.outbrain\.com\// },
  { key: 'klaviyo', name: 'Klaviyo', category: 'email', hit: /^(a|a-forms|static-tracking|telemetrics)\.klaviyo\.com\/(client\/(events|profiles)|api\/(track|identify)|onsite\/track|v1\/metric)/ },
  { key: 'hubspot', name: 'HubSpot', category: 'email', hit: /^track[\w-]*\.hubspot\.com\// },
  { key: 'mixpanel', name: 'Mixpanel', category: 'analytics', hit: /^api[\w-]*\.mixpanel\.com\/(track|engage)/ },
  { key: 'amplitude', name: 'Amplitude', category: 'analytics', hit: /^api\d?(\.eu)?\.amplitude\.com\// },
  { key: 'segment', name: 'Segment', category: 'analytics', hit: /^api\.segment\.(io|com)\/v1\/(t|p|i|track|page|identify|batch)/ },
  { key: 'yandex', name: 'Yandex Metrica', category: 'analytics', hit: /^mc\.yandex\.(ru|com)\/(watch|webvisor)/ },
  { key: 'matomo', name: 'Matomo', category: 'analytics', hit: /\/(matomo|piwik)\.php$/ },
  { key: 'adobe', name: 'Adobe Analytics', category: 'analytics', hit: /\/b\/ss\/[^/]+\// },
];

export function trackerOf(url: URL): Tracker | undefined {
  const target = url.hostname + url.pathname;
  return TRACKERS.find((t) => t.hit.test(target));
}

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
];

export function cookieOwner(name: string): string | undefined {
  return COOKIES.find(([re]) => re.test(name))?.[1];
}
