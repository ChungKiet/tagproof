/**
 * A shop that puts made-up personal data and keys everywhere a real shop puts them by mistake: in addresses, cookies,
 * page titles, payloads, error texts and on the page itself. Every seed is unique, so finding one in an output proves a leak.
 * Also a program of its own, for the tests of the service:
 *   node test/fixtures/seeded.mjs --port 4190    the shop
 *   node test/fixtures/seeded.mjs --find <dir>   the seeds in the files under a directory, one file a line
 */
import { readdirSync, readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import path from 'node:path';

export const SEED = {
  email: 'seed.anna@leak-example.com', phone: '+84901234567', typedName: 'Seedanna Typedname', name: 'Seedpayload Lastname', street: '7 Seedstreet Lane',
  password: 'SeedPass!word9', urlToken: 'seedurl4f9a1b7c2d8e3f60', pathKey: 'seedpath8d1f7a3c9b2e4f6071', cookie: 'seedcookie5e8b1c4d7f2a9036', basic: 'seedbasic77pass',
  jwt: 'eyJhbGciOiJIUzI1NiJ9.eyJzZWVkIjoic2VlZGp3dCJ9.c2VlZGp3dHNpZ25hdHVyZQ', apiKey: 'shpat_' + '5eed'.repeat(8) /* looks like a Shopify key, is none */, accessToken: 'EAASEEDaccess9f8e7d6c5b4a',
};

/** Where a seed is found in a text, in the ways it can be written: as it is, in an address, twice encoded, in JSON or HTML. */
export function leaksIn(text) {
  const lower = text.toLowerCase();
  return Object.entries(SEED).filter(([, v]) => {
    const once = encodeURIComponent(v), forms = [v, once, encodeURIComponent(once), once.replace(/%20/g, '+'), v.replace(/&/g, '&amp;')];
    return forms.some((f) => lower.includes(f.toLowerCase()));
  }).map(([k]) => k);
}

const S = SEED;
/** The parts drawn in pure magenta are personal data on the page: no picture may show that colour. */
const page = (title, body, script = '') => `<!doctype html><html><head><meta charset="utf-8"><title>${title}</title><link rel="icon" href="data:,">
<style>.pii{color:#f0f;font:900 40px sans-serif} input{color:#f0f;font-size:30px;width:600px;display:block}</style></head><body>${body}
<script>
document.cookie = 'session=${S.cookie}; path=/';
window.dataLayer = window.dataLayer || [];
const ga = (en, extra) => new Image().src = 'https://www.google-analytics.com/g/collect?' + new URLSearchParams({ v: '2', tid: 'G-SEEDED0001', cid: '1.2', sid: '3', dl: location.href, dt: document.title, en, ...extra });
const meta = (ev, extra) => new Image().src = 'https://www.facebook.com/tr/?' + new URLSearchParams({ id: '123456789012345', ev, dl: location.href, ...extra });
dataLayer.push({ event: 'login', user: { email: '${S.email}', first_name: '${S.name}', phone: '${S.phone}', address: { street: '${S.street}' }, access_token: '${S.accessToken}' } });
ga('page_view', { 'ep.sess': document.cookie, 'ep.first_name': '${S.name}', 'up.phone_number': '${S.phone}', 'ep.note': 'Bearer ${S.jwt}' });
meta('PageView', { 'ud[em]': '${S.email}', 'ud[fn]': '${S.name}', 'cd[key]': '${S.apiKey}' });
fetch('https://analytics.tiktok.com/api/v2/pixel', { method: 'POST', mode: 'no-cors', body: JSON.stringify({ event: 'Pageview', message_id: 'm1', context: { user: { email: '${S.email}', first_name: '${S.name}' }, page: { url: location.href }, pixel: { code: 'CSEEDED0001' } }, properties: { sess: document.cookie } }) }).catch(() => {});
${script}
</script></body></html>`;

export async function seeded(port = 0) {
  const server = createServer((req, res) => {
    const at = new URL(req.url, 'http://x').pathname;
    const html = (b) => res.writeHead(200, { 'content-type': 'text/html; charset=utf-8', 'set-cookie': `sid=${S.cookie}; Path=/; HttpOnly` }).end(b);
    const links = `<nav><a href="/">Home</a> <a href="/products/lamp?token=${S.urlToken}">Lamp</a> <a href="/account/activate/${S.pathKey}">Account</a> <a href="/contact?email=${encodeURIComponent(S.email)}">Contact</a></nav>`;
    if (at === '/') return html(page(`Shop, hello ${S.email}`, `${links}<h1>Shop</h1><p class="pii">${S.email}</p><p class="pii">${S.phone}</p>`, `setTimeout(() => { throw new Error('user ${S.email} key ${S.apiKey}') }, 50)`));
    if (at.startsWith('/products/')) return html(page('Lamp', `${links}<h1>Lamp</h1><span class="price" data-price="29.90">$29.90</span><form action="/cart/add"><button name="add">Add to cart</button></form>`, `ga('view_item', { 'epn.value': '29.9', cu: 'USD', pr1: 'id1~nmLamp~pr29.9' })`));
    if (at.startsWith('/account/')) return html(page('Your account', `${links}<h1>Your account</h1><div class="pii">${S.typedName}</div><canvas id="c"></canvas>`));
    if (at === '/contact') {
      return html(page('Contact', `${links}<h1>Contact</h1><form onsubmit="event.preventDefault(); ga('generate_lead', { 'ep.who': who.value, 'ep.mail': mail.value, 'ep.enc': btoa('x'), 'ep.pw': pw.value }); out.textContent = 'Thank you ' + who.value + ', we write to ' + mail.value">
        <input id="who" name="name"><input id="mail" type="email" name="email"><input id="tel" name="phone"><input id="pw" type="password" name="password"><button id="send">Send</button></form><p class="pii" id="out"></p>
        <p data-owner="${S.email}" id="cover" style="display:none">hidden</p>`));
    }
    res.writeHead(404, { 'content-type': 'text/html' }).end('gone');
  });
  await new Promise((r) => { server.listen(port, '127.0.0.1', () => r(undefined)); });
  return { url: `http://127.0.0.1:${server.address().port}`, close: () => new Promise((r) => { server.closeAllConnections(); server.close(() => r(undefined)); }) };
}

const [, self, does, what] = process.argv;
if (self?.endsWith('seeded.mjs') && does === '--port') console.log(`Demo shop with seeds on ${(await seeded(Number(what))).url}`);
if (self?.endsWith('seeded.mjs') && does === '--find') {
  for (const f of readdirSync(what, { recursive: true, withFileTypes: true })) {
    // Pictures and PDFs are looked at in test/integration/leaks.test.ts.
    const found = f.isFile() && !/\.(png|jpg|pdf)$/.test(f.name) ? leaksIn(readFileSync(path.join(f.parentPath, f.name), 'utf8')) : [];
    if (found.length) console.log(`${f.name}: ${found.join(', ')}`);
  }
}
