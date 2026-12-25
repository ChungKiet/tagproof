/**
 * Functions that run inside the audited page. They only read the page (and mark nothing), and return selectors
 * that also work later in a journey file. Everything they need is inside the function body or passed as an
 * argument: Playwright sends their source text to the browser.
 */

export interface Clickable {
  selector: string;
  text: string;
  href?: string;
  disabled: boolean;
}

/** What to look for: patterns as strings, because regular expressions cannot be passed into the page. */
export interface FindQuery {
  /** Selectors tried first, in order (known platforms). */
  known: string[];
  /** Case-insensitive pattern the whole visible text must match. */
  text?: string;
  /** Never return an element whose text matches this. */
  not?: string;
  /** Only elements inside a container that talks about this (e.g. cookies). */
  near?: string;
  maxText?: number;
}

/** Find the first visible, clickable element for a query, searching open shadow roots too. */
export function findClickable(q: FindQuery): Clickable | null {
  const roots: (Document | ShadowRoot)[] = [document];
  for (let i = 0; i < roots.length; i++) {
    for (const el of roots[i].querySelectorAll('*')) if (el.shadowRoot) roots.push(el.shadowRoot);
  }
  const visible = (el: Element): boolean => {
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) return false;
    return (el as HTMLElement).checkVisibility?.({ checkOpacity: true, checkVisibilityCSS: true } as CheckVisibilityOptions) ?? true;
  };
  const textOf = (el: Element): string =>
    ((el as HTMLElement).innerText || (el as HTMLInputElement).value || el.getAttribute('aria-label') || el.getAttribute('title') || '').replace(/\s+/g, ' ').trim();
  const unique = (root: Document | ShadowRoot, sel: string, el: Element): boolean => {
    try { const all = root.querySelectorAll(sel); return all.length === 1 && all[0] === el; } catch { return false; }
  };
  // Ids and classes with long numbers or hashes are generated and change on the next deploy.
  const stable = (s: string): boolean => s.length < 60 && !/\d{4,}/.test(s) && !/^(css|sc|jsx|emotion)-/.test(s)
    && !s.split(/[-_]+/).some((x) => /^(?=.*\d)(?=.*[a-z])[a-z0-9]{5,}$/i.test(x));
  const localSelector = (el: Element): string => {
    const root = el.getRootNode() as Document | ShadowRoot;
    const tag = el.tagName.toLowerCase();
    if (el.id && stable(el.id) && unique(root, `#${CSS.escape(el.id)}`, el)) return `#${CSS.escape(el.id)}`;
    for (const a of ['data-testid', 'data-test', 'data-qa', 'data-cy', 'data-role', 'data-action', 'name', 'aria-label']) {
      const v = el.getAttribute(a);
      if (v && v.length < 60 && unique(root, `${tag}[${a}=${JSON.stringify(v)}]`, el)) return `${tag}[${a}=${JSON.stringify(v)}]`;
    }
    const classes = [...el.classList].filter(stable);
    for (const c of classes) if (unique(root, `${tag}.${CSS.escape(c)}`, el)) return `${tag}.${CSS.escape(c)}`;
    if (classes.length > 1) {
      const all = tag + classes.map((c) => `.${CSS.escape(c)}`).join('');
      if (unique(root, all, el)) return all;
    }
    // What the button says stays the same on every page; its position does not.
    // XPath, because Playwright's text selectors miss a button whose text sits in a span.
    const says = (e: Element) => (e.textContent ?? '').replace(/[ \t\r\n]+/g, ' ').trim();
    const label = says(el);
    if (root === document && /^(button|a)$/.test(tag) && label && label.length <= 40 && !label.includes('"') && [...root.querySelectorAll(tag)].filter((e) => says(e) === label).length === 1) return `xpath=//${tag}[normalize-space()="${label}"]`;
    // Position under the nearest ancestor that has a stable id.
    const parts: string[] = [];
    let cur: Element | null = el;
    while (cur && cur !== document.documentElement) {
      if (cur !== el && cur.id && stable(cur.id) && unique(root, `#${CSS.escape(cur.id)}`, cur)) { parts.unshift(`#${CSS.escape(cur.id)}`); break; }
      const parent: Element | null = cur.parentElement;
      const siblings: Element[] = parent ? [...parent.children].filter((s) => s.tagName === cur!.tagName) : [cur];
      parts.unshift(cur.tagName.toLowerCase() + (siblings.length > 1 ? `:nth-of-type(${siblings.indexOf(cur) + 1})` : ''));
      cur = parent;
    }
    return parts.join(' > ');
  };
  // Playwright's descendant combinator crosses shadow roots, so an element in one is addressed through its host.
  const selectorFor = (el: Element): string => {
    const own = localSelector(el);
    const host = (el.getRootNode() as ShadowRoot).host;
    if (!host) return own;
    const matches = roots.reduce((n, r) => { try { return n + r.querySelectorAll(own).length; } catch { return n; } }, 0);
    return matches === 1 ? own : `${selectorFor(host)} ${own}`;
  };
  const out = (el: Element, selector?: string): Clickable => ({
    selector: selector ?? selectorFor(el),
    text: textOf(el).slice(0, 80),
    href: (el as HTMLAnchorElement).href || undefined,
    disabled: (el as HTMLButtonElement).disabled === true || el.getAttribute('aria-disabled') === 'true' || el.classList.contains('disabled'),
  });
  const not = q.not ? new RegExp(q.not, 'iu') : null;

  for (const sel of q.known) {
    for (const root of roots) {
      let els: Element[] = [];
      try { els = [...root.querySelectorAll(sel)]; } catch { continue; }
      const shown = els.filter((el) => visible(el) && !(not && not.test(textOf(el))));
      // Keep the readable platform selector; when it also matches hidden copies, take the visible one.
      if (shown.length) return out(shown[0], els.length === 1 ? sel : `${sel} >> visible=true`);
    }
  }
  if (!q.text) return null;
  // innerText leaves out shadow roots, where some banners keep their whole text.
  const deepText = (node: Node, left = 7000): string => {
    if (node.nodeType === 3) return node.textContent ?? '';
    if (node instanceof Element && /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE)$/.test(node.tagName)) return '';
    let t = '';
    for (const c of [...((node as Element).shadowRoot?.childNodes ?? []), ...node.childNodes]) {
      t += ` ${deepText(c, left - t.length)}`;
      if (t.length > left) break;
    }
    return t;
  };
  const re = new RegExp(q.text, 'iu');
  const near = q.near ? new RegExp(q.near, 'iu') : null;
  const max = q.maxText ?? 40;
  for (const root of roots) {
    for (const el of root.querySelectorAll('button, a, [role=button], input[type=button], input[type=submit]')) {
      const text = textOf(el);
      if (!text || text.length > max || !re.test(text) || (not && not.test(text)) || !visible(el)) continue;
      if (near) {
        let box: Element | null = el;
        let found = false;
        for (let i = 0; i < 25 && box && (box !== document.body || window !== window.top); i++) {
          const t = deepText(box);
          if (t.length > 6000) break;
          if (near.test(t.replace(text, ''))) { found = true; break; }
          box = box.parentElement ?? ((box.getRootNode() as ShadowRoot).host ?? null);
        }
        if (!found) continue;
      }
      return out(el);
    }
  }
  return null;
}

