import type { Destination } from './types.js';

/** Full vendor names, used in issue messages. */
export const VENDOR_NAME: Record<Destination, string> = {
  ga4: 'GA4',
  meta: 'Meta Pixel',
  tiktok: 'TikTok Pixel',
  gads: 'Google Ads',
  datalayer: 'dataLayer',
};

/** Short names, used in report badges. */
export const VENDOR_SHORT: Record<Destination, string> = {
  ga4: 'GA4',
  meta: 'Meta',
  tiktok: 'TikTok',
  gads: 'Google Ads',
  datalayer: 'dataLayer',
};

/** Google tags understand Consent Mode (`gcs`) and may send cookieless pings when storage is denied. */
export const CONSENT_MODE_VENDORS = new Set<Destination>(['ga4', 'gads']);
