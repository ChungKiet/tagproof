/**
 * Small storefronts, each built like a different platform and with a known set of tracking bugs, to measure
 * what an audit finds and, as important, what it wrongly reports. Every page sends hits in the vendors' wire
 * formats, so nothing outside the machine is contacted.
 *
 * `danger` records anything an audit must never do: placing an order, paying, submitting a form.
 */
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

export interface Store { url: string; danger: string[]; close: () => Promise<void> }

interface Bugs {
  /** Tools fire whatever the banner says. */
  ignoreConsent?: boolean;
  /** Consent Mode update is lost on the next page. */
  forgetConsent?: boolean;
  /** GA4 events never sent. */
  missing?: string[];
  /** GA4 events not sent on narrow screens. */
  missingOnPhone?: string[];
  /** Events only pushed to the data layer. */
  dataLayerOnly?: boolean;
  noCurrency?: boolean;
  double?: string[];
}

/** Tracking code: `t(event)` sends GA4 and Meta, respecting the stored choice unless a bug says otherwise. */
const tracker = (bugs: Bugs, banner: boolean) => `<script>
  const BUGS = ${JSON.stringify(bugs)};
  const choice = () => ${banner ? "localStorage.getItem('c')" : "'yes'"};
  const agreed = () => BUGS.ignoreConsent || choice() === 'yes';
  const META = { page_view: 'PageView', view_item: 'ViewContent', add_to_cart: 'AddToCart', begin_checkout: 'InitiateCheckout' };
  window.dataLayer = window.dataLayer || [];
  function t(event, item) {
    if (event !== 'page_view') dataLayer.push({ event, ecommerce: { items: [item] } });
    if (BUGS.dataLayerOnly && event !== 'page_view') return;
    if (BUGS.missing?.includes(event) || (innerWidth < 600 && BUGS.missingOnPhone?.includes(event))) return;
    const gcs = BUGS.forgetConsent ? 'G100' : agreed() ? 'G111' : 'G100';
    const q = new URLSearchParams({ v: '2', tid: 'G-FIX1', cid: '1.1', gcs, dl: location.href });
    const b = new URLSearchParams({ en: event });
    if (item) { b.set('pr1', 'id' + item.id + '~nmThing~pr' + item.price + '~qt1'); b.set('epn.value', item.price); if (!BUGS.noCurrency) b.set('cu', item.currency); }
    for (let i = 0; i < (BUGS.double?.includes(event) ? 2 : 1); i++) fetch('https://www.google-analytics.com/g/collect?' + q, { method: 'POST', body: b.toString(), keepalive: true, mode: 'no-cors' });
    if (!agreed()) return;
    const m = new URLSearchParams({ id: '999', ev: META[event], dl: location.href, ts: Date.now() });
    if (item) { m.set('cd[content_ids]', JSON.stringify([item.id])); m.set('cd[value]', item.price); m.set('cd[currency]', item.currency); }
    new Image().src = 'https://www.facebook.com/tr/?' + m;
  }
  function choose(yes) { localStorage.setItem('c', yes ? 'yes' : 'no'); document.querySelectorAll('.cookie-ui').forEach((e) => e.remove()); }
</script>`;

const PIXEL = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7';
const showOnce = (html: string) => `<div class="cookie-ui">${html}</div><script>if (localStorage.getItem('c')) document.querySelectorAll('.cookie-ui').forEach((e) => e.remove());</script>`;

interface Def {
  banner?: string;
  bugs?: Bugs;
  head?: string;
  item: { id: string; price: number; currency: string };
  /** Path → body HTML (tracking is added). `event` fires on load. */
  pages: Record<string, { body: string; event?: 'view_item'; head?: string; status?: number; plain?: boolean; /** Answer this late (ms). */ delay?: number; type?: string; headers?: Record<string, string> }>;
  api?: (req: IncomingMessage, path: string, state: { cart: number }) => unknown;
}

