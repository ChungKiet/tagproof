import http from 'node:http';
import type { AddressInfo } from 'node:net';
import { describe, expect, it } from 'vitest';
import { AuditError, parseSiteUrl } from '../../src/audit/audit.js';
import { consentText } from '../../src/audit/consent.js';
import { rankProductLinks } from '../../src/audit/funnel.js';
import { guardedFetchText, isPublicAddress, resolvePublic, startGuardProxy } from '../../src/audit/guard.js';
import { cookieOwner, recognises, trackerOf, unknownReceiver } from '../../src/audit/trackers.js';
import { parseRequest } from '../../src/parsers/index.js';
import { BrowserPool } from '../../src/runner.js';

describe('address typed by a person', () => {
  it('accepts what people type', () => {
    expect(parseSiteUrl(' shop.example.com ').href).toBe('https://shop.example.com/');
    expect(parseSiteUrl('http://shop.example.com/de?x=1#top').href).toBe('http://shop.example.com/de?x=1');
    expect(parseSiteUrl('localhost:4173').href).toBe('https://localhost:4173/');
  });
  it('refuses the rest', () => {
    for (const bad of ['', 'shop', 'file:///etc/passwd', 'javascript:alert(1)', 'https://user:pw@example.com', 'two words.com']) expect(() => parseSiteUrl(bad), bad).toThrow(AuditError);
  });
});

describe('private network guard', () => {
  it('knows which addresses are public', () => {
    for (const ip of ['8.8.8.8', '1.1.1.1', '172.15.0.1', '172.32.0.1', '2606:4700:4700::1111']) expect(isPublicAddress(ip), ip).toBe(true);
    for (const ip of ['127.0.0.1', '10.1.2.3', '172.16.0.1', '172.31.255.255', '192.168.1.1', '169.254.169.254', '100.64.0.1', '0.0.0.0', '224.0.0.1', '255.255.255.255', '168.63.129.16',
      '::1', '::', 'fe80::1', 'fc00::1', 'fd12::1', '::ffff:127.0.0.1', '::ffff:10.0.0.1', '64:ff9b::7f00:1', '2002:7f00:1::', '2001:db8::1', 'nonsense']) expect(isPublicAddress(ip), ip).toBe(false);
  });
  it('refuses names that resolve to a private address', async () => {
    await expect(resolvePublic('localhost')).rejects.toThrow(/private or local/);
    await expect(resolvePublic('[::1]')).rejects.toThrow(/private or local/);
  });
  it('keeps a browser away from the local machine', async () => {
    let reached = 0;
    const server = http.createServer((_q, r) => { reached++; r.end('secret'); });
    await new Promise<void>((r) => server.listen(0, '127.0.0.1', r));
    const { port } = server.address() as AddressInfo;
    const guard = await startGuardProxy();
    const pool = new BrowserPool(false, { proxy: guard.url });
    try {
      const page = await (await pool.get('chromium')).newPage();
      const res = await page.goto(`http://127.0.0.1:${port}/`).catch(() => null);
      expect(await res?.text() ?? '').not.toContain('secret');
      await page.goto(`https://localhost:${port}/`).catch(() => null);
      // A page may also try it from a script, by image or by WebSocket.
      // On a page of its own: the error page of the refused visit may still be loading in the first one.
      const scripted = await (await pool.get('chromium')).newPage();
      await scripted.setContent(`<img src="http://127.0.0.1:${port}/i"><script>fetch('http://localhost:${port}/f',{mode:'no-cors'}).catch(()=>{});new WebSocket('ws://127.0.0.1:${port}/w')</script>`);
      await scripted.waitForTimeout(800);
      expect(reached).toBe(0);
      expect([...guard.refused].sort()).toEqual(['127.0.0.1', 'localhost']);
      expect(await guardedFetchText(`http://127.0.0.1:${port}/robots.txt`)).toBeNull();
      expect(reached).toBe(0);
    } finally { await pool.close(); await guard.close(); server.close(); }
  }, 30_000);
});

describe('cookie banner texts', () => {
  it('recognises accepting', () => {
    for (const t of ['Accept all', 'Allow all cookies', 'I agree', 'OK', 'Got it', 'Alle akzeptieren', 'Zustimmen', 'Tout accepter', "J'accepte", 'Aceptar todas', 'Accetta tutti', 'Alles accepteren', 'Zaakceptuj wszystkie', 'Godkänn alla', 'Đồng ý', 'Chấp nhận tất cả', '同意する', '全部接受', '모두 동의']) expect(consentText.isAccept(t), t).toBe(true);
  });
  it('recognises refusing', () => {
    for (const t of ['Reject all', 'Decline', 'Deny', 'No, thanks', 'Only necessary', 'Accept only necessary', 'Use necessary cookies only', 'Reject non-essential', 'Continue without accepting', 'Alle ablehnen', 'Nur notwendige Cookies', 'Tout refuser', 'Continuer sans accepter', 'Rechazar todas', 'Rifiuta tutti', 'Alleen noodzakelijke cookies', 'Từ chối', 'Chỉ cần thiết', '拒否する']) {
      expect(consentText.isReject(t), t).toBe(true);
      expect(consentText.isAccept(t), t).toBe(false);
    }
  });
  it('leaves other buttons alone', () => {
    for (const t of ['Accept order', 'Settings', 'Cookie policy', 'Learn more', 'Sign in', 'Okay, place order', 'Tùy chỉnh', 'Continue shopping']) {
      expect(consentText.isAccept(t), t).toBe(false);
      expect(consentText.isReject(t), t).toBe(false);
    }
  });
});