export interface PageFacts {
  platform: string | null;
  title: string;
  lang: string;
  isProduct: boolean;
  price: number | null;
  currency: string | null;
  /** Same-origin links with what the page shows about them. */
  links: { href: string; text: string; nearPrice: boolean; hasImage: boolean; /** In a card that has its own add-to-cart. */ card?: boolean }[];
  /** Text of a page that only checks whether the visitor is human. */
  challenge: boolean;
  shopifyRoot: string | null;
}

/** Platform, product data and links of the current page. */
export function readPage(): PageFacts {
  const w = window as unknown as Record<string, unknown>;
  const html = document.documentElement;
  const has = (sel: string) => !!document.querySelector(sel);
  const src = [...document.querySelectorAll('script[src], link[href]')].map((e) => e.getAttribute('src') ?? e.getAttribute('href') ?? '').join('\n');
  const generator = document.querySelector('meta[name=generator]')?.getAttribute('content') ?? '';
  const platform =
    w.Haravan || /hstatic\.net/.test(src) ? 'Haravan'
      : w.Bizweb || /bizweb\.dktcdn\.net/.test(src) ? 'Sapo'
        : w.Shopify || /cdn\.shopify\.com|\/cdn\/shop\//.test(src) ? 'Shopify'
          : has('body.woocommerce, body.woocommerce-page, body.woocommerce-no-js') || /\/plugins\/woocommerce\//.test(src) || /WooCommerce/i.test(generator) ? 'WooCommerce'
            : /static\/version\d+|\/Magento_/.test(src) || has('script[type="text/x-magento-init"]') ? 'Magento'
              : w.prestashop || /PrestaShop/i.test(generator) ? 'PrestaShop'
                : /bigcommerce\.com/.test(src) || w.BCData ? 'BigCommerce'
                  : /Shopware/i.test(generator) || has('[data-add-to-cart]') && has('.is-ctl-product') ? 'Shopware'
                    : /wixstatic\.com|parastorage\.com/.test(src) || /Wix/i.test(generator) ? 'Wix'
                      : /squarespace/i.test(src) || w.Static && /squarespace/i.test(generator) ? 'Squarespace'
                        : /webflow/i.test(generator) || html.hasAttribute('data-wf-site') ? 'Webflow'
                          : /WordPress/i.test(generator) || /\/wp-(content|includes)\//.test(src) ? 'WordPress'
                            : null;

  // schema.org Product, as JSON-LD or microdata.
  let product: Record<string, unknown> | null = null;
  const walk = (v: unknown, depth: number): void => {
    if (product || !v || typeof v !== 'object' || depth > 5) return;
    if (Array.isArray(v)) { v.forEach((x) => walk(x, depth + 1)); return; }
    const o = v as Record<string, unknown>;
    const t = ([] as unknown[]).concat(o['@type']).map(String);
    if (t.some((x) => /(^|\/)Product(Group)?$/.test(x)) && (o.offers || o.hasVariant)) { product = o; return; }
    if (t.some((x) => /ItemList|CollectionPage|BreadcrumbList/.test(x))) return;
    for (const k of ['@graph', 'mainEntity']) walk(o[k], depth + 1);
  };
  for (const s of document.querySelectorAll('script[type="application/ld+json"]')) {
    try { walk(JSON.parse(s.textContent ?? ''), 0); } catch { /* invalid JSON-LD */ }
  }
  const ogType = document.querySelector('meta[property="og:type"]')?.getAttribute('content') ?? '';
  const offersRaw = (product as Record<string, unknown> | null)?.offers;
  const offer = (Array.isArray(offersRaw) ? offersRaw[0] : offersRaw) as Record<string, unknown> | undefined;
  const priceRaw = offer?.price ?? offer?.lowPrice ?? document.querySelector('meta[property="product:price:amount"], meta[property="og:price:amount"]')?.getAttribute('content');
  const price = priceRaw === undefined || priceRaw === null || Number.isNaN(Number(priceRaw)) ? null : Number(priceRaw);
  const currency = String(offer?.priceCurrency ?? document.querySelector('meta[property="product:price:currency"], meta[property="og:price:currency"]')?.getAttribute('content') ?? '') || null;

  const PRICE = /([$€£¥₫₹₩]|\b(USD|EUR|GBP|VND|AUD|CAD|kr|zł|CHF)\b)\s?\d|\d\s?([$€£¥₫₹₩đ]|(USD|EUR|GBP|VND|kr|zł|CHF)\b)/;
  const seen = new Set<string>();
  const links: PageFacts['links'] = [];
  for (const a of document.querySelectorAll<HTMLAnchorElement>('a[href]')) {
    let u: URL;
    try { u = new URL(a.href); } catch { continue; }
    if (u.origin !== location.origin || !/^https?:$/.test(u.protocol)) continue;
    u.hash = '';
    if (seen.has(u.href)) continue;
    seen.add(u.href);
    let box: Element | null = a;
    let nearPrice = false;
    for (let i = 0; i < 4 && box; i++) {
      const t = box.textContent ?? '';
      if (t.length > 600) break;
      if (PRICE.test(t)) { nearPrice = true; break; }
      box = box.parentElement;
    }
    const inCard = a.closest('li, article, [data-product-id], [data-product], [class*="product-card" i], [class*="product-item" i]');
    const card = !!inCard && (inCard.textContent ?? '').length < 1500
      && !!inCard.querySelector('a[href*="action=add"], a[href*="add-to-cart="], form[action*="/cart/add"], [data-product_id], [data-product-id], button[class*="add-to-cart" i], button[class*="addtocart" i]');
    links.push({ ...(card ? { card } : {}), href: u.href, text: (a.innerText || '').replace(/\s+/g, ' ').trim().slice(0, 80), nearPrice, hasImage: !!a.querySelector('img, picture, svg') || !!a.closest('li, article')?.querySelector('img') });
    if (links.length >= 600) break;
  }

  const bodyText = (document.body?.innerText ?? '').slice(0, 3000);
  const challenge = /^(just a moment|attention required|access denied|verify(ing)? (you are|that you)|are you a robot|security check|pardon our interruption)/i.test(document.title.trim())
    || has('#challenge-form, #cf-challenge-running, #px-captcha, iframe[src*="captcha-delivery.com"]')
    || (bodyText.length < 600 && /verify (that )?you are (a )?human|checking your browser|enable javascript and cookies to continue/i.test(bodyText));
  const routes = (w.Shopify as { routes?: { root?: string } } | undefined)?.routes;
  return {
    platform, title: document.title, lang: html.lang || '', isProduct: !!product || /product/i.test(ogType), price, currency, links, challenge,
    shopifyRoot: routes?.root ?? null,
  };
}

