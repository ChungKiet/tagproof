/**
 * Finds a shop's path to purchase without being told: a product page, its add-to-cart button, the cart and the
 * checkout button. It stops when checkout opens: no form is ever filled in and no order button is ever clicked.
 */
import { detectButtons, type Button } from './actions.js';
import { pause } from '../browser.js';
import type { StepDef } from '../config.js';
import { fillForm, findContactLink, formSelector, holdContactLinks, readLeads, submitSelector, watchForThanks, type LeadForm } from './leads.js';
import type { Session } from '../runner.js';
import type { StepResult } from '../types.js';
import { findBanner } from './consent.js';
import { countButtons, findClickable, missingOptions, nextButtonOption, platformProducts, readPage, type Clickable, type PageFacts } from './dom.js';

/** Part of the visit a step belongs to; findings and the generated plan are written in these terms. */
export type Role = 'home' | 'accept' | 'reject' | 'product' | 'option' | 'add_to_cart' | 'cart' | 'checkout' | 'browse' | 'contact' | 'call' | 'chat' | 'empty_form' | 'test_lead' | 'thanks';

const ADD_KNOWN = [
  'form[action*="/cart/add"] [type=submit][name=add]', 'form[action*="/cart/add"] button[type=submit]', '.single_add_to_cart_button',
  '#product-addtocart-button', 'button[data-button-action="add-to-cart"]', '#form-action-addToCart', '.product-detail-buy .btn-buy', '#add-to-cart', '#AddToCart',
  '.sqs-add-to-cart-button', '[data-hook="add-to-cart"]', '[data-testid="add-to-cart"]', '[data-testid="add-to-cart-mobile"]',
];
const ADD_TEXT = '^(\\+ ?)?(add( (item|product|this))? to (my |your |the |shopping )*(cart|bag|basket|trolley)\\b.{0,20}|in den (warenkorb|einkaufswagen)( legen)?|ajouter au panier.{0,15}|añadir (al carrito|a la cesta|a la bolsa)|agregar (al carrito|a la bolsa)|adicionar (ao carrinho|à sacola)|aggiungi al carrello|in (de )?winkelwagen|(toe)?voeg(en)? (toe )?aan winkelwagen|toevoegen aan winkelwagen|dodaj do koszyka|lägg (i|till i) (varukorgen|varukorg|kundvagn)|læg i kurv|legg i handlekurv|lisää ostoskoriin|(thêm|cho|bỏ) (vào|sản phẩm vào) (giỏ|giỏ hàng)|カートに(入れる|追加)(する)?|加入(购物车|購物車)|장바구니(에)? ?(담기|추가))$';
/** Never clicked, whatever else matches: buttons that buy, pay or place an order. */
const NEVER = 'buy (it )?now|buy with|pay (now|with)|place (my |your )?order|complete (my |your )?(order|purchase)|submit order|order now|paypal|apple pay|google pay|shop pay|klarna|amazon pay|afterpay|jetzt kaufen|kostenpflichtig|zahlungspflichtig|acheter maintenant|payer|commander et payer|comprar ahora|comprar agora|pagar ahora|realizar pedido|acquista ora|nu kopen|kup teraz|köp nu|mua ngay|đặt hàng|hoàn tất đơn|xác nhận đơn|今すぐ(購入|買)|注文を確定|立即购买|立即購買|提交订单|바로 ?구매|결제하기';
const OUT_OF_STOCK = 'sold out|out of stock|unavailable|notify me|pre-?order|ausverkauft|épuisé|agotado|esgotado|esaurito|uitverkocht|wyprzedan|slutsåld|hết hàng|tạm hết|売り切れ|품절|售罄|缺货';
const CHECKOUT_KNOWN = ['button[name=checkout]', 'input[name=checkout]', '#checkout', '.wc-proceed-to-checkout .checkout-button', '.wc-block-cart__submit-button', 'button[data-role="proceed-to-checkout"]', '.checkout .btn[href*="order"]', '[data-testid="checkout"]', '[data-hook="CheckoutButtonDataHook.button"]'];
const CHECKOUT_TEXT = '^((go to|proceed to|continue to|begin|start) )?(secure |safe )?check ?-?out( now| securely)?( ?[→›»>-].{0,20})?$|^(weiter )?(zur|zum) (kasse|checkout)( gehen)?$|^(passer|aller|procéder) (à la caisse|au paiement)$|^(finalizar|tramitar|proceder al?|ir al?) (compra|pago|pedido|checkout|caja|finalizar compra)$|^(finalizar compra|ir para o checkout|fechar pedido)$|^(vai alla cassa|procedi (al checkout|all\'ordine)|alla cassa)$|^(naar (de )?(kassa|afrekenen)|afrekenen|verder naar bestellen)$|^(przejdź do (kasy|płatności)|do kasy)$|^(till kassan|gå till kassan|gå til (kassen|kassa)|til kassen|kassalle)$|^((tiến hành|đi (đến|tới)|tiếp tục) )?(thanh toán)$|^(ご購入手続きへ|レジに進む|购物车结算|去结算|结算|前往結帳|結帳|결제)$';
const CART_TOGGLE = ['cart', 'bag', 'basket'].flatMap((x) => [`header button[aria-label*="${x}" i]`, `button[aria-label*="${x}" i]:not([aria-label*="add" i])`]);
const CART_TOGGLE_TEXT = '^\\d* ?.{0,20}(items? in (your |the )?(cart|bag|basket)|(view|open|show|your|my) (cart|bag|basket)|xem giỏ hàng|giỏ hàng).{0,20}$';
const CART_LINK = '/(cart|basket|bag|shopping-cart|checkout/cart|warenkorb|panier|carrito|cesta|carrinho|carrello|winkelwagen|koszyk|varukorg|kurv|gio-hang)(\\.html?|\\.php)?/?(\\?|$)';

