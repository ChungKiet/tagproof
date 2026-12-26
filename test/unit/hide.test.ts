/** A report is handed over: what it repeats from a site must not carry personal data or keys, and must still say where to look. */
import { describe, expect, it } from 'vitest';
import { hiddenNames, hide, hider, hideStep, hideUrl } from '../../src/hide.js';
import { parseServerRequest } from '../../src/server/sink.js';

describe('masked addresses and texts', () => {
  it('keeps what is needed to repeat a step', () => {
    for (const u of ['https://a.example/', 'https://a.example/products/blue-shirt-2024-long-sleeve-cotton?variant=41234567890123', 'https://a.example/product.html?id=p1', 'https://a.example/?p=123&utm_source=news']) expect(hideUrl(u)).toBe(u);
  });
  it('masks email addresses, private parameters and keys', () => {
    expect(hideUrl('https://a.example/thanks?email=jane.doe%40mail.example&id=7')).toBe('https://a.example/thanks?email=***&id=7');
    expect(hideUrl('https://a.example/u/jane.doe@mail.example/x')).not.toContain('jane.doe');
    expect(hideUrl('https://a.example/?q=jane%2Bshop%40mail.example')).not.toMatch(/jane/);
    expect(hideUrl('https://a.example/checkouts/cn/Z2NwLXVzLWVhc3QxOjAxSkFCQ0RFRkc5?_auth=abc')).toBe('https://a.example/checkouts/cn/***?_auth=***');
    expect(hideUrl('https://a.example/?ref=eyJhbGciOiJIUzI1NiJ9.e30')).toBe('https://a.example/?ref=***');
    expect(hideUrl('https://user:pw@a.example/#token=1')).toBe('https://a.example/');
  });
  it('masks inside sentences, and leaves account numbers and amounts', () => {
    const t = hide('Meta sent "Lead" to 1234567890123456 for jane.doe@mail.example, tel +84 912 345 678, value 19.90, see https://a.example/?token=abc');
    expect(t).toContain('1234567890123456');
    expect(t).toContain('19.90');
    expect(t).toContain('token=***');
    expect(t).not.toMatch(/jane\.doe|345 678/);
  });
});