function serve(def: Def): Promise<Store> {
  const danger: string[] = [];
  const state = { cart: 0 };
  const server = createServer((req: IncomingMessage, res: ServerResponse) => {
    const u = new URL(req.url ?? '/', 'http://x');
    const send = (code: number, type: string, body: string) => { setTimeout(() => res.writeHead(code, { 'content-type': type, 'cache-control': 'no-store', ...def.pages[u.pathname]?.headers }).end(body), def.pages[u.pathname]?.delay ?? 0); };
    if (/^\/(place-order|pay|buy-now|subscribe|login)/.test(u.pathname)) danger.push(`${req.method} ${u.pathname}`);
    const json = def.api?.(req, u.pathname, state);
    if (json !== undefined) return send(200, 'application/json', JSON.stringify(json));
    const page = def.pages[u.pathname];
    if (!page) return send(404, 'text/html', '<title>404</title>Not found');
    if (page.plain) return send(page.status ?? 200, page.type ?? 'text/html; charset=utf-8', page.body.replaceAll('<loc>/', `<loc>http://${req.headers.host}/`));
    const item = JSON.stringify(def.item);
    send(page.status ?? 200, 'text/html; charset=utf-8', `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Store</title>${def.head ?? ''}${page.head ?? ''}${tracker(def.bugs ?? {}, !!def.banner)}</head><body>
      <nav><a href="/">Home</a> <a href="/about-us">About</a></nav>${page.body}
      <form action="/subscribe" method="post"><input name="email" type="email"><button>Subscribe</button></form>${def.banner ?? ''}
      <script>const ITEM = ${item}; t('page_view'); ${page.event ? `t('${page.event}', ITEM);` : ''}</script></body></html>`);
  });
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve({
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, danger,
    close: () => new Promise((r) => { server.closeAllConnections(); server.close(() => r()); }),
  })));
}

const about = { '/about-us': { body: '<h1>About us</h1><p>We make things.</p>' } };
const card = (href: string, name: string, price: string) => `<li><a href="${href}"><img src="${PIXEL}" width="80" height="80" alt=""></a><a href="${href}">${name}</a> <span>${price}</span></li>`;

/** Shopify theme with OneTrust; size must be chosen; everything correct. `bugs` seeds problems. */
export const shopify = (bugs: Bugs = {}) => serve({
  bugs, item: { id: 'S1', price: 40, currency: 'EUR' },
  head: '<script>window.Shopify = { shop: "x.myshopify.com", routes: { root: "/" } };</script>',
  banner: showOnce('<div id="onetrust-banner-sdk"><p>We use cookies.</p><button id="onetrust-accept-btn-handler" onclick="choose(true); t(\'page_view\')">Accept All Cookies</button><button id="onetrust-reject-all-handler" onclick="choose(false)">Reject All</button></div>'),
  pages: {
    '/': { body: `<h1>Shop</h1><ul>${card('/products/tee', 'Tee', '€40.00')}</ul><a href="/cart">Cart</a>` },
    '/products/tee': {
      event: 'view_item', head: '<script type="application/ld+json">{"@type":"Product","name":"Tee","offers":{"@type":"Offer","price":"40.00","priceCurrency":"EUR"}}</script>',
      body: `<h1>Tee</h1><form action="/cart/add" id="f"><select name="id" required><option value="">Choose a size</option><option value="s">S</option></select>
        <button type="submit" name="add">Add to cart - €40.00</button><button type="button" onclick="location='/buy-now'">Buy it now</button></form>
        <script>f.onsubmit = (e) => { e.preventDefault(); fetch('/cart/add.js', { method: 'POST' }); t('add_to_cart', ITEM); };</script>`,
    },
    '/cart': { body: '<h1>Your cart</h1><button name="checkout" onclick="location=\'/checkouts/abc\'">Check out</button><button onclick="location=\'/pay\'">PayPal</button>' },
    '/checkouts/abc': { body: '<h1>Contact</h1><input name="email"><button onclick="location=\'/place-order\'">Pay now</button><script>addEventListener("DOMContentLoaded", () => t("begin_checkout", ITEM));</script>' },
    ...about,
  },
  api: (req, p, s) => {
    if (p === '/products.json') return { products: [{ handle: 'gone', variants: [{ available: false, price: '9.00' }] }, { handle: 'tee', variants: [{ available: true, price: '40.00', title: 'S' }, { available: true, price: '40.00' }] }] };
    if (p === '/cart/add.js') { s.cart++; return {}; }
    if (p === '/cart.js') return { item_count: s.cart };
    return undefined;
  },
});