const PRODUCT_PATH = /\/(products?|produkte?|produits?|productos?|produtos?|prodotti|producten|san-pham|p|dp|item|items)\/[^/]+|\/product[^/]*\.(html?|php)\?|\/product\?|[?&](product|product_id)=/i;
const NOT_PRODUCT = /\/(cart|basket|checkout|account|login|register|wishlist|blogs?|news|tin-tuc|articles?|pages?|policies|policy|about|contact|faq|help|tags?|author|search|brands?|collections?|category|categories|danh-muc|product-category|product-tag|privacy|terms)(\/|$|\.|\?)/i;
const LISTING = /\/((collections?|shop|store|category|categories|product-category|danh-muc|catalog(ue)?|boutique|tienda|loja)(\/[^/]+){0,2}|products|san-pham)\/?$/i;
const LISTING_TEXT = /^(shop\b.{0,25}|all products|products|store|catalog(ue)?|new arrivals|best ?sellers|sản phẩm|tất cả sản phẩm|cửa hàng|alle produkte|boutique|tienda|produkte)$/i;

export function cartLink(links: PageFacts['links']): string | undefined {
  const re = new RegExp(CART_LINK, 'i');
  return links.map((l) => new URL(l.href)).map((u) => u.pathname + u.search).find((p) => re.test(p));
}

export const facts = (s: Session): Promise<PageFacts | null> => s.page.evaluate(readPage).catch(() => null);
const find = (s: Session, known: string[], text: string, not: string): Promise<Clickable | null> =>
  s.page.evaluate(findClickable, { known, text, not, maxText: 60 }).catch(() => null);

