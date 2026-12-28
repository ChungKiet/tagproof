// Simulates what gtag.js / GTM, the Meta Pixel, the TikTok Pixel and the Google Ads tag send, in their real wire formats,
// so the demo runs offline. Bugs are switched off with window.__DEMO_FIXED__.
(function () {
  const FIXED = !!window.__DEMO_FIXED__;
  // GTM mode: the page only pushes to the dataLayer and a container (minigtm.js) decides what is sent and when,
  // so these senders do not check the banner themselves; the container's consent settings do.
  const GTM = !!window.__DEMO_GTM__;
  // Server mode: the shop's backend also sends conversions (Meta CAPI, GA4 MP, TikTok Events API).
  const SERVER = !!window.__DEMO_SERVER__;
  // A template can override the property (data-ga4 on the script tag), as CMS themes often do.
  const GA4_ID = (document.currentScript && document.currentScript.dataset.ga4) || 'G-DEMO12345';
  const PIXEL_ID = '1234567890';
  const TIKTOK_ID = 'CDEMO0TIKTOK0PIXEL0';
  const ADS_ID = '987654321';
  const cid = localStorage.getItem('cid') || String(Math.floor(Math.random() * 1e9)) + '.' + Math.floor(Date.now() / 1000);
  localStorage.setItem('cid', cid);
  const sid = sessionStorage.getItem('sid') || String(Math.floor(Date.now() / 1000));
  sessionStorage.setItem('sid', sid);
  // The Meta pixel's browser id (_fbp cookie): fb.1.<creation ms>.<random>.
  const fbp = localStorage.getItem('_fbp') || 'fb.1.' + Date.now() + '.' + Math.floor(Math.random() * 1e10);
  localStorage.setItem('_fbp', fbp);

  const consent = () => localStorage.getItem('consent'); // 'granted' | 'denied' | null

  // The vendor libraries, as a real install loads them (the scanner answers these requests locally).
  // In GTM mode the container loads instead.
  const load = (...srcs) => {
    for (const src of srcs) {
      const s = document.createElement('script');
      s.async = true;
      s.src = src;
      document.head.appendChild(s);
    }
  };
  const loadPixels = () => load('https://connect.facebook.net/en_US/fbevents.js', 'https://analytics.tiktok.com/i18n/pixel/events.js?sdkid=' + TIKTOK_ID);
  if (!GTM) {
    load('https://www.googletagmanager.com/gtag/js?id=' + GA4_ID);
    // BUG (consent): the pixels load whatever the visitor answers, and TikTok's sets its _ttp cookie as soon as it is loaded.
    if (!FIXED || consent() === 'granted') loadPixels();
  }

  function itemString(it) {
    const parts = ['id' + it.item_id, 'nm' + it.item_name];
    if (it.price !== undefined) parts.push('pr' + it.price);
    if (it.quantity !== undefined) parts.push('qt' + it.quantity);
    if (it.item_category) parts.push('ca' + it.item_category);
    return parts.join('~');
  }

  function ga4(event, params = {}, items = [], opts = {}) {
    const shared = new URLSearchParams({ v: '2', tid: opts.tid || GA4_ID, cid, sid, dl: location.href, dt: document.title });
    if (GTM) { const g = window.track.gcs && window.track.gcs(); if (g) shared.set('gcs', g); }
    // BUG (consent): no Consent Mode signal at all, so GA4 treats every visitor as consenting.
    else if (FIXED) shared.set('gcs', consent() === 'granted' ? 'G111' : 'G100');
    const line = new URLSearchParams({ en: event });
    for (const [k, v] of Object.entries(params)) {
      if (k === 'currency') line.set('cu', v);
      else if (typeof v === 'number') line.set('epn.' + k, String(v));
      else line.set('ep.' + k, String(v));
    }
    items.forEach((it, i) => line.set('pr' + (i + 1), itemString(it)));
    fetch('https://region1.google-analytics.com/g/collect?' + shared, { method: 'POST', body: line.toString(), keepalive: true, mode: 'no-cors' }).catch(() => {});
  }

  let metaCount = 0;
  function meta(ev, data = {}, eventId) {
    // BUG (consent): the pixel ignores the cookie banner.
    if (!GTM && FIXED && consent() !== 'granted') return;
    metaCount += 1; // the pixel numbers its events (ec), so two identical calls are two requests
    const q = new URLSearchParams({ id: PIXEL_ID, ev, dl: location.href, rl: document.referrer, ts: String(Date.now()), ec: String(metaCount), fbp });
    for (const [k, v] of Object.entries(data)) q.set('cd[' + k + ']', Array.isArray(v) ? JSON.stringify(v) : String(v));
    if (eventId) q.set('eid', eventId);
    new Image().src = 'https://www.facebook.com/tr/?' + q;
  }

  // TikTok Pixel: JSON POST to analytics.tiktok.com/api/v2/pixel. Advanced matching sends hashed user data in context.user.
  function tiktok(event, properties = {}, eventId, user = {}) {
    if (!GTM && consent() !== 'granted') return;
    const body = {
      event, event_id: eventId || '', timestamp: new Date().toISOString(),
      context: { pixel: { code: TIKTOK_ID }, page: { url: location.href, referrer: document.referrer }, user },
      properties,
    };
    fetch('https://analytics.tiktok.com/api/v2/pixel', { method: 'POST', body: JSON.stringify(body), keepalive: true, mode: 'no-cors' }).catch(() => {});
  }

  // Google Ads conversion tag: gtag('event', 'conversion', { send_to: 'AW-<id>/<label>', value, currency, transaction_id }).
  function gads(label, data = {}) {
    if (!GTM && consent() !== 'granted') return;
    const gcs = GTM ? (window.track.gcs && window.track.gcs()) || '' : 'G111';
    const q = new URLSearchParams({ random: String(Date.now()), cv: '11', label, url: location.href });
    if (gcs) q.set('gcs', gcs);
    if (data.value !== undefined) q.set('value', String(data.value));
    if (data.currency) q.set('currency_code', data.currency);
    if (data.transaction_id) q.set('oid', data.transaction_id);
    new Image().src = 'https://www.googleadservices.com/pagead/conversion/' + ADS_ID + '/?' + q;
  }

  function consentState(choice) {
    const v = choice === 'granted' ? 'granted' : 'denied';
    return { ad_storage: v, analytics_storage: v, ad_user_data: v, ad_personalization: v };
  }

  async function sha256(text) {
    const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text.trim().toLowerCase()));
    return [...new Uint8Array(bytes)].map((b) => b.toString(16).padStart(2, '0')).join('');
  }

  // Tell the shop's backend what happened, with the ids it needs to send the same event server-side:
  // the shared event id, the GA4 client id, the Meta browser id and the user's consent choice.
  function server(kind, data) {
    if (!SERVER) return;
    const body = JSON.stringify({ kind, ...data, cid, fbp, consent: consent(), url: location.href });
    fetch('/api/track', { method: 'POST', headers: { 'content-type': 'application/json' }, body, keepalive: true }).catch(() => {});
  }

  window.track = { ga4, meta, tiktok, gads, sha256, server, FIXED, GTM, SERVER, consent, consentState, loadPixels };

  // GTM mode: the consent banner's script (a CMP) restores the visitor's earlier choice before the container loads.
  if (GTM) {
    window.dataLayer = window.dataLayer || [];
    window.gtag = window.gtag || function () { window.dataLayer.push(arguments); };
    const saved = consent();
    if (saved) window.gtag('consent', 'update', consentState(saved));
  }
})();