describe('product links', () => {
  const link = (href: string, nearPrice = false, hasImage = false) => ({ href: `https://x.com${href}`, text: '', nearPrice, hasImage });
  it('puts products first and leaves out carts, articles and listings', () => {
    const ranked = rankProductLinks([link('/cart', true), link('/blogs/news/how-to', false, true), link('/collections/all'), link('/collections/a/products/mug', true, true), link('/san-pham/ao', true), link('/tasse.html', true, true), link('/', true, true), link('/pages/about')]);
    expect(ranked[0]).toBe('/collections/a/products/mug');
    expect(ranked).toEqual(expect.arrayContaining(['/san-pham/ao', '/tasse.html']));
    expect(ranked).toHaveLength(3);
  });
});

describe('other tools and cookies', () => {
  it('recognises hits but not libraries', () => {
    const key = (u: string) => trackerOf(new URL(u))?.key;
    expect(key('https://bat.bing.com/action/0?ti=1')).toBe('bing');
    expect(key('https://bat.bing.com/bat.js')).toBeUndefined();
    expect(key('https://px.ads.linkedin.com/collect/?pid=1')).toBe('linkedin');
    expect(key('https://www.google-analytics.com/collect?v=1&tid=UA-1')).toBe('ua');
    expect(key('https://www.google-analytics.com/analytics.js')).toBeUndefined();
    expect(key('https://shop.example.com/collect')).toBeUndefined();
  });
  it('knows tracking cookies from necessary ones', () => {
    expect(cookieOwner('_ga_ABC123')).toBe('Google Analytics');
    expect(cookieOwner('_fbp')).toBe('Meta Pixel');
    for (const c of ['cart', 'session_id', '_shopify_essential', 'cf_clearance', 'gallery', 'AMP_TOKEN']) expect(cookieOwner(c), c).toBeUndefined();
  });
  it('accepts a Floodlight request that says the visitor refused', () => {
    const f = trackerOf(new URL('https://ad.doubleclick.net/activity;src=1;type=a'))!;
    expect(f.key).toBe('floodlight');
    expect(f.refused!('https://ad.doubleclick.net/activity;src=1;gcs=G100;gcd=13p3p3p3p5', '')).toBe(true);
    expect(f.refused!('https://ad.doubleclick.net/activity;src=1;gcd=13q3q3q3q5', '')).toBe(true);
    expect(f.refused!('https://ad.doubleclick.net/activity;src=1;gcs=G111;gcd=13t3t3t3t5', '')).toBe(false);
    expect(f.refused!('https://ad.doubleclick.net/activity;src=1;gcd=13l3l3l3l1l1', '')).toBe(false);
  });
  it('knows Microsoft Ads told of a refusal, its library, and tools that count without recognising anybody', () => {
    const uet = trackerOf(new URL('https://bat.bing.com/action/0?ti=1'))!;
    expect(uet.refused!('https://bat.bing.com/action/0?ti=1&asc=D&evt=pageLoad', '')).toBe(true);
    expect(uet.refused!('https://bat.bing.com/action/0?ti=1&asc=G&evt=pageLoad', '')).toBe(false);
    expect(trackerOf(new URL('https://bat.bing.com/p/action/123.js'))).toBeUndefined();
    expect(recognises('clarity', ['_ga'])).toBe(false);
    expect(recognises('clarity', ['_clck'])).toBe(true);
    expect(recognises('reddit', [])).toBe(true);
  });
  it('names servers of unknown tools, but not the site itself, images or consent tools', () => {
    const who = (u: string, type: string, method = 'GET') => unknownReceiver(new URL(u), type, method, 'www.shop.co.uk');
    expect(who('https://track.acme.io/e', 'ping', 'POST')).toBe('track.acme.io');
    expect(who('https://px.acme.io/p.gif?url=https%3A%2F%2Fwww.shop.co.uk%2F&r=12345', 'image')).toBe('px.acme.io');
    expect(who('https://stats.shop.co.uk/e', 'ping', 'POST')).toBeNull();
    expect(who('https://cdn.acme.io/a.jpg?width=600&height=400&crop=center&v=1', 'image')).toBeNull();
    expect(who('https://consent-api.service.consent.usercentrics.eu/consent/uw/3', 'fetch', 'POST')).toBeNull();
  });
  it('reads Meta hits posted as form data', () => {
    const b = '----x';
    const body = [['id', '99'], ['ev', 'AddToCart'], ['cd[value]', '12.5'], ['cd[content_ids]', '["a"]']].map(([k, v]) => `${b}\r\nContent-Disposition: form-data; name="${k}"\r\n\r\n${v}\r\n`).join('') + `${b}--\r\n`;
    expect(parseRequest('https://www.facebook.com/tr/', body)).toMatchObject([{ event: 'AddToCart', trackingId: '99', params: { value: 12.5, content_ids: ['a'] } }]);
  });
});