/** Many shops draw their buttons with JavaScript after the page has loaded, so look for a few seconds. */
async function waitFor(s: Session, look: () => Promise<Clickable | null>, ms: number): Promise<Clickable | null> {
  const until = Date.now() + ms;
  for (;;) {
    const c = await look();
    if (c || Date.now() > until) return c;
    await pause(400);
  }
}
export const findAddToCart = (s: Session, ms = 3000) => waitFor(s, () => find(s, ADD_KNOWN, ADD_TEXT, NEVER), ms);
export const findCheckout = (s: Session, ms = 3000) => waitFor(s, () => find(s, CHECKOUT_KNOWN, CHECKOUT_TEXT, NEVER), ms);

/** A choice for every size, colour and the like, so that the product can go in the cart. */
async function chooseOptions(s: Session, act: (def: Partial<StepDef>) => Promise<StepResult>): Promise<void> {
  for (const opt of await s.page.evaluate(missingOptions).catch(() => [])) {
    await act(opt.kind === 'select'
      ? { name: 'Choose an option', select: { selector: opt.selector, value: opt.value! } }
      : { name: 'Choose an option', click: opt.selector });
  }
  const done: string[] = [];
  for (let i = 0; i < 4; i++) {
    const add = await find(s, ADD_KNOWN, ADD_TEXT, NEVER);
    if (add && !add.disabled) return;
    const next = await s.page.evaluate(nextButtonOption, { add: ADD_TEXT, not: NEVER, done }).catch(() => null);
    if (!next) return;
    done.push(next.group);
    await act({ name: 'Choose an option', click: next.selector });
  }
}

/** Links of a page most likely to be products, best first. */
export function rankProductLinks(links: PageFacts['links']): string[] {
  return links
    .map((l) => {
      const u = new URL(l.href);
      const p = u.pathname + u.search;
      let score = 0;
      const strong = PRODUCT_PATH.test(p);
      if (strong) score += 5;
      if (l.nearPrice || l.card) score += 3;
      if (l.hasImage) score += 1;
      if (/\.html$/.test(u.pathname) && l.nearPrice) score += 1;
      // `/collections/x/products/y` is a product although it is under a collection.
      if (NOT_PRODUCT.test(p) && !/\/products\/[^/]+/.test(p)) score -= 6;
      if (LISTING.test(u.pathname) && !u.search && !l.nearPrice) score -= 3;
      if (u.pathname === '/') score -= 9;
      return { p, score };
    })
    .filter((x) => x.score >= 3)
    .sort((a, b) => b.score - a.score)
    .map((x) => x.p);
}

export interface Product { path: string; facts: PageFacts }

export interface ScoutResult {
  product: Product | null;
  /** Did anything look like a shop at all (platform, prices, a cart)? */
  shop: boolean;
  tried: number;
}

const SHOP_PLATFORMS = new Set(['Shopify', 'WooCommerce', 'Magento', 'PrestaShop', 'BigCommerce', 'Shopware', 'Haravan', 'Sapo']);

