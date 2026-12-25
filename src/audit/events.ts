/** The shop events an audit looks for, per tool, and what good parameters look like. */
import type { Hit, VendorDestination } from '../types.js';
import type { Role } from './funnel.js';

export type FunnelStage = 'page' | 'product' | 'add_to_cart' | 'checkout';

export interface StageEvent { event: string; stage: FunnelStage }

export const STAGES: { stage: FunnelStage; label: string; action: string; roles: Role[] }[] = [
  { stage: 'page', label: 'Page view', action: 'opens a page', roles: ['home', 'accept', 'product', 'option', 'cart', 'browse', 'contact'] },
  { stage: 'product', label: 'Product view', action: 'opens a product', roles: ['product', 'option'] },
  // Some shops send the event from the page the button leads to.
  { stage: 'add_to_cart', label: 'Add to cart', action: 'adds a product to the cart', roles: ['add_to_cart', 'cart'] },
  { stage: 'checkout', label: 'Checkout started', action: 'starts the checkout', roles: ['checkout'] },
];

/** Google Ads is left out: which conversions exist is the advertiser's choice, not a standard. */
export const EVENTS: Record<Exclude<VendorDestination, 'gads'>, Record<FunnelStage, string>> = {
  ga4: { page: 'page_view', product: 'view_item', add_to_cart: 'add_to_cart', checkout: 'begin_checkout' },
  meta: { page: 'PageView', product: 'ViewContent', add_to_cart: 'AddToCart', checkout: 'InitiateCheckout' },
  tiktok: { page: 'Pageview', product: 'ViewContent', add_to_cart: 'AddToCart', checkout: 'InitiateCheckout' },
};
export type ShopVendor = keyof typeof EVENTS;
export const SHOP_VENDORS = Object.keys(EVENTS) as ShopVendor[];

export const isEvent = (h: Hit, vendor: ShopVendor, stage: FunnelStage): boolean =>
  h.destination === vendor && h.event.toLowerCase() === EVENTS[vendor][stage].toLowerCase();

export const stageOf = (h: Hit): FunnelStage | undefined =>
  h.destination in EVENTS ? (Object.keys(EVENTS.ga4) as FunnelStage[]).find((s) => isEvent(h, h.destination as ShopVendor, s)) : undefined;
