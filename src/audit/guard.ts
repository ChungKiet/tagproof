/**
 * Private-network guard. An audit, and a scan of the service, open sites in a browser that runs on our machine, so the page
 * (or a redirect, an image, a script on it) could point the browser at internal services: cloud metadata on
 * 169.254.169.254, an admin panel on 10.x, the TagProof service itself on localhost.
 *
 * Checking the URL first is not enough: redirects, sub-resources and DNS answers that change between the check
 * and the request get around it. So the browser is given a small local proxy as its only way out. The proxy
 * resolves each host itself, refuses non-public addresses and connects to the exact address it checked.
 */
import { lookup as dnsLookup } from 'node:dns/promises';
import http from 'node:http';
import https from 'node:https';
import net, { BlockList, isIP } from 'node:net';

const blocked = new BlockList();
for (const [addr, bits] of [
  ['0.0.0.0', 8], ['10.0.0.0', 8], ['100.64.0.0', 10], ['127.0.0.0', 8], ['169.254.0.0', 16], ['172.16.0.0', 12],
  ['192.0.0.0', 24], ['192.0.2.0', 24], ['192.88.99.0', 24], ['192.168.0.0', 16], ['198.18.0.0', 15],
  ['198.51.100.0', 24], ['203.0.113.0', 24], ['224.0.0.0', 4], ['240.0.0.0', 4],
  ['168.63.129.16', 32], // looks public, but is how a machine on Azure talks to its host
] as [string, number][]) blocked.addSubnet(addr, bits, 'ipv4');
// IPv6: only global unicast (2000::/3) is public; inside it, ranges that embed IPv4 or are for documentation are not.
for (const [addr, bits] of [['2001::', 23], ['2001:db8::', 32], ['2002::', 16], ['3fff::', 20]] as [string, number][]) blocked.addSubnet(addr, bits, 'ipv6');
const globalV6 = new BlockList();
globalV6.addSubnet('2000::', 3, 'ipv6');

/** Is this address reachable by anyone on the internet (so: not internal to where TagProof runs)? */
export function isPublicAddress(ip: string): boolean {
  const mapped = /^::ffff:(\d+\.\d+\.\d+\.\d+)$/i.exec(ip);
  if (mapped) return isPublicAddress(mapped[1]);
  const v = isIP(ip);
  if (v === 4) return !blocked.check(ip, 'ipv4');
  if (v === 6) return globalV6.check(ip, 'ipv6') && !blocked.check(ip, 'ipv6');
  return false;
}

export class PrivateAddressError extends Error {
  constructor(host: string) {
    super(`${host} is a private or local address. Only public sites can be audited (use --allow-private for a local or staging site on your own network).`);
  }
}

/** Resolve a host to one address, refusing it if any of its addresses is private. */
export async function resolvePublic(host: string): Promise<string> {
  const bare = host.replace(/^\[|\]$/g, '');
  if (isIP(bare)) {
    if (!isPublicAddress(bare)) throw new PrivateAddressError(host);
    return bare;
  }
  const all = await dnsLookup(bare, { all: true });
  if (!all.length || all.some((a) => !isPublicAddress(a.address))) throw new PrivateAddressError(host);
  return (all.find((a) => a.family === 4) ?? all[0]).address;
}

export interface GuardProxy {
  url: string;
  /** Hosts the browser asked for and did not get. */
  refused: Set<string>;
  close(): Promise<void>;
}

/** One connection may bring this much; a page that needs more is not a page. */
const MAX_CONNECTION_BYTES = 200 * 1024 * 1024;
const CONNECT_MS = 20_000;