/** Find a product that can be put in the cart. Uses its own session, so failed tries leave no trace in the audit. */
export async function scoutProduct(s: Session, home: PageFacts, opts: { product?: string; sitemap: string[]; maxTries?: number }): Promise<ScoutResult> {
  const hasCart = !!cartLink(home.links);
  const shop = !!opts.product || SHOP_PLATFORMS.has(home.platform ?? '') || hasCart || home.links.filter((l) => l.nearPrice && l.hasImage).length >= 3;
  let priced = false;
  const max = opts.maxTries ?? 6;
  let tried = 0;
  const seen = new Set<string>();
  const attempt = async (path: string): Promise<Product | null> => {
    if (seen.has(path) || tried >= max) return null;
    seen.add(path);
    tried++;
    if (!(await s.perform({ goto: path, expect: [], expect_none: [] })).ok) return null;
    let add = await findAddToCart(s);
    if (!add || add.disabled) {
      await chooseOptions(s, (def) => s.perform({ expect: [], expect_none: [], ...def } as StepDef));
      add = await findAddToCart(s);
    }
    const f = await facts(s);
    if (!f || !add) return null;
    const label = add.text;
    if (new RegExp(OUT_OF_STOCK, 'iu').test(label)) return null;
    const here = new URL(s.page.url());
    const bodyIsProduct = await s.page.evaluate(() => !!document.querySelector('body.single-product, body.catalog-product-view, body#product, body.template-product, body[class*="product-template"]')).catch(() => false);
    const productLike = f.isProduct || bodyIsProduct || (PRODUCT_PATH.test(here.pathname + here.search) && !LISTING.test(here.pathname));
    // No product data and no telling address: still a product page when it sells one thing.
    if (!productLike && !opts.product && (LISTING.test(here.pathname) || await s.page.evaluate(countButtons, ADD_TEXT).catch(() => 9) > 2)) return null;
    // Still disabled after every choice: sold out.
    if (add.disabled) return null;
    return { path: here.pathname + here.search, facts: f };
  };

  if (opts.product) return { product: await attempt(opts.product), shop, tried };

  const root = home.shopifyRoot ?? '/';
  for (const p of await s.page.evaluate(platformProducts, { platform: home.platform, root }).catch(() => [])) {
    const hit = await attempt(p);
    if (hit) return { product: hit, shop: true, tried };
  }
  for (const p of rankProductLinks(home.links).slice(0, 3)) {
    const hit = await attempt(p);
    if (hit) return { product: hit, shop: true, tried };
  }
  const fromSitemap = opts.sitemap.map((u) => { try { const x = new URL(u); return x.origin === new URL(s.page.url()).origin ? x.pathname + x.search : ''; } catch { return ''; } })
    .filter((p) => p && PRODUCT_PATH.test(p) && !LISTING.test(p));
  for (const p of fromSitemap.slice(0, 2)) {
    const hit = await attempt(p);
    if (hit) return { product: hit, shop: true, tried };
  }
  if (!shop && !home.links.some((l) => LISTING_TEXT.test(l.text))) return { product: null, shop, tried };
  // Nothing on the homepage: open a listing and look there.
  const listings = home.links.filter((l) => LISTING_TEXT.test(l.text) || LISTING.test(new URL(l.href).pathname)).slice(0, 3);
  for (const l of listings) {
    const u = new URL(l.href);
    if (!(await s.perform({ goto: u.pathname + u.search, expect: [], expect_none: [] })).ok) continue;
    await pause(2500);
    const f = await facts(s);
    priced ||= (f?.links ?? []).filter((x) => x.nearPrice).length >= 3;
    for (const p of rankProductLinks(f?.links ?? []).slice(0, 2)) {
      const hit = await attempt(p);
      if (hit) return { product: hit, shop: true, tried };
    }
  }
  return { product: null, shop: shop || priced, tried };
}

/** A recorded visit: the steps taken (usable as a journey file) and what each was for. */
export interface Visit {
  session: Session;
  steps: StepDef[];
  roles: Role[];
  /** How far the funnel got, and why it stopped earlier than checkout. */
  reached: Set<Role>;
  /** Proof that the product is in the cart: without it, a missing add_to_cart event may be our failed click. */
  addConfirmed: boolean;
  stopped?: string;
  leads?: LeadVisit;
  buttons?: Button[];
}

/** What a visit learned about the ways to get in touch. */
export interface LeadVisit {
  forms: (Pick<LeadForm, 'kind' | 'fields' | 'captcha'> & { path: string })[];
  booking: string[];
  callTracking: string | null;
  /** The empty form: refused by the page itself, or passed on (then a tag that counts it may be right). */
  empty?: 'refused' | 'passed';
  /** The test enquiry: did the site confirm it? */
  test?: { path: string; sent: 'yes' | 'unclear' | 'no'; why?: string; moved: boolean };
}