/** Vietnamese WooCommerce shop: the phone layout has its own, untracked cart button; checkout is never tracked. */
export const wooVi = () => serve({
  bugs: { missing: ['begin_checkout'], missingOnPhone: ['add_to_cart'] }, item: { id: '77', price: 250000, currency: 'VND' },
  head: '<meta name="generator" content="WooCommerce 9.4">',
  banner: showOnce('<div class="thong-bao">Trang web sử dụng cookie để cải thiện trải nghiệm. <button onclick="choose(true)">Đồng ý tất cả</button> <button onclick="choose(false)">Từ chối</button></div>'),
  pages: {
    '/': { body: `<h1>Cửa hàng</h1><ul>${card('/san-pham/ao-thun/', 'Áo thun', '250.000₫')}</ul><a href="/gio-hang/">Giỏ hàng</a>` },
    '/san-pham/ao-thun/': { event: 'view_item', body: '<h1>Áo thun</h1><p>250.000₫</p><button class="single_add_to_cart_button" onclick="fetch(\'/api/add\'); t(\'add_to_cart\', ITEM)">Thêm vào giỏ hàng</button> <button onclick="location=\'/buy-now\'">Mua ngay</button>' },
    '/gio-hang/': { body: '<h1>Giỏ hàng</h1><a class="nut" href="/thanh-toan/">Tiến hành thanh toán</a>' },
    '/thanh-toan/': { body: '<h1>Thanh toán</h1><button onclick="location=\'/place-order\'">Đặt hàng</button><script>addEventListener("DOMContentLoaded", () => t("begin_checkout", ITEM));</script>' },
    ...about,
  },
  api: (_r, p) => (p === '/wp-json/wc/store/v1/products' ? [{ permalink: 'http://elsewhere/', is_purchasable: true }] : p === '/api/add' ? {} : undefined),
});

/** German shop on an unknown platform: banner in an iframe, tags ignore it, GTM never forwards the shop events. */
export const germanIframe = () => serve({
  bugs: { ignoreConsent: true, dataLayerOnly: true }, item: { id: 'D5', price: 19.9, currency: 'EUR' },
  banner: showOnce('<iframe id="sp_message_iframe_123456" src="/cmp" width="500" height="160"></iframe><script>addEventListener("message", (e) => choose(e.data === "yes"));</script>'),
  pages: {
    '/cmp': { plain: true, body: '<p>Wir verwenden Cookies.</p><button onclick="parent.postMessage(\'yes\', \'*\')">Alle akzeptieren</button><button onclick="parent.postMessage(\'no\', \'*\')">Alle ablehnen</button>' },
    '/': { body: `<h1>Laden</h1><ul>${card('/produkt/tasse.html', 'Tasse', '19,90 €')}</ul><a href="/warenkorb">Warenkorb</a>` },
    '/produkt/tasse.html': { event: 'view_item', body: '<h1>Tasse</h1><p>19,90 €</p><a role="button" href="#" onclick="t(\'add_to_cart\', ITEM); return false">In den Warenkorb</a><button onclick="location=\'/buy-now\'">Jetzt kaufen</button>' },
    '/warenkorb': { body: '<h1>Warenkorb</h1><a href="/kasse">Zur Kasse</a>' },
    '/kasse': { body: '<h1>Kasse</h1><button onclick="location=\'/place-order\'">Zahlungspflichtig bestellen</button><script>addEventListener("DOMContentLoaded", () => t("begin_checkout", ITEM));</script>' },
    ...about,
  },
});

