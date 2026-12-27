// Tiny static server for the demo shop. `--fixed` serves correct tracking; default serves the broken one.
// `--only mobile-cart` serves the fixed shop with that one bug left in (docs/cases/mobile-cart.md).
// `--gtm broken|fixed` serves the correct site with its tracking run by a GTM container
// (examples/demo-shop/gtm-container.json or gtm-container.fixed.json), loaded from /gtm.js?id=GTM-DEMO123
// like a real container and executed by demo-shop/public/minigtm.js.
// `--server-events <url>` turns on the shop's backend conversions: it sends Meta Conversions API, GA4 Measurement
// Protocol and TikTok Events API calls to that base URL (a `tagproof run --server-sink` sink), with seeded bugs
// in the broken mode.
import { createHash, randomUUID } from 'node:crypto';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), 'public');
const TYPES = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8', '.svg': 'image/svg+xml' };

const CONTAINERS = { broken: 'gtm-container.json', fixed: 'gtm-container.fixed.json' };
export const BLOG_POSTS = ['how-we-glaze-our-mugs', 'caring-for-linen-bags', 'behind-the-scenes-at-the-studio', 'a-guide-to-gift-wrapping'];

// Clean URLs → files.
const ROUTES = { '/': 'index.html', '/about': 'about.html', '/blog': 'blog.html', '/help': 'help.html', '/newsletter': 'newsletter.html' };
const route = (p) => ROUTES[p] ?? (/^\/blog\/[a-z0-9-]+$/.test(p) && BLOG_POSTS.includes(p.slice(6)) ? 'blog-post.html' : p.slice(1));

// Site-wide template bugs of the broken shop, found by `tagproof crawl` (journeys never visit these pages).
const TEMPLATE_BUGS = {
  // BUG (crawl): the About page template was built separately and never got the tag snippet.
  'about.html': (html) => html.replace('<script src="/tracking.js"></script>', ''),
  // BUG (crawl): the blog CMS template has a hard-coded gtag snippet on top of the site's tags:
  // gtag.js loads twice and every article sends page_view twice.
  'blog-post.html': (html) => html.replace('</head>',
    '<script async src="https://www.googletagmanager.com/gtag/js?id=G-DEMO12345"></script>' +
    "<script>/* pasted from an old gtag install */ window.addEventListener('DOMContentLoaded', function () { window.track.ga4('page_view'); });</script></head>"),
  // BUG (crawl): the help centre still sends to the GA4 test property.
  'help.html': (html) => html.replace('<script src="/tracking.js"></script>', '<script src="/tracking.js" data-ga4="G-TEST99999"></script>'),
};

const PIXEL_ID = '1234567890';
const TIKTOK_ID = 'CDEMO0TIKTOK0PIXEL0';
const GA4_ID = 'G-DEMO12345';
const sha256 = (v) => createHash('sha256').update(String(v).trim().toLowerCase()).digest('hex');

/** What the shop's backend sends to the vendors' server APIs for one browser report. */
export function serverCalls(fixed, e, ua) {
  const now = Date.now();
  const calls = [];
  const meta = (event) => calls.push({ path: `/v19.0/${PIXEL_ID}/events`, body: { data: [event] } });
  const user = (extra = {}) => ({
    client_user_agent: ua,
    client_ip_address: '127.0.0.1',
    // BUG (CAPI match keys): the backend never reads the _fbp cookie.
    ...(fixed ? { fbp: e.fbp } : {}),
    ...extra,
  });

  if (e.kind === 'view') {
    // BUG (CAPI consent): the backend sends server events whatever the user chose on the banner.
    if (fixed && e.consent !== 'granted') return calls;
    meta({
      event_name: 'ViewContent',
      // BUG (CAPI dedup): the backend makes its own id instead of reusing the one the pixel sent.
      event_id: fixed ? e.eventId : 'vc-' + randomUUID(),
      event_time: Math.floor(now / 1000),
      action_source: 'website',
      event_source_url: e.url,
      user_data: user(),
      custom_data: { content_ids: [e.product.id], content_type: 'product', value: e.product.price, currency: 'USD' },
    });
    return calls;
  }

  if (e.kind === 'purchase') {
    if (fixed && e.consent !== 'granted') return calls;
    const o = e.order;
    meta({
      event_name: 'Purchase',
      event_id: fixed ? e.eventId : randomUUID(),
      // BUG (CAPI time): milliseconds where the API expects unix seconds.
      event_time: fixed ? Math.floor(now / 1000) : now,
      action_source: 'website',
      event_source_url: e.url,
      // BUG (CAPI hashing): the email goes out as typed, not SHA-256 hashed.
      user_data: user({ em: [fixed ? sha256(o.email) : String(o.email).toLowerCase()] }),
      // BUG (CAPI value): the backend reports the subtotal; the pixel reports the order total.
      custom_data: { value: fixed ? o.total : o.subtotal, currency: 'USD', order_id: o.id, content_ids: o.lines.map((l) => l.id), content_type: 'product' },
    });
    calls.push({
      path: '/open_api/v1.3/event/track/',
      body: {
        event_source: 'web',
        event_source_id: TIKTOK_ID,
        data: [{
          // BUG (Events API): the backend names it "Purchase" while the pixel sends "CompletePayment": same id, no dedup.
          event: fixed ? 'CompletePayment' : 'Purchase',
          event_time: Math.floor(now / 1000),
          event_id: e.eventId,
          user: { email: sha256(o.email), ip: '127.0.0.1', user_agent: ua },
          page: { url: e.url },
          properties: { value: o.total, currency: 'USD', order_id: o.id, content_type: 'product' },
        }],
      },
    });
    // BUG (MP): an old integration also sends the purchase through the Measurement Protocol, with a client id of
    // its own and a millisecond timestamp, so GA4 cannot match the two copies and sees a new user without a source.
    if (!fixed) {
      calls.push({
        path: `/mp/collect?measurement_id=${GA4_ID}&api_secret=demo-secret`,
        body: {
          client_id: `${Math.floor(Math.random() * 1e9)}.${Math.floor(now / 1000)}`,
          timestamp_micros: now,
          events: [{ name: 'purchase', params: { transaction_id: o.id, value: o.subtotal, currency: 'USD' } }],
        },
      });
    }
  }
  return calls;
}