/** Products from the platform's own public catalogue endpoint: reliable, and only ones that can be bought. */
export async function platformProducts(arg: { platform: string | null; root: string }): Promise<string[]> {
  const get = async (path: string): Promise<unknown> => {
    try {
      const ctl = new AbortController();
      const timer = setTimeout(() => ctl.abort(), 8000);
      const r = await fetch(path, { headers: { accept: 'application/json' }, signal: ctl.signal });
      clearTimeout(timer);
      return r.ok ? await r.json() : null;
    } catch { return null; }
  };
  if (arg.platform === 'Shopify' || arg.platform === 'Haravan') {
    const j = await get(`${arg.root}products.json?limit=50`) as { products?: { handle: string; variants?: { available?: boolean; price?: string; title?: string }[] }[] } | null;
    const ok = (j?.products ?? []).filter((p) => p.variants?.some((v) => v.available !== false && Number(v.price) > 0));
    // One variant means no size or colour to choose first.
    ok.sort((a, b) => (a.variants!.length === 1 ? 0 : 1) - (b.variants!.length === 1 ? 0 : 1));
    return ok.slice(0, 4).map((p) => `${arg.root}products/${p.handle}`);
  }
  if (arg.platform === 'WooCommerce') {
    const j = await get('/wp-json/wc/store/v1/products?per_page=20&type=simple&stock_status=instock') as { permalink?: string; is_purchasable?: boolean; is_in_stock?: boolean; prices?: { price?: string } }[] | null;
    return (Array.isArray(j) ? j : [])
      .filter((p) => p.permalink && p.is_purchasable !== false && p.is_in_stock !== false && Number(p.prices?.price ?? 1) > 0)
      .slice(0, 4).map((p) => { const u = new URL(p.permalink!); return u.origin === location.origin ? u.pathname + u.search : ''; }).filter(Boolean);
  }
  return [];
}