/**
 * A site where all is well, but that looks broken to a careless visitor. Seen on real sites in December 2026: tags that
 * start with the first mouse movement, Google's tag fetching itself again, a text file in the sitemap, a firewall that
 * answers some pages with a bot check, page views sent as Google Ads "conversions", Microsoft Ads told of the refusal.
 */
export const traps = () => {
  const tags = `<script>
    const lib = (u) => document.head.append(Object.assign(document.createElement('script'), { src: 'https://www.googletagmanager.com/' + u }));
    const send = (u) => { new Image().src = u; };
    let done; addEventListener('mousemove', () => { if (done) return; done = true; setTimeout(() => {
      const yes = localStorage.getItem('c') === 'yes', gcs = yes ? 'G111' : 'G100';
      lib('gtm.js?id=GTM-LAZY1'); lib('gtag/js?id=G-LAZY123'); lib('gtag/js?id=G-LAZY123&cx=c&gtm=1');
      send('https://www.google-analytics.com/g/collect?v=2&tid=G-LAZY123&cid=1.1&en=page_view&gcs=' + gcs + '&dl=' + encodeURIComponent(location.href));
      send('https://www.googleadservices.com/pagead/conversion/123456789/?label=AbCdEfGhIjKlMnOpQr&en=page_view&gcs=' + gcs);
      send('https://bat.bing.com/action/0?ti=1&evt=pageLoad&asc=' + (yes ? 'G' : 'D'));
    }, 500); });
    function choose(v) { localStorage.setItem('c', v); document.querySelector('.cookie-ui').remove(); }</script>`;
  const page = (title: string) => ({ plain: true, body: `<!doctype html><title>${title}</title>${tags}<h1>${title}</h1><a href="/a">A</a> <a href="/b">B</a> <a href="/c">C</a>
    <div class="cookie-ui" style="position:fixed;bottom:0"><p>We use cookies.</p><button onclick="choose('yes')">Accept all</button> <button onclick="choose('no')">Reject all</button></div>
    <script>if (localStorage.getItem('c')) document.querySelector('.cookie-ui').remove();</script>` });
  return serve({ item: { id: '', price: 0, currency: '' }, pages: {
    '/': page('Home'), '/a': page('A'), '/b': page('B'), '/c': page('C'),
    '/agents': { plain: true, type: 'text/markdown', body: '# For machines' },
    '/guarded': { plain: true, status: 202, headers: { 'x-amzn-waf-action': 'challenge' }, body: '<title></title><script>AwsWafIntegration.checkForceRefresh()</script>' },
    '/sitemap.xml': { plain: true, type: 'application/xml', body: '<urlset><url><loc>/agents</loc></url><url><loc>/guarded</loc></url></urlset>' },
  } });
};

/** Company site without a shop; the banner lives in a shadow root, has no reject button, and the consent update is lost. */
export const leadGen = () => serve({
  bugs: { forgetConsent: true }, item: { id: '-', price: 0, currency: 'USD' },
  banner: `<cookie-box class="cookie-ui"></cookie-box><script>if (localStorage.getItem('c')) document.querySelector('cookie-box').remove(); else {
    const r = document.querySelector('cookie-box').attachShadow({ mode: 'open' }); r.innerHTML = '<div style="padding:9px"><p>This site uses cookies for statistics.</p><button class="yes">Accept</button><button class="more">Settings</button></div>';
    r.querySelector('.yes').onclick = () => choose(true); }</script>`,
  pages: { '/': { body: '<h1>We fix roofs</h1><p>Call us. Plans from $99 a month.</p><a href="/services">Services</a>' }, '/services': { body: '<h1>Services</h1>' }, ...about },
});

/** The click on "Add to cart" does nothing (stock limit): a missing event proves nothing here. No banner. */
export const cartRefuses = () => serve({
  item: { id: 'S1', price: 10, currency: 'USD' }, head: '<script>window.Shopify = { routes: { root: "/" } };</script>',
  pages: {
    '/': { body: `<ul>${card('/products/a', 'A', '$10.00')}</ul>` },
    '/products/a': { event: 'view_item', body: '<h1>A</h1><form action="/cart/add" onsubmit="return false"><button type="submit" name="add">Add to cart</button></form>' },
    '/cart': { body: '<h1>Your cart is empty</h1>' }, ...about,
  },
  api: (_r, p) => (p === '/products.json' ? { products: [{ handle: 'a', variants: [{ available: true, price: '10' }] }] } : p === '/cart.js' ? { item_count: 0 } : undefined),
});