export async function step(v: Visit, role: Role, def: Partial<StepDef>, shots?: { dir: string; prefix: string }): Promise<StepResult> {
  const full = { expect: [], expect_none: [], ...def } as StepDef;
  const res = await v.session.perform(full, shots ? { dir: shots.dir, name: `${shots.prefix}-${v.steps.length + 1}-${role}.jpg` } : undefined);
  v.steps.push(full);
  v.roles.push(role);
  if (res.ok) v.reached.add(role);
  return res;
}

export interface FunnelOptions {
  homePath: string;
  acceptSelector?: string;
  /** Path of the product page, or null when the site is not a shop (or none was found). */
  productPath: string | null;
  /** Cart page linked from the start page, for product pages that do not link to it. */
  cartPath?: string;
  /** Look for phone links, forms and booking pages (sites that sell by contact rather than by cart). */
  leads?: { contactPath?: string; tryEmptyForm: boolean };
  /** Another page to open when there is no product, so more than the homepage is seen. */
  otherPath?: string;
  shots?: { dir: string; prefix: string };
  /** Called when a step begins. */
  onStep?: (name: string) => void;
}

/** A browser error in words anyone understands. */
const why = (e?: string) => (!e ? '' : e.startsWith('BOTCHECK ') ? ': the site turned the audit away as an automated visitor' : e.startsWith('RUNAWAY ') ? `: the page ${e.slice(8)}` : /timeout/i.test(e) ? ': it did not react in time' : /ERR_|net::/.test(e) ? ': the connection failed' : '');

/** Items in the cart, for platforms that expose it; null when unknown. */
async function cartCount(s: Session): Promise<number | null> {
  return s.page.evaluate(async () => {
    const w = window as unknown as Record<string, unknown>;
    const get = async (p: string) => { try { const r = await fetch(p, { headers: { accept: 'application/json' } }); return r.ok ? await r.json() : null; } catch { return null; } };
    if (w.Shopify || w.Haravan) { const c = await get('/cart.js'); return typeof c?.item_count === 'number' ? c.item_count : null; }
    if (document.querySelector('.woocommerce, .woocommerce-page, body.woocommerce-no-js, link[href*="/plugins/woocommerce/"]')) { const c = await get('/wp-json/wc/store/v1/cart'); return typeof c?.items_count === 'number' ? c.items_count : null; }
    return null;
  }).catch(() => null);
}