export interface OptionToPick { kind: 'select' | 'click'; selector: string; value?: string }

/** Size / colour choices of a product that still need an answer before it can go in the cart. */
export function missingOptions(): OptionToPick[] {
  const vis = (el: Element) => { const r = el.getBoundingClientRect(); return r.width > 1 && r.height > 1; };
  const uniq = (sel: string) => { try { return document.querySelectorAll(sel).length === 1; } catch { return false; } };
  const out: OptionToPick[] = [];
  const forms = [...document.querySelectorAll('form')].filter((f) => /cart|basket|warenkorb|panier/i.test(`${f.action} ${f.className} ${f.id}`));
  for (const form of forms.slice(0, 2)) {
    for (const s of form.querySelectorAll('select')) {
      if (!vis(s) || s.value) continue;
      const opt = [...s.options].find((o) => o.value && !o.disabled);
      const sel = s.id ? `#${CSS.escape(s.id)}` : s.name ? `select[name=${JSON.stringify(s.name)}]` : '';
      if (opt && sel && uniq(sel)) out.push({ kind: 'select', selector: sel, value: opt.value });
    }
    const groups = new Map<string, HTMLInputElement[]>();
    for (const r of form.querySelectorAll<HTMLInputElement>('input[type=radio]')) groups.set(r.name, [...(groups.get(r.name) ?? []), r]);
    for (const rs of groups.values()) {
      if (rs.some((r) => r.checked)) continue;
      const r = rs.find((x) => !x.disabled);
      const label = r?.id ? `label[for=${JSON.stringify(r.id)}]` : '';
      if (label && uniq(label)) out.push({ kind: 'click', selector: label });
    }
  }
  return out.slice(0, 4);
}