export async function startGuardProxy(maxBytes = MAX_CONNECTION_BYTES): Promise<GuardProxy> {
  const refused = new Set<string>();
  const sockets = new Set<net.Socket>();
  const track = (s: net.Socket) => { sockets.add(s); s.on('close', () => sockets.delete(s)); s.on('error', () => s.destroy()); };

  const limit = (from: NodeJS.ReadableStream, stop: () => void) => { let n = 0; from.on('data', (c: Buffer) => { n += c.length; if (n > maxBytes) stop(); }); };

  const server = http.createServer((req, res) => {
    let u: URL;
    try { u = new URL(req.url ?? ''); } catch { res.writeHead(400).end(); return; }
    if (u.protocol !== 'http:') { res.writeHead(400).end(); return; }
    resolvePublic(u.hostname).then((address) => {
      const headers = { ...req.headers };
      delete headers['proxy-connection'];
      const up = http.request({ host: address, port: Number(u.port || 80), method: req.method, path: u.pathname + u.search, headers }, (r) => {
        up.setTimeout(0);
        limit(r, () => { up.destroy(); res.destroy(); });
        res.writeHead(r.statusCode ?? 502, r.headers);
        r.pipe(res);
      });
      up.setTimeout(60_000, () => up.destroy(new Error('no answer')));
      // Hanging up is what the site itself would look like. An answer of ours would pass for an empty page of the site.
      up.on('error', () => res.destroy());
      req.pipe(up);
    }).catch((err) => {
      if (err instanceof PrivateAddressError) refused.add(u.hostname);
      if (err instanceof PrivateAddressError) res.writeHead(403).end(); else res.destroy();
    });
  });
  server.on('connection', track);
  // HTTPS and WebSockets: a tunnel to the address that was checked. TLS stays end to end.
  server.on('connect', (req, client: net.Socket, head) => {
    const m = /^(.+):(\d+)$/.exec(req.url ?? '');
    if (!m) { client.end('HTTP/1.1 400 Bad Request\r\n\r\n'); return; }
    resolvePublic(m[1]).then((address) => {
      const up = net.connect(Number(m[2]), address, () => {
        up.setTimeout(0);
        limit(up, () => up.destroy());
        client.write('HTTP/1.1 200 Connection Established\r\n\r\n');
        if (head.length) up.write(head);
        up.pipe(client);
        client.pipe(up);
      });
      up.setTimeout(CONNECT_MS, () => up.destroy());
      track(up);
      up.on('close', () => client.destroy());
      client.on('close', () => up.destroy());
    }).catch((err) => {
      if (err instanceof PrivateAddressError) refused.add(m[1]);
      client.end(`HTTP/1.1 ${err instanceof PrivateAddressError ? '403 Forbidden' : '502 Bad Gateway'}\r\n\r\n`);
    });
  });
  await new Promise<void>((resolve, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolve); });
  const { port } = server.address() as net.AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    refused,
    close: () => new Promise((resolve) => { for (const s of sockets) s.destroy(); server.close(() => resolve()); }),
  };
}

/** GET a text file (robots.txt, sitemap) with the same rule, following at most 5 redirects. Null on any failure. */
export async function guardedFetchText(raw: string, maxBytes = 10 * 1024 * 1024, restrictOrigin?: string): Promise<string | null> {
  try {
    let url = new URL(raw);
    for (let hop = 0; hop <= 5; hop++) {
      if (restrictOrigin && url.origin !== restrictOrigin) return null;
      if (!/^https?:$/.test(url.protocol)) return null;
      const address = await resolvePublic(url.hostname);
      const mod = url.protocol === 'https:' ? https : http;
      const out = await new Promise<{ location?: string; text?: string }>((resolve, reject) => {
        const req = mod.get({
          host: address, port: url.port || undefined, path: url.pathname + url.search, servername: isIP(url.hostname) ? undefined : url.hostname,
          headers: { host: url.host, 'user-agent': 'TagProof', accept: 'text/plain, application/xml, */*' }, timeout: 10_000,
        }, (res) => {
          const status = res.statusCode ?? 0;
          if (status >= 300 && status < 400 && res.headers.location) { res.resume(); resolve({ location: res.headers.location }); return; }
          if (status !== 200) { res.resume(); reject(new Error(`HTTP ${status}`)); return; }
          const chunks: Buffer[] = [];
          let size = 0;
          res.on('data', (c: Buffer) => { size += c.length; if (size > maxBytes) req.destroy(new Error('too large')); else chunks.push(c); });
          res.on('end', () => resolve({ text: Buffer.concat(chunks).toString('utf8') }));
          res.on('error', reject);
        });
        req.on('timeout', () => req.destroy(new Error('timeout')));
        req.on('error', reject);
      });
      if (out.location === undefined) return out.text ?? null;
      url = new URL(out.location, url);
    }
  } catch { /* unreachable, private or too big: treated as absent */ }
  return null;
}