export async function startServer({ port = 4173, fixed = false, host = '127.0.0.1', gtm, serverEvents, only } = {}) {
  if (only && only !== 'mobile-cart') throw new Error('only knows: mobile-cart');
  if (only) fixed = true;
  let gtmJs = '';
  if (gtm) {
    if (typeof gtm !== 'object' && !CONTAINERS[gtm]) throw new Error(`gtm must be one of: ${Object.keys(CONTAINERS).join(', ')}`);
    // A container can also be given as an object (scripts/demo-data.mjs).
    const container = typeof gtm === 'object' ? JSON.stringify(gtm) : await readFile(path.join(root, '..', '..', 'examples', 'demo-shop', CONTAINERS[gtm]), 'utf8');
    gtmJs = `window.__DEMO_GTM__ = ${container};\n${await readFile(path.join(root, 'minigtm.js'), 'utf8')}`;
    fixed = true; // the site itself is correct; only the container differs
  }
  const server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', 'http://localhost');
    const origin = `http://${req.headers.host ?? `${host}:${port}`}`;
    const send = (status, type, body) => res.writeHead(status, { 'content-type': type, 'cache-control': 'no-store' }).end(body);

    if (url.pathname === '/robots.txt') return send(200, 'text/plain', `User-agent: *\nAllow: /\nSitemap: ${origin}/sitemap.xml\n`);
    if (url.pathname === '/sitemap.xml') {
      const paths = ['/', '/product.html?id=p1', '/product.html?id=p2', '/cart.html', '/about', '/blog', ...BLOG_POSTS.map((s) => `/blog/${s}`), '/help',
        ...(fixed ? [] : ['/spring-sale'])]; // BUG (crawl): a campaign page removed months ago is still in the sitemap
      return send(200, 'application/xml', `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${paths.map((p) => `  <url><loc>${origin}${p.replace(/&/g, '&amp;')}</loc></url>`).join('\n')}\n</urlset>\n`);
    }
    if (url.pathname === '/api/track' && req.method === 'POST') {
      if (!serverEvents) return send(204, 'text/plain', '');
      const chunks = [];
      for await (const c of req) chunks.push(c);
      let event;
      try { event = JSON.parse(Buffer.concat(chunks).toString('utf8')); } catch { return send(400, 'text/plain', 'bad json'); }
      const base = serverEvents.replace(/\/$/, '');
      await Promise.all(serverCalls(fixed, event, req.headers['user-agent'] ?? '').map((c) =>
        fetch(base + c.path, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(c.body) }).catch(() => undefined)));
      return send(204, 'text/plain', '');
    }
    if (url.pathname === '/gtm.js' && gtm) {
      return url.searchParams.get('id') === 'GTM-DEMO123' ? send(200, TYPES['.js'], gtmJs) : send(404, 'text/plain', 'unknown container');
    }

    const name = route(url.pathname);
    const file = path.normalize(path.join(root, name));
    if (!file.startsWith(root)) return send(403, 'text/plain', 'forbidden');
    try {
      let body = await readFile(file);
      const type = TYPES[path.extname(file)] ?? 'application/octet-stream';
      if (type.startsWith('text/html')) {
        let html = body.toString('utf8');
        if (!fixed && TEMPLATE_BUGS[name]) html = TEMPLATE_BUGS[name](html);
        html = html
          .replace('<!--MODE-->', `<script>window.__DEMO_FIXED__ = ${fixed};${only ? 'window.__DEMO_MOBILE_CART__ = true;' : ''}</script>${gtm ? '<script>window.__DEMO_GTM__ = true;</script>' : ''}${serverEvents ? '<script>window.__DEMO_SERVER__ = true;</script>' : ''}`)
          .replace('<script src="/tracking.js"></script>', `<script src="/tracking.js"></script>${gtm ? '<script src="/gtm.js?id=GTM-DEMO123"></script>' : ''}`);
        body = Buffer.from(html);
      }
      send(200, type, body);
    } catch {
      send(404, 'text/html; charset=utf-8', '<!DOCTYPE html><title>Not found</title><h1>Page not found</h1>');
    }
  });
  return new Promise((resolve) => {
    server.listen(port, host, () => {
      const { port: actual } = server.address();
      resolve({ server, url: `http://${host}:${actual}`, close: () => new Promise((r) => server.close(() => r())) });
    });
  });
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const fixed = process.argv.includes('--fixed');
  const arg = (name) => { const i = process.argv.indexOf(name); return i > -1 ? process.argv[i + 1] : undefined; };
  const port = arg('--port') ? Number(arg('--port')) : 4173;
  const gtm = arg('--gtm');
  const serverEvents = arg('--server-events'), only = arg('--only');
  const { url } = await startServer({ port, fixed, gtm, serverEvents, only });
  const mode = gtm ? `tracking by the ${gtm.toUpperCase()} GTM container` : only ? `everything right but ${only}` : fixed ? 'FIXED tracking' : 'BROKEN tracking';
  console.log(`Demo shop (${mode}) on ${url}${serverEvents ? `, server-side events to ${serverEvents}` : ''}`);
}