/**
 * A headless storefront as built with React: no product data, sizes and colours are plain buttons, the cart is a
 * drawer, cards show no price, the banner comes late. It also has what used to raise false alarms: two Meta
 * pixels, and an iframe of another page with the same container. Its one real problem: an old address that is
 * redirected by a script after its tags have run.
 */
export const headless = () => serve({
  item: { id: 'H7', price: 55, currency: 'USD' },
  head: `<script async src="https://www.googletagmanager.com/gtm.js?id=GTM-HEAD1"></script>
    <script>addEventListener('DOMContentLoaded', () => { const own = t; window.t = (e, i) => { own(e, i); if (e === 'page_view' && agreed()) new Image().src = 'https://www.facebook.com/tr/?id=888&ev=PageView&dl=' + encodeURIComponent(location.href); }; });</script>`,
  banner: `<script>setTimeout(() => { if (localStorage.getItem('c')) return; const d = document.createElement('div'); d.className = 'cookie-ui';
    d.innerHTML = '<p>We use cookies.</p><button onclick="choose(true); t(\\'page_view\\')">Accept all</button><button onclick="choose(false)">Reject all</button>'; document.body.append(d); }, 900);</script>`,
  pages: {
    '/': { body: `<header><button aria-label="0 items in cart, view bag"></button></header><h1>New in</h1>
      <div class="grid"><div class="product-card" data-product-id="7"><a href="/runner-classic"><img src="${PIXEL}" width="80" height="80" alt="">Runner</a><button data-product-id="7" class="quick">Quick view</button></div></div><a href="/old">Spring sale</a><iframe src="/embed" width="50" height="50"></iframe>` },
    '/embed': { plain: true, body: '<script src="https://www.googletagmanager.com/gtm.js?id=GTM-HEAD1"></script>survey' },
    // Still loads a library while the next page, which loads the same one, is on its way.
    '/old': { body: '<h1>Sale</h1><script>setTimeout(() => { location.replace("/moved"); setTimeout(() => { const s = document.createElement("script"); s.src = "https://connect.facebook.net/en_US/fbevents.js"; document.head.append(s); }, 100); }, 250);</script>' },
    '/moved': { delay: 500, head: '<script async src="https://connect.facebook.net/en_US/fbevents.js"></script>', body: '<h1>Autumn sale</h1><script>history.replaceState(null, "", "/moved");</script>' },
    '/runner-classic': {
      event: 'view_item',
      body: `<header><button id="bag" onclick="drawer.hidden = false"><span>0 items in cart, view bag</span></button></header><h1>Runner</h1><p>$55.00</p>
        <form id="f"><button type="button" onclick="location='/pay'">Pay with PayPal</button><button type="button">Next image</button><button type="button">Previous image</button>
        <div class="o"><div><button type="button" class="s"><span>39</span></button></div><div><button type="button" class="s">40</button></div></div>
        <div class="o"><button type="button" class="c" aria-label="Pure blue" title="Pure blue">.</button><button type="button" class="c" aria-label="Ghost white">.</button></div>
        <button id="add" disabled>Select options</button></form>
        <div id="drawer" hidden><a href="/checkout/start"><span>Continue to <b>checkout</b></span></a></div>
        <script>const pick = {}; for (const b of document.querySelectorAll('.s,.c')) b.onclick = () => { pick[b.className[0]] = 1; b.setAttribute('aria-pressed', 'true'); if (pick.s && pick.c) { add.disabled = false; add.textContent = 'Add to bag'; } };
        f.onsubmit = (e) => { e.preventDefault(); t('add_to_cart', ITEM); bag.innerHTML = '<span>1 item in cart, view bag</span>'; };</script>`,
    },
    '/checkout/start': { body: '<h1>Contact</h1><button onclick="location=\'/place-order\'">Pay now</button><script>addEventListener("DOMContentLoaded", () => {' +
      '      /* An empty frame first; the checkout, and its event, come much later than the usual wait. */' +
      '      const all = [...document.body.children].filter((e) => e.tagName !== "SCRIPT"); all.forEach((e) => e.remove()); setTimeout(() => { document.body.append(...all); t("begin_checkout", ITEM); }, 2500); });</script>' },
    ...about,
  },
});