/** Home → accept cookies → product → add to cart → cart → checkout, as one visitor on one device. */
export async function walk(session: Session, o: FunnelOptions): Promise<Visit> {
  const v: Visit = { session, steps: [], roles: [], reached: new Set(), addConfirmed: false };
  const go = async (role: Role, def: Partial<StepDef>) => { if (def.name) o.onStep?.(def.name); return step(v, role, def, o.shots); };

  const home = await go('home', { name: 'Open the start page', goto: o.homePath });
  if (!home.ok) { v.stopped = `The start page did not open${why(home.error)}`; return v; }
  const accept = o.acceptSelector ?? (await findBanner(session.page, 4000))?.accept?.selector;
  if (accept) {
    const visible = await session.page.locator(accept).first().isVisible().catch(() => false);
    if (visible) await go('accept', { name: 'Accept cookies', click: accept, consent: 'granted' });
  }
  if (!o.productPath) {
    if (o.leads) {
      v.buttons = await detectButtons(session.page, session.device);
      const at = o.leads.contactPath;
      if (at) await noteLeads(v);
      if (!at || (await go('contact', { name: 'Open the contact page', goto: at })).ok) await tryLeads(v, go, o.leads.tryEmptyForm);
    }
    if (o.otherPath && !o.leads?.contactPath) await go('browse', { name: 'Open another page', goto: o.otherPath });
    return v;
  }
  const product = await go('product', { name: 'Open a product', goto: o.productPath });
  if (!product.ok) { v.stopped = `The product page did not open${why(product.error)}`; return v; }
  // Let the page draw its form first, then choose.
  await findAddToCart(session, 1500);
  await chooseOptions(session, (def) => go('option', def));
  const add = await findAddToCart(session);
  if (!add) { v.stopped = 'No visible add-to-cart button on the product page'; return v; }
  if (add.disabled) { v.stopped = 'The add-to-cart button is disabled (sold out, or an option TagProof could not choose)'; return v; }
  const added = await go('add_to_cart', { name: 'Add to cart', click: add.selector });
  if (!added.ok) { v.stopped = `The add-to-cart button could not be clicked${why(added.error)}`; return v; }
  const count = await cartCount(session);
  v.addConfirmed = (count ?? 0) > 0;
  if (count === 0) {
    // The click did nothing (validation message, stock limit): its tracking cannot be judged.
    v.reached.delete('add_to_cart');
    v.stopped = 'The product was not added to the cart after the click, so tracking from there on could not be checked';
    return v;
  }

  const linked = await session.page.evaluate((re) => {
    const r = new RegExp(re, 'i');
    for (const a of document.querySelectorAll<HTMLAnchorElement>('a[href]')) {
      try { const u = new URL(a.href); if (u.origin === location.origin && r.test(u.pathname + u.search)) return u.pathname + u.search; } catch { /* not a URL */ }
    }
    const w = window as unknown as Record<string, unknown>;
    return w.Shopify || w.Haravan || w.Bizweb ? '/cart' : null;
  }, CART_LINK).catch(() => null);
  const cartHref = linked ?? o.cartPath;
  const here = new URL(session.page.url());
  if (cartHref && here.pathname + here.search !== cartHref) await go('cart', { name: 'Open the cart', goto: cartHref });
  let checkout = await findCheckout(session);
  if (!checkout && !cartHref) {
    // The cart is a drawer behind an icon, without a page of its own.
    const icon = await find(session, CART_TOGGLE, CART_TOGGLE_TEXT, ADD_TEXT);
    if (icon && (await go('cart', { name: 'Open the cart', click: icon.selector })).ok) checkout = await findCheckout(session);
  }
  if (checkout) v.addConfirmed = true;
  if (checkout?.disabled) {
    // "I agree to the terms" must be ticked by a person: agreeing to terms is not ours to do.
    v.stopped = 'The checkout button is disabled until the visitor confirms something (terms, delivery date)';
    return v;
  }
  if (!checkout) {
    if (count === null) {
      // No checkout button and no way to count items: the add-to-cart click may have failed.
      v.stopped = 'No checkout button was found after adding the product, so the checkout step was not checked';
    } else v.stopped = 'No checkout button was found in the cart';
    return v;
  }
  const paying = await session.page.locator('input[autocomplete^="cc-"], input[name*="cardnumber" i], iframe[src*="js.stripe.com"][title*="card" i]').first().isVisible().catch(() => false);
  if (paying) { v.reached.add('checkout'); return v; }
  const res = await go('checkout', { name: 'Go to checkout', click: checkout.selector });
  if (!res.ok) v.stopped = `The checkout ${res.error?.startsWith('BOTCHECK ') ? 'did not open' : 'button could not be clicked'}${why(res.error)}`;
  else if (!(await checkoutLoaded(session))) {
    v.reached.delete('checkout');
    v.stopped = 'The checkout did not finish loading, so what it sends was not judged';
  }
  return v;
}

/** Checkouts are often an empty frame first, and announce themselves to the tools only once they are filled. */
async function checkoutLoaded(session: Session): Promise<boolean> {
  const filled = () => session.page.evaluate(() => {
    const shown = (e: Element) => { const r = e.getBoundingClientRect(); return r.width > 1 && r.height > 1; };
    return [...document.querySelectorAll('input:not([type=hidden]), select, textarea, button, iframe')].some(shown) || (document.body?.innerText ?? '').trim().length > 80;
  }).catch(() => false);
  if (await filled()) return true;
  for (const until = Date.now() + 15_000; Date.now() < until;) {
    await pause(300);
    if (await filled()) { await session.settle(); return true; }
  }
  return false;
}

