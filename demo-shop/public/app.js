(function () {
  // A page whose template lacks the tag snippet still works; it just tracks nothing.
  window.track = window.track || { ga4() {}, meta() {}, tiktok() {}, gads() {}, server() {}, sha256: async () => '', consentState: () => ({}),
    FIXED: !!window.__DEMO_FIXED__, GTM: false, consent: () => localStorage.getItem('consent') };
  const { FIXED, GTM, consent } = window.track;
  // In GTM mode the page sends nothing itself: it pushes ecommerce events and the container does the rest.
  const ga4 = GTM ? () => {} : window.track.ga4;
  const meta = GTM ? () => {} : window.track.meta;
  // The site hands every ecommerce event to the dataLayer in both modes, as most shops do.
  const ecommerce = (event, data) => {
    window.dataLayer.push({ ecommerce: null }); // clear the previous event's items (GTM merges arrays by index)
    window.dataLayer.push({ event, ecommerce: data });
  };
  const choose = (choice) => {
    localStorage.setItem('consent', choice);
    if (GTM) window.gtag('consent', 'update', window.track.consentState(choice));
    window.dataLayer.push({ event: 'consent_update', consent: choice });
  };
  const PRODUCTS = {
    p1: { id: 'p1', name: 'Ceramic Mug', price: 24.0, category: 'Kitchen', img: '☕' },
    p2: { id: 'p2', name: 'Linen Tote Bag', price: 19.5, category: 'Bags', img: '👜' },
  };
  const SHIPPING = 5.0;
  const CURRENCY = 'USD';
  const money = (n) => '$' + n.toFixed(2);
  const cart = () => JSON.parse(localStorage.getItem('cart') || '[]');
  const saveCart = (c) => localStorage.setItem('cart', JSON.stringify(c));
  const cartLines = () => cart().map((l) => ({ ...PRODUCTS[l.id], qty: l.qty }));
  const subtotal = () => cartLines().reduce((s, l) => s + l.price * l.qty, 0);
  const asItem = (p, qty = 1) => ({ item_id: p.id, item_name: p.name, price: p.price, quantity: qty, item_category: p.category });
  const $ = (s) => document.querySelector(s);
  const later = (fn) => setTimeout(fn, 150); // give beacons time to leave before navigating

  function header() {
    const count = cart().reduce((n, l) => n + l.qty, 0);
    $('#header').innerHTML = `<a href="/" class="logo">TagProof&nbsp;Demo&nbsp;Shop</a><a href="/cart.html" data-testid="cart-link">Cart (${count})</a>`;
  }

  function footer() {
    const el = document.createElement('footer');
    el.className = 'site-footer';
    el.innerHTML = `<a href="/about">About</a><a href="/blog">Journal</a><a href="/help">Help</a>` +
      // BUG (crawl): the footer still links to the returns page that was merged into Help.
      (FIXED ? '' : '<a href="/returns.html">Returns</a>');
    document.body.appendChild(el);
  }

  const POSTS = {
    'how-we-glaze-our-mugs': 'How we glaze our mugs',
    'caring-for-linen-bags': 'Caring for linen bags',
    'behind-the-scenes-at-the-studio': 'Behind the scenes at the studio',
    'a-guide-to-gift-wrapping': 'A guide to gift wrapping',
  };

  function banner() {
    if (consent()) return;
    const el = document.createElement('div');
    el.className = 'consent';
    el.innerHTML = `<p>We use cookies for analytics and ads.</p>
      <button id="consent-reject" class="secondary">Reject</button>
      <button id="consent-accept">Accept all</button>`;
    document.body.appendChild(el);
    $('#consent-accept').onclick = () => {
      choose('granted');
      el.remove();
      if (FIXED && !GTM) window.track.loadPixels?.(); // now allowed
      if (FIXED) meta('PageView');
    };
    $('#consent-reject').onclick = () => { choose('denied'); el.remove(); };
  }

  function pageView() {
    ga4('page_view');
    meta('PageView');
  }

  const pages = {
    about() {
      $('#main').innerHTML = '<h1>About us</h1><p>Two potters and a sewing machine, since 2019.</p>';
    },
    help() {
      $('#main').innerHTML = '<h1>Help centre</h1><h2>Returns</h2><p>Send items back within 30 days.</p><h2>Shipping</h2><p>Flat $5, 2–4 days.</p>';
    },
    newsletter() {
      $('#main').innerHTML = '<h1>Newsletter</h1><p>Your subscription is confirmed.</p>';
    },
    blog() {
      $('#main').innerHTML = `<h1>Journal</h1><ul class="posts">${Object.entries(POSTS).map(([slug, title]) => `<li><a href="/blog/${slug}">${title}</a></li>`).join('')}</ul>`;
    },
    post() {
      const slug = location.pathname.split('/').pop();
      document.title = (POSTS[slug] || 'Journal') + ' · TagProof Demo Shop';
      $('#main').innerHTML = `<article><h1>${POSTS[slug] || 'Journal'}</h1><p>Notes from the studio.</p>` +
        // BUG (crawl): an editor pasted the confirmation link from their own inbox, email address included.
        (slug === 'how-we-glaze-our-mugs' ? `<p><a href="/newsletter${FIXED ? '' : '?email=jane.doe%40example.com&status=confirmed'}">Get new posts by email</a></p>` : '') +
        '<p><a href="/blog">All posts</a></p></article>';
    },
    home() {
      $('#main').innerHTML = `<h1>Handmade goods</h1><div class="grid">${Object.values(PRODUCTS).map((p) => `
        <a class="card" href="/product.html?id=${p.id}" data-testid="product-${p.id}">
          <div class="img">${p.img}</div><strong>${p.name}</strong><span>${money(p.price)}</span></a>`).join('')}</div>`;
    },
    product() {
      const p = PRODUCTS[new URLSearchParams(location.search).get('id')] || PRODUCTS.p1;
      document.title = p.name + ' · TagProof Demo Shop';
      $('#main').innerHTML = `<div class="product"><div class="img big">${p.img}</div><div>
        <h1>${p.name}</h1><p class="price">${money(p.price)}</p>
        <button class="desktop-only" data-testid="add-to-cart">Add to cart</button>
        <p id="added" hidden>Added! <a href="/cart.html" data-testid="go-to-cart">View cart</a></p></div></div>
        <div class="sticky mobile-only"><span>${money(p.price)}</span><button data-testid="add-to-cart-mobile">Add to cart</button></div>`;
      // BUG (view_item): price missing from items, value sent as text instead of a number.
      if (FIXED) ga4('view_item', { currency: CURRENCY, value: p.price }, [asItem(p)]);
      else ga4('view_item', { currency: CURRENCY, value: p.price.toFixed(2) }, [{ item_id: p.id, item_name: p.name, quantity: 1 }]);
      const viewId = window.track.SERVER ? 'view-' + p.id + '-' + Date.now() : undefined;
      meta('ViewContent', { content_ids: [p.id], content_type: 'product', value: p.price, currency: CURRENCY }, viewId);
      window.track.server('view', { product: { id: p.id, price: p.price }, eventId: viewId });
      ecommerce('view_item', { currency: CURRENCY, value: p.price, items: [asItem(p)] });

      const add = (tracked) => {
        const c = cart();
        const line = c.find((l) => l.id === p.id);
        if (line) line.qty += 1; else c.push({ id: p.id, qty: 1 });
        saveCart(c);
        header();
        $('#added').hidden = false;
        document.querySelector('.sticky').innerHTML = `<a href="/cart.html" data-testid="go-to-cart">View cart</a>`;
        if (tracked) {
          ga4('add_to_cart', { currency: CURRENCY, value: p.price }, [asItem(p)]);
          meta('AddToCart', { content_ids: [p.id], content_type: 'product', value: p.price, currency: CURRENCY });
          ecommerce('add_to_cart', { currency: CURRENCY, value: p.price, items: [asItem(p)] });
        }
      };
      $('[data-testid=add-to-cart]').onclick = () => add(true);
      // BUG (mobile): the sticky mobile button was added later and nobody wired the tracking.
      $('[data-testid=add-to-cart-mobile]').onclick = () => add(FIXED && !window.__DEMO_MOBILE_CART__);
    },
    cart() {
      const lines = cartLines();
      $('#main').innerHTML = `<h1>Your cart</h1>${lines.length ? `<table class="lines">${lines.map((l) => `<tr><td>${l.img} ${l.name}</td><td>× ${l.qty}</td><td>${money(l.price * l.qty)}</td></tr>`).join('')}
        <tr class="total"><td>Subtotal</td><td></td><td data-testid="subtotal">${money(subtotal())}</td></tr></table>
        <button data-testid="checkout">Checkout</button>` : '<p>Your cart is empty.</p>'}`;
      const btn = $('[data-testid=checkout]');
      if (btn) btn.onclick = () => {
        ga4('begin_checkout', { currency: CURRENCY, value: subtotal() }, lines.map((l) => asItem(l, l.qty)));
        meta('InitiateCheckout', { value: subtotal(), currency: CURRENCY, num_items: lines.length });
        ecommerce('begin_checkout', { currency: CURRENCY, value: subtotal(), items: lines.map((l) => asItem(l, l.qty)) });
        later(() => (location.href = '/checkout.html'));
      };
    },
    checkout() {
      const total = subtotal() + SHIPPING;
      $('#main').innerHTML = `<h1>Checkout</h1><form id="form" class="form">
        <label>Email <input id="email" type="email" required></label>
        <label>Full name <input id="name" required></label>
        <table class="lines"><tr><td>Subtotal</td><td>${money(subtotal())}</td></tr><tr><td>Shipping</td><td>${money(SHIPPING)}</td></tr>
        <tr class="total"><td>Total</td><td data-testid="order-total">${money(total)}</td></tr></table>
        <button data-testid="place-order" type="submit">Place order</button></form>`;
      $('#form').onsubmit = (e) => {
        e.preventDefault();
        const order = { id: 'ORD-' + Math.floor(100000 + Math.random() * 900000), lines: cartLines(), subtotal: subtotal(), shipping: SHIPPING, total, email: $('#email').value };
        sessionStorage.setItem('lastOrder', JSON.stringify(order));
        // BUG (PII): the email is put in the confirmation URL, so every tag on that page sends it.
        const email = encodeURIComponent($('#email').value);
        location.href = '/thank-you.html?order=' + order.id + (FIXED ? '' : '&email=' + email);
      };
    },
    thanks() {
      const order = JSON.parse(sessionStorage.getItem('lastOrder') || 'null');
      if (!order) { $('#main').innerHTML = '<p>No order found.</p>'; return; }
      saveCart([]);
      header();
      $('#main').innerHTML = `<h1>Thank you!</h1><p>Order <strong>${order.id}</strong> is confirmed.</p>
        <table class="lines"><tr><td>Subtotal</td><td data-testid="order-subtotal">${money(order.subtotal)}</td></tr><tr><td>Shipping</td><td>${money(order.shipping)}</td></tr>
        <tr class="total"><td>Total paid</td><td data-testid="order-total">${money(order.total)}</td></tr></table>`;

      // BUG (reload): no guard, so reloading the page or pressing back re-sends the purchase.
      const key = 'tracked_' + order.id;
      if (FIXED && sessionStorage.getItem(key)) return;
      sessionStorage.setItem(key, '1');

      const items = order.lines.map((l) => asItem(l, l.qty));
      window.dataLayer.push({ ecommerce: null });
      // GA4's value is the goods only (Google: "Don't include shipping or tax"). Ad tools get the order total.
      window.dataLayer.push({ event: 'purchase', order_total: order.total, ecommerce: { transaction_id: order.id, value: order.subtotal, currency: CURRENCY, shipping: order.shipping, items } });
      if (GTM) return; // the container sends the purchase to every vendor
      // BUG (value): the GA4 tag maps the order total, although shipping is sent on its own.
      const sendGa4 = () => ga4('purchase', { transaction_id: order.id, value: FIXED ? order.subtotal : order.total, currency: CURRENCY, shipping: order.shipping }, items);
      sendGa4();
      // BUG (duplicate): a second trigger fires the same purchase tag again.
      if (!FIXED) sendGa4();
      // BUG (Meta): no currency and no eventID, so Conversions API events cannot be deduplicated.
      const metaData = { value: order.total, content_ids: items.map((i) => i.item_id), content_type: 'product', order_id: order.id };
      if (FIXED) metaData.currency = CURRENCY;
      meta('Purchase', metaData, FIXED ? 'purchase-' + order.id : undefined);

      // BUG (Google Ads): the conversion tag has no transaction_id, so Google Ads cannot drop repeat conversions.
      // BUG (Google Ads value): it reports the subtotal while the other ad tools report the order total.
      window.track.gads('demoPurchase', { value: FIXED ? order.total : order.subtotal, currency: CURRENCY, transaction_id: FIXED ? order.id : undefined });

      // BUG (TikTok): advanced matching sends the raw email instead of its SHA-256 hash.
      const tiktokProps = {
        value: order.total, currency: CURRENCY, content_type: 'product', order_id: order.id,
        contents: items.map((i) => ({ content_id: i.item_id, content_name: i.item_name, price: i.price, quantity: i.quantity })),
      };
      const sendTikTok = (email) => window.track.tiktok('CompletePayment', tiktokProps, 'purchase-' + order.id, { email });
      if (FIXED) window.track.sha256(order.email || '').then(sendTikTok);
      else sendTikTok(order.email || '');

      // The backend sends the same purchase to the Conversions API / Events API, with the same event id.
      window.track.server('purchase', { order, eventId: 'purchase-' + order.id });
    },
  };

  window.dataLayer = window.dataLayer || [];
  header();
  footer();
  banner();
  pageView();
  pages[document.body.dataset.page]();
})();