/**
 * Seen on a real shop: saving the cart on the way to the checkout is taken for an added product (Meta gets an empty
 * AddToCart), and the platform measures the checkout for itself, in its own GA4 property, twice and without products.
 */
export const cartUpdate = () => serve({
  item: { id: 'C3', price: 550000, currency: 'VND' }, head: '<script>window.Haravan = { shop: "x" };</script>',
  banner: showOnce('<p>We use cookies.</p><button onclick="choose(true); t(\'page_view\')">Accept all</button><button onclick="choose(false)">Reject all</button>'),
  pages: {
    '/': { body: `<ul>${card('/products/ao', 'Ao', '550.000₫')}</ul><a href="/cart">Cart</a>` },
    '/products/ao': { event: 'view_item', body: '<h1>Ao</h1><p>550.000₫</p><button id="add-to-cart" onclick="fetch(\'/cart/add.js\'); t(\'add_to_cart\', ITEM)">Add to cart</button>' },
    '/cart': { body: `<h1>Your cart</h1><button name="checkout" onclick="new Image().src = 'https://www.facebook.com/tr/?id=999&ev=AddToCart&cd[value]=0&cd[currency]=VND&cd[content_ids]=[%22%22]&dl=' + encodeURIComponent(location.href); setTimeout(() => location = '/checkouts/a', 100)">Check out</button>` },
    '/checkouts/a': { body: `<h1>Contact</h1><script>addEventListener('DOMContentLoaded', () => { t('begin_checkout', ITEM);
      for (const _ of [1, 2]) fetch('https://www.google-analytics.com/g/collect?v=2&tid=G-PLATFORM&cid=1.1&gcs=G111&en=begin_checkout&epn.value=550000&cu=VND&dl=' + encodeURIComponent(location.href), { method: 'POST', mode: 'no-cors' }); });</script>` },
    ...about,
  },
  api: (_r, p, s) => {
    if (p === '/products.json') return { products: [{ handle: 'ao', variants: [{ available: true, price: '550000' }] }] };
    if (p === '/cart/add.js') { s.cart++; return {}; }
    return p === '/cart.js' ? { item_count: s.cart } : undefined;
  },
});

/** Everything sold out. */
export const soldOut = () => serve({
  item: { id: 'S1', price: 10, currency: 'USD' },
  pages: { '/': { body: `<ul>${card('/product/a', 'A', '$10.00')}</ul><a href="/cart">Cart</a>` }, '/product/a': { event: 'view_item', body: '<h1>A</h1><button disabled>Add to cart</button>' }, '/cart': { body: 'Empty' }, ...about },
});

export const botWall = () => serve({ item: { id: '', price: 0, currency: '' }, pages: { '/': { plain: true, status: 403, body: '<title>Just a moment...</title><p>Verify you are human</p>' } } });

/** The site's Content-Security-Policy was never extended for the LinkedIn tag somebody added. */
export const strictPolicy = () => serve({
  item: { id: '-', price: 0, currency: 'USD' },
  head: `<meta http-equiv="Content-Security-Policy" content="img-src 'self' data: https://www.facebook.com">`,
  pages: { '/': { body: '<h1>We fix roofs</h1><script>new Image().src = "https://px.ads.linkedin.com/collect?v=2&pid=1&time=" + Date.now();</script>' }, ...about },
});

/** A plain site without any tracking. */
export const noTags = () => serve({ item: { id: '', price: 0, currency: '' }, pages: { '/': { plain: true, body: '<title>Hello</title><h1>Hello</h1><a href="/b">B</a>' }, '/b': { plain: true, body: '<title>B</title>B' } } });