type Go = (role: Role, def: Partial<StepDef>) => Promise<StepResult>;

/** Remember the forms and booking pages of the page that is open. */
async function noteLeads(v: Visit): Promise<LeadForm[]> {
  const { forms, booking, callTracking } = await readLeads(v.session.page);
  const l = v.leads ?? { forms: [], booking: [], callTracking: null };
  const u = new URL(v.session.page.url());
  const path = u.pathname;
  for (const f of forms) if (!l.forms.some((x) => x.path === path && x.kind === f.kind && x.fields === f.fields)) l.forms.push({ path, kind: f.kind, fields: f.fields, captcha: f.captcha });
  v.leads = { ...l, booking: [...new Set([...l.booking, ...booking])], callTracking: l.callTracking ?? callTracking };
  return forms;
}

/** Click the phone and chat links, and press the send button of the empty form while nothing can leave the browser. */
async function tryLeads(v: Visit, go: Go, tryEmptyForm: boolean): Promise<void> {
  const { page } = v.session;
  const forms = await noteLeads(v);
  await holdContactLinks(page);
  const phone = await findContactLink(page, 'phone');
  if (phone) await go('call', { name: 'Click the phone number', click: phone });
  const chat = await findContactLink(page, 'chat');
  if (chat) await go('chat', { name: 'Click the chat link', click: chat });
  // Without a required field, "empty" could be a valid message.
  const form = forms.find((f) => f.submit >= 0 && f.required > 0 && !f.captcha);
  if (!tryEmptyForm || !form) return;
  const seal = await v.session.seal();
  try {
    const r = await go('empty_form', { name: 'Press send on the empty form', click: submitSelector(form) });
    if (r.ok) v.leads!.empty = seal.attempts() ? 'passed' : 'refused';
  } finally { await seal.open(); }
}

/** Asked for by the owner of the site: fill in the contact form once, send it, and open the thank-you page again. */
export async function sendTestLead(session: Session, o: { homePath: string; formPath: string; acceptSelector?: string; shots?: FunnelOptions['shots'] }): Promise<Visit> {
  const v: Visit = { session, steps: [], roles: [], reached: new Set(), addConfirmed: false };
  const go: Go = (role, def) => step(v, role, def, o.shots);
  const not = (why: string) => { v.leads = { ...(v.leads ?? { forms: [], booking: [], callTracking: null }), test: { path: o.formPath, sent: 'no', why, moved: false } }; return v; };
  if (!(await go('home', { name: 'Open the start page', goto: o.homePath })).ok) return not('the start page did not open');
  const accept = o.acceptSelector ?? (await findBanner(session.page, 4000))?.accept?.selector;
  if (accept && await session.page.locator(accept).first().isVisible().catch(() => false)) await go('accept', { name: 'Accept cookies', click: accept, consent: 'granted' });
  if (o.formPath !== o.homePath && !(await go('contact', { name: 'Open the page with the form', goto: o.formPath })).ok) return not('the page with the form did not open');
  const form = (await noteLeads(v))[0];
  if (!form) return not('no contact form was found on the page');
  await session.page.locator(formSelector(form)).first().scrollIntoViewIfNeeded({ timeout: 2000 }).catch(() => undefined);
  const why = await fillForm(session, form);
  if (why) return not(why);
  const outcome = await watchForThanks(session, form);
  const r = await go('test_lead', { name: 'Send the form', click: submitSelector(form) });
  if (!r.ok) return not('the send button could not be clicked');
  const { sent, moved } = await outcome();
  v.leads!.test = { path: o.formPath, sent, moved };
  const at = new URL(session.page.url());
  if (moved && at.origin === new URL(r.url).origin && sent === 'yes') await go('thanks', { name: 'Open the thank-you page again', goto: at.pathname + at.search });
  return v;
}
