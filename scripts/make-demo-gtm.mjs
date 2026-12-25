#!/usr/bin/env node
// Generates examples/demo-shop/gtm-container.json (with planted mistakes) and gtm-container.fixed.json
// (the same container done right) in the Google Tag Manager export format.
// Each mistake is marked BUG and is one that shows up in real container audits.
import { writeFileSync } from 'node:fs';

const T = (key, value) => ({ type: 'TEMPLATE', key, value });
const B = (key, value) => ({ type: 'BOOLEAN', key, value: String(value) });
const LIST = (key, rows) => ({ type: 'LIST', key, list: rows.map((r) => ({ type: 'MAP', map: Object.entries(r).map(([k, v]) => T(k, v)) })) });
const cond = (type, arg0, arg1, negate) => ({
  type, parameter: [T('arg0', arg0), T('arg1', arg1), ...(negate ? [B('negate', true)] : [])],
});

const ALL_PAGES = '2147479553';
const CONSENT_INIT = '2147479572';
const INIT = '2147479573';
const CONTAINER_ID = '12345678';

function build(fixed) {
  let nextTag = 1, nextTrigger = 100, nextVar = 200;
  const tags = [], triggers = [], variables = [];
  const consentNeeded = { consentStatus: 'NEEDED', consentType: { type: 'LIST', list: [{ type: 'TEMPLATE', value: 'ad_storage' }, { type: 'TEMPLATE', value: 'ad_user_data' }] } };

  const variable = (name, type, parameter) => { variables.push({ variableId: String(nextVar++), name, type, parameter }); return `{{${name}}}`; };
  const trigger = (name, type, extra = {}) => { const id = String(nextTrigger++); triggers.push({ triggerId: id, name, type, ...extra }); return id; };
  const customEvent = (name, event) => trigger(name, 'CUSTOM_EVENT', { customEventFilter: [cond('EQUALS', '{{_event}}', event)] });
  const tag = (name, type, parameter, firingTriggerId, extra = {}) => {
    tags.push({ tagId: String(nextTag++), name, type, parameter, firingTriggerId, tagFiringOption: 'ONCE_PER_EVENT', ...extra });
  };
  const html = (code, extra = []) => [T('html', code), B('supportDocumentWrite', false), ...extra];

  // ---------- variables ----------
  const GA4_ID = variable('GA4 ID', 'c', [T('value', 'G-DEMO12345')]);
  const PIXEL_ID = variable('Meta Pixel ID', 'c', [T('value', '1234567890')]);
  const dlv = (key) => variable(`DLV - ${key}`, 'v', [{ type: 'INTEGER', key: 'dataLayerVersion', value: '2' }, B('setDefaultValue', false), T('name', key)]);
  const TXN = dlv('ecommerce.transaction_id');
  const VALUE = dlv('ecommerce.value'); // goods only, as GA4 defines it
  const TOTAL = dlv('order_total'); // what the customer paid, for the ad tools
  const CURRENCY = dlv('ecommerce.currency');
  const ITEMS = dlv('ecommerce.items');
  const CONTENT_IDS = variable('JS - content_ids', 'jsm', [T('javascript', 'function(){ var i = {{DLV - ecommerce.items}} || []; return i.map(function(x){ return x.item_id; }); }')]);
  const CONTENTS = variable('JS - tiktok contents', 'jsm', [T('javascript', 'function(){ var i = {{DLV - ecommerce.items}} || []; return i.map(function(x){ return { content_id: x.item_id, price: x.price, quantity: x.quantity }; }); }')]);
  let EMAIL;
  if (!fixed) {
    EMAIL = variable('DLV - customer email', 'v', [{ type: 'INTEGER', key: 'dataLayerVersion', value: '2' }, T('name', 'customer.email')]);
    variable('JS - old cart total', 'jsm', [T('javascript', 'function(){ return window.cartTotal; }')]); // unused
  }

  // ---------- triggers ----------
  const CE_VIEW = customEvent('CE - view_item', 'view_item');
  const CE_CART = customEvent('CE - add_to_cart', 'add_to_cart');
  const CE_CHECKOUT = customEvent('CE - begin_checkout', 'begin_checkout');
  const CE_PURCHASE = customEvent('CE - purchase', 'purchase');
  // The consent banner pushes consent_update after gtag('consent', 'update'); pixels that waited for consent fire on it.
  const CE_CONSENT = fixed ? customEvent('CE - consent_update', 'consent_update') : null;
  // BUG: the site pushes "purchase"; this trigger waits for "Purchase", so the Meta purchase never fires.
  const CE_PURCHASE_META = fixed ? CE_PURCHASE : customEvent('CE - Purchase (Meta)', 'Purchase');
  const WINDOW_LOADED = fixed ? null : trigger('Window Loaded', 'WINDOW_LOADED');
  const DOM_PRODUCT = fixed ? null : trigger('DOM Ready - product page', 'DOM_READY', { filter: [cond('CONTAINS', '{{Page Path}}', '/product')] });
  // BUG: Page Path never contains the scheme and host.
  const PV_THANKS_OLD = fixed ? null : trigger('PV - order confirmation (old)', 'PAGEVIEW', { filter: [cond('EQUALS', '{{Page Path}}', 'https://shop.example/thank-you.html')] });
  if (!fixed) customEvent('CE - add_to_wishlist', 'add_to_wishlist'); // unused

  // ---------- consent ----------
  tag('Consent Mode - defaults', 'html', html(
    "<script>window.dataLayer=window.dataLayer||[];function gtag(){dataLayer.push(arguments);}\n" +
    "gtag('consent','default',{ad_storage:'denied',ad_user_data:'denied',ad_personalization:'denied',analytics_storage:'denied',wait_for_update:500});</script>",
  ), [fixed ? CONSENT_INIT : ALL_PAGES]); // BUG: defaults set on All Pages, after Initialization tags already ran

  // ---------- GA4 ----------
  // BUG: the Google tag waits for Window Loaded while an event tag fires on DOM Ready.
  tag('Google tag - GA4', 'googtag', [T('tagId', GA4_ID)], [fixed ? INIT : WINDOW_LOADED]);
  const ga4Event = (name, eventName, trigger, params = [], ecommerce = true, id = GA4_ID) => tag(name, 'gaawe', [
    T('eventName', eventName), T('measurementIdOverride', id), B('sendEcommerceData', ecommerce),
    ...(ecommerce ? [T('getEcommerceDataFrom', 'dataLayer')] : []),
    ...(params.length ? [LIST('eventParameters', params)] : []),
  ], [trigger]);

  if (fixed) {
    ga4Event('GA4 - view_item', 'view_item', CE_VIEW);
  } else {
    // BUG: no ecommerce data, so items are never sent; fires on DOM Ready before the Google tag; ID typed by hand.
    ga4Event('GA4 - view_item', 'view_item', DOM_PRODUCT,
      [{ name: 'value', value: VALUE }, { name: 'currency', value: CURRENCY }], false, 'G-DEMO12345');
  }
  ga4Event('GA4 - add_to_cart', 'add_to_cart', CE_CART, [], true, fixed ? GA4_ID : 'G-DEMO12345');
  ga4Event('GA4 - begin_checkout', 'begin_checkout', CE_CHECKOUT,
    // BUG: typo in the variable name, resolves to undefined.
    fixed ? [] : [{ name: 'checkout_value', value: '{{DLV - ecommerce.valu}}' }], true, fixed ? GA4_ID : 'G-DEMO12345');
  ga4Event('GA4 - purchase', 'purchase', CE_PURCHASE,
    // BUG: the customer's email is sent to GA4.
    fixed ? [] : [{ name: 'customer_email', value: EMAIL }]);
  if (!fixed) {
    // BUG: an old Custom HTML purchase tag was never removed, so every purchase is sent twice.
    tag('GA4 - purchase (old gtag)', 'html', html(
      `<script>gtag('event', 'purchase', { transaction_id: ${TXN}, value: ${VALUE}, currency: ${CURRENCY}, items: ${ITEMS} });</script>`,
    ), [CE_PURCHASE]);
    // BUG: a test property ID left in a live tag.
    ga4Event('GA4 - sign_up (test)', 'sign_up', CE_CHECKOUT, [], false, 'G-TEST99999');
    // BUG: work in progress, never got a trigger.
    tag('GA4 - add_payment_info (WIP)', 'gaawe', [T('eventName', 'add_payment_info'), T('measurementIdOverride', GA4_ID), B('sendEcommerceData', true)], []);
    // BUG: Universal Analytics was shut down in 2023.
    tag('UA - pageview', 'ua', [T('trackType', 'TRACK_PAGEVIEW'), T('trackingId', 'UA-1234567-1')], [ALL_PAGES]);
  }

  // ---------- Google Ads ----------
  tag('Conversion Linker', 'gclidw', [], [ALL_PAGES]);
  tag('Google Ads - purchase', 'awct', [
    T('conversionId', '987654321'), T('conversionLabel', 'demoPurchase'), T('conversionValue', TOTAL), T('currencyCode', CURRENCY),
    ...(fixed ? [T('orderId', TXN)] : []), // BUG: no transaction id
  ], [fixed ? CE_PURCHASE : ALL_PAGES]); // BUG: fires on every page

  // ---------- Meta Pixel ----------
  const metaConsent = (ok) => (ok ? { consentSettings: consentNeeded } : { consentSettings: { consentStatus: 'NOT_SET' } });
  tag('Meta - base code', 'html', html(
    `<script>!function(f,b,e,v,n,t,s){/* Meta Pixel loader */}(window,document,'script','https://connect.facebook.net/en_US/fbevents.js');\nfbq('init', ${PIXEL_ID});\nfbq('track', 'PageView');</script>`,
  ), fixed ? [ALL_PAGES, CE_CONSENT] : [ALL_PAGES], { ...metaConsent(fixed), ...(fixed ? { tagFiringOption: 'ONCE_PER_LOAD' } : {}) }); // BUG: ignores the consent banner
  if (!fixed) {
    // BUG: the pixel was also added with the template later; both load on every page.
    tag('Meta Pixel - template', `cvt_${CONTAINER_ID}_7`, [T('pixelId', PIXEL_ID), T('eventName', 'standard'), T('standardEventName', 'PageView')], [ALL_PAGES], metaConsent(true));
  }
  const metaEvent = (name, ev, trigger, data, eventId, ok = true) => tag(name, 'html', html(
    `<script>fbq('track', '${ev}', ${data}${eventId ? `, { eventID: ${eventId} }` : ''});</script>`,
  ), [trigger], metaConsent(ok));
  metaEvent('Meta - ViewContent', 'ViewContent', CE_VIEW, `{ content_ids: ${CONTENT_IDS}, content_type: 'product', value: ${VALUE}, currency: ${CURRENCY} }`);
  metaEvent('Meta - AddToCart', 'AddToCart', CE_CART, `{ content_ids: ${CONTENT_IDS}, content_type: 'product', value: ${VALUE}, currency: ${CURRENCY} }`);
  metaEvent('Meta - InitiateCheckout', 'InitiateCheckout', CE_CHECKOUT, `{ value: ${VALUE}, currency: ${CURRENCY} }`);
  if (fixed) {
    metaEvent('Meta - Purchase', 'Purchase', CE_PURCHASE_META, `{ value: ${TOTAL}, currency: ${CURRENCY}, order_id: ${TXN} }`, `'purchase-' + ${TXN}`);
  } else {
    // BUG: no currency, no eventID (no dedup with the Conversions API), no consent requirement.
    metaEvent('Meta - Purchase', 'Purchase', CE_PURCHASE_META, `{ value: ${TOTAL}, order_id: ${TXN} }`, null, false);
  }

  // ---------- TikTok ----------
  tag('TikTok - CompletePayment', 'html', html(
    `<script>ttq.load('CDEMO0TIKTOK0PIXEL0');\nttq.track('CompletePayment', { value: ${TOTAL}, currency: ${CURRENCY}, order_id: ${TXN}, content_type: 'product', contents: ${CONTENTS} }, { event_id: 'purchase-' + ${TXN} });</script>`,
  ), [fixed ? CE_PURCHASE : PV_THANKS_OLD], metaConsent(true)); // BUG (broken): trigger can never match

  if (!fixed) {
    // BUG: an old chat widget snippet uses document.write.
    tag('Chat widget', 'html', html("<script>document.write('<script src=\"https://chat.example/widget.js\"><\\/script>');</script>"), [ALL_PAGES]);
    // BUG: its setup tag was renamed, so the sequence points nowhere.
    tags[tags.length - 1].setupTag = [{ tagName: 'Load chat config', stopOnSetupFailure: true }];
    tag('Hotjar (paused)', 'html', html('<script>/* hotjar */</script>'), [ALL_PAGES], { paused: true });
  }

  return {
    exportFormatVersion: 2,
    exportTime: '2026-12-24 10:00:00',
    containerVersion: {
      accountId: '6000000000',
      containerId: CONTAINER_ID,
      containerVersionId: fixed ? '42' : '41',
      name: fixed ? 'Fixed after audit' : 'Live',
      container: { accountId: '6000000000', containerId: CONTAINER_ID, name: 'TagProof Demo Shop', publicId: 'GTM-DEMO123', usageContext: ['WEB'] },
      tag: tags,
      trigger: triggers,
      variable: variables,
      builtInVariable: ['PAGE_URL', 'PAGE_HOSTNAME', 'PAGE_PATH', 'REFERRER', 'EVENT'].map((type) => ({
        accountId: '6000000000', containerId: CONTAINER_ID, type,
        name: { PAGE_URL: 'Page URL', PAGE_HOSTNAME: 'Page Hostname', PAGE_PATH: 'Page Path', REFERRER: 'Referrer', EVENT: 'Event' }[type],
      })),
      customTemplate: fixed ? [] : [{
        templateId: '7', name: 'Facebook Pixel',
        galleryReference: { host: 'github.com', owner: 'facebookarchive', repository: 'GoogleTagManager-WebTemplate-For-FacebookPixel' },
        templateData: '___INFO___\n{"displayName":"Facebook Pixel","categories":["ADVERTISING"]}\n___SANDBOXED_JS_FOR_WEB_TEMPLATE___\nconst fbq = copyFromWindow(\'fbq\');',
      }],
    },
  };
}

const out = new URL('../examples/demo-shop/', import.meta.url);
writeFileSync(new URL('gtm-container.json', out), JSON.stringify(build(false), null, 2) + '\n');
writeFileSync(new URL('gtm-container.fixed.json', out), JSON.stringify(build(true), null, 2) + '\n');
console.log('Wrote examples/demo-shop/gtm-container.json and gtm-container.fixed.json');