describe('payloads and known values', () => {
  const safe = hider(['Seedanna Typedname', 'Pass&word 9!', '+84 90 123 4567', 'sess5e8b1c4d7f2a9036']);
  it('masks what was typed, however it is written', () => {
    for (const t of ['Hi SEEDANNA typedname', 'who=Seedanna%20Typedname', 'who=Seedanna+Typedname', 'u=Seedanna%2520Typedname', '<b>Pass&amp;word 9!</b>', 'tel 0901234567', 'tel 84901234567', 'c: sess5e8b1c4d7f2a9036']) {
      expect(safe(t), t).toContain('***');
      expect(safe(t), t).not.toMatch(/typedname|word|901234567|5e8b/i);
    }
  });
  it('keeps the evidence of a request and masks the person in it', () => {
    const h = safe.hit({
      destination: 'ga4', event: 'purchase', trackingId: 'G-ABC1234567', eventId: '3f2b8c1e-aaaa-4bbb-8ccc-1234567890ab',
      params: { transaction_id: '1001', value: 29.9, currency: 'USD', item_name: 'Lamp', coupon: 'SALE10', session_id: '1766', 'user.city': 'Hue', shipping: 5, first_name: 'An', page_location: 'https://a.example/thanks?key=wc_order_9x' },
      items: [{ item_id: 'p1', item_name: 'Lamp', price: 29.9 }],
      request: { url: 'https://www.google-analytics.com/g/collect?v=2&tid=G-ABC1234567&cid=1.2&en=purchase&ep.transaction_id=1001&epn.value=29.9&cu=USD&ep.coupon=SALE10&up.phone=0901&dl=https%3A%2F%2Fa.example%2F%3Ftoken%3Dabc', body: 'en=scroll&ep.email=x\r\nen=view&ep.item_name=Lamp' },
    });
    expect(h.params).toEqual({ transaction_id: '1001', value: 29.9, currency: 'USD', item_name: 'Lamp', coupon: 'SALE10', session_id: '1766', 'user.city': '***', shipping: 5, first_name: '***', page_location: 'https://a.example/thanks?key=***' });
    expect(h.items).toEqual([{ item_id: 'p1', item_name: 'Lamp', price: 29.9 }]);
    expect(h.request.url).toBe('https://www.google-analytics.com/g/collect?v=2&tid=G-ABC1234567&cid=1.2&en=purchase&ep.transaction_id=1001&epn.value=29.9&cu=USD&ep.coupon=SALE10&up.phone=***&dl=https%3A%2F%2Fa.example%2F%3Ftoken%3D***');
    expect(h.request.body).toContain('ep.item_name=Lamp');
    expect(h.request.body).toContain('ep.email=***');
    expect(h.eventId).toBe('3f2b8c1e-aaaa-4bbb-8ccc-1234567890ab');
  });
  it('masks everything about a person in a call of a server, also a hash', () => {
    const body = JSON.stringify({ access_token: 'EAAseed', data: [{ event_name: 'Purchase', event_id: 'e1', user_data: { em: ['ab'.repeat(32)], ph: '0901', client_ip_address: '1.2.3.4', fbp: 'fb.1.2.3' }, custom_data: { value: 5, currency: 'USD', order_id: '1001' } }] });
    const [event] = parseServerRequest('POST', '/v19.0/123/events?access_token=EAAseed', body), hit = safe.hit(event);
    const text = JSON.stringify(hit);
    expect(text).not.toMatch(/EAAseed|abab|0901|1\.2\.3\.4/);
    expect(hit.params).toMatchObject({ value: 5, currency: 'USD', order_id: '1001' });
    expect(Object.keys(hit.userData as object)).toEqual(['em', 'ph', 'client_ip_address', 'fbp']); // which keys were sent stays visible
  });
  it('knows keys by their looks, and leaves ordinary words', () => {
    for (const k of ['eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abc', 'Bearer abcdef123456', 'shpat_0123456789abcdef0123', 'sk_live_abcdefghijkl', 'password: hunter22', 'api_key=abcd1234']) expect(hide(`error with ${k} here`), k).toMatch(/\*\*\*.* here$/);
    for (const t of ['The cookie banner has no password field.', 'Click "Add to cart" on /products/blue-shirt', 'Order 1001 was sent twice', 'https://a.example/collections/all']) expect(hide(t)).toBe(t);
  });
  it('hides keys in the steps of an audit, keeps the page, and gives the start page its key back', () => {
    expect(hideStep('/product/63f1a2b3c4d5e6f7a8b9c0d1?token=abc&variant=7')).toBe('/product/63f1a2b3c4d5e6f7a8b9c0d1?token=***&variant=7');
    for (const page of ['/product.php?code=LAMP1&name=lamp', '/p?id=63f1a2b3c4d5e6f7a8b9c0d1']) expect(hideStep(page)).toBe(page);
    expect(hiddenNames('/?a=1&token=abc')).toEqual(['token']);
  });
});

describe('long texts', () => {
  // A picture in Base64 pushed to the dataLayer is one word of a megabyte. The search for emails used to read it again from every character.
  it.each([['one word', 'x'], ['digits', '1'], ['dots', 'a.'], ['encoded', '%41'], ['encoded plus', '%2Ba'], ['keys', 'eyJ.'], ['many @', 'a@'], ['base64', 'Ab3+/9']])('are masked in a moment: %s', (_name, piece) => {
    const long = piece.repeat(Math.ceil(1_000_000 / piece.length));
    const t0 = performance.now();
    const shown = JSON.stringify(hider().hit({ params: { long, mail: `${long} anna.long+x@mail.seed.example` }, request: { url: `https://t.example/c?d=${long}`, body: JSON.stringify({ long }) } }));
    expect(performance.now() - t0).toBeLessThan(4000);
    expect(shown).not.toContain('anna.long');
  });
});