/**
 * The next size / colour a shop offers as plain buttons (React storefronts), or null when every group has a
 * choice. Buttons only count next to the button that adds to the cart, in groups of siblings, and never when
 * they say that they do something else. Returns what identifies the button, because such markup has no stable ids.
 */
export function nextButtonOption(arg: { add: string; not: string; done: string[] }): { selector: string; group: string } | null {
  const vis = (el: Element) => { const r = el.getBoundingClientRect(); return r.width > 1 && r.height > 1; };
  const text = (el: Element) => ((el as HTMLElement).innerText || el.getAttribute('aria-label') || el.getAttribute('title') || '').replace(/\s+/g, ' ').trim();
  const add = new RegExp(arg.add, 'iu');
  const not = new RegExp(arg.not, 'iu');
  const choose = /^(select|choose|pick) .{0,25}(option|size|colou?r|variant)s?$|^(chọn) .{0,25}$/i;
  const submit = [...document.querySelectorAll('form button, form input[type=submit]')].find((b) => vis(b) && (add.test(text(b)) || choose.test(text(b))));
  const form = submit?.closest('form');
  if (!form || !submit) return null;
  const other = /image|slide|thumb|previous|next|quantit|increase|decrease|wish|favou?rite|compare|share|review|description|detail|shipping|return|close|zoom|guide|chart|subscribe|menu|search|sign ?in|login|checkout|delivery|pick ?up/i;
  const isOption = (b: Element) => {
    const t = `${text(b)} ${b.getAttribute('aria-label') ?? ''}`;
    return b !== submit && vis(b) && t.trim().length > 0 && t.length < 90 && !other.test(t) && !not.test(t) && !add.test(text(b))
      && (b as HTMLButtonElement).type !== 'submit' && !b.hasAttribute('aria-expanded') && !b.hasAttribute('aria-haspopup');
  };
  const groups = new Map<Element, Element[]>();
  for (const b of form.querySelectorAll('button, [role=radio]')) {
    if (!isOption(b)) continue;
    // Each option often sits in a wrapper of its own: go up while the wrapper holds nothing but this option.
    let box = b.parentElement;
    while (box && box !== form && box.querySelectorAll('button, [role=radio]').length === 1) box = box.parentElement;
    if (box) groups.set(box, [...(groups.get(box) ?? []), b]);
  }
  const chosen = (b: Element) => ['aria-pressed', 'aria-checked', 'aria-selected', 'data-selected'].some((a) => b.getAttribute(a) === 'true')
    || /^(checked|on|active|selected)$/.test(b.getAttribute('data-state') ?? '') || /(^|[-_\s])(is-)?(selected|active|checked)([-_\s]|$)/i.test(String(b.className)) || /selected/i.test(b.getAttribute('aria-label') ?? '');
  for (const bs of groups.values()) {
    if (bs.length < 2 && !/option|size|colou?r/i.test(bs[0].getAttribute('aria-label') ?? '')) continue;
    // One group is known by its options, whatever the page redraws.
    const group = bs.map((b) => b.getAttribute('aria-label') ?? text(b)).join('|').slice(0, 200);
    const first = (bs[0].getAttribute('aria-label') ?? text(bs[0])).slice(0, 60);
    if (arg.done.includes(first) || bs.some(chosen)) continue;
    const b = bs.find((x) => !(x as HTMLButtonElement).disabled && x.getAttribute('aria-disabled') !== 'true');
    if (!b) continue;
    const tag = b.tagName.toLowerCase();
    const label = b.getAttribute('aria-label');
    return { selector: label ? `form ${tag}[aria-label=${JSON.stringify(label)}] >> visible=true` : `xpath=//form//${tag}[normalize-space()="${(b.textContent ?? '').replace(/[ \t\r\n]+/g, ' ').trim()}"] >> visible=true`, group: first || group };
  }
  return null;
}

/** How many different add-to-cart buttons a page shows: one or two on a product page, one per card on a listing. */
export function countButtons(pattern: string): number {
  const re = new RegExp(pattern, 'iu');
  return [...document.querySelectorAll('button, a, input[type=submit], [role=button]')].filter((b) => {
    const r = b.getBoundingClientRect();
    return r.width > 1 && r.height > 1 && re.test(((b as HTMLElement).innerText || (b as HTMLInputElement).value || b.getAttribute('aria-label') || '').replace(/\s+/g, ' ').trim());
  }).length;
}