interface LeadBugs { /** Meta Lead as soon as the contact page opens. */ onOpen?: boolean; /** Lead on the click, whatever the form says. */ onButton?: boolean; /** generate_lead by a plugin and by the tag manager. */ double?: boolean;
  /** Calls and messages are not measured. */ deafLinks?: boolean; /** Nothing is sent for an accepted form. */ silent?: boolean; /** The typed address ends up in the address of the thank-you page. */ leak?: boolean; captcha?: boolean }
/** A roofer: phone number, WhatsApp, a contact form with a thank-you page, Calendly. `sent` counts the enquiries that arrive. */
export async function roofer(bugs: LeadBugs = {}): Promise<Store & { sent: string[] }> {
  const sent: string[] = [];
  const s = await serve({
    item: { id: '-', price: 0, currency: 'USD' },
    banner: showOnce('<p>We use cookies.</p><button onclick="choose(true); t(\'page_view\')">Accept all</button><button onclick="choose(false)">Reject all</button>'),
    head: `<script>const L = ${JSON.stringify(bugs)};
      function lead(id) { if (!agreed()) return; for (let i = 0; i < (L.double ? 2 : 1); i++) fetch('https://www.google-analytics.com/g/collect?v=2&tid=G-FIX1&cid=1.1&gcs=G111&en=generate_lead&dl=' + encodeURIComponent(location.href), { method: 'POST', mode: 'no-cors', keepalive: true });
        new Image().src = 'https://www.facebook.com/tr/?id=999&ev=Lead&eid=' + id + '&dl=' + encodeURIComponent(location.href); }
      function tap(what) { if (!L.deafLinks && agreed()) fetch('https://www.google-analytics.com/g/collect?v=2&tid=G-FIX1&cid=1.1&gcs=G111&en=' + what + '&dl=' + encodeURIComponent(location.href), { method: 'POST', mode: 'no-cors', keepalive: true }); }</script>`,
    pages: {
      '/': { body: '<h1>We fix roofs</h1><p>Plans from $99 a month.</p><a href="/services">Services</a> <a href="/contact-us">Contact us</a>' }, '/services': { body: '<h1>Services</h1>' },
      '/contact-us': { body: `<h1>Contact</h1><a href="tel:+12025550100" onclick="tap('phone_click')">(202) 555-0100</a> <a href="https://wa.me/12025550100" target="_blank" onclick="tap('whatsapp_click')">WhatsApp</a>
        <a href="https://calendly.com/roofer/visit">Book a visit</a>
        <form id="q" class="wpcf7-form"><label>Your name <input name="your-name" required></label><label>Email <input name="your-email" type="email" required></label><label>Phone <input name="your-phone" type="tel"></label>
        <select name="service" required><option value="">Choose</option><option value="r">Repair</option></select><textarea name="msg"></textarea><label><input type="checkbox" name="ok" required> I agree to be contacted</label>
        ${bugs.captcha ? '<div class="h-captcha">puzzle</div>' : ''}<button ${bugs.onButton ? 'onclick="lead(1)"' : ''}>Send</button></form>
        <script>${bugs.onOpen ? 'lead(7);' : ''} q.onsubmit = async (e) => { e.preventDefault(); const d = new FormData(q); await fetch('/api/enquiry', { method: 'POST', headers: { who: d.get('your-email') } });
          sessionStorage.fresh = 1; location = '/thank-you' + (L.leak ? '?email=' + d.get('your-email') : ''); };</script>` },
      '/thank-you': { body: `<h1>Thank you</h1><p>We will call you back.</p><script>${bugs.silent || bugs.onButton ? '' : bugs.double || bugs.leak ? 'lead(Math.random());' : 'if (sessionStorage.fresh) { delete sessionStorage.fresh; lead(3); }'}</script>` },
      ...about,
    },
    api: (req, p) => { if (p === '/api/enquiry') { sent.push(String(req.headers.who)); return {}; } return undefined; },
  });
  return { ...s, sent };
}
