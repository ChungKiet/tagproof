// Shows a TagProof server under another address. The server must know the same FRONT_SECRET (TAGPROOF_FRONT_SECRET).
// UPSTREAM is where it runs, such as https://8080-….example. Both are set when this is deployed: see README.md.
export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.protocol === 'http:' && url.hostname !== 'localhost' && url.hostname !== '127.0.0.1') {
      url.protocol = 'https:';
      return Response.redirect(url.href, 301);
    }
    const headers = new Headers(request.headers);
    headers.set('X-TagProof-Front', env.FRONT_SECRET);
    headers.set('X-TagProof-Visitor', request.headers.get('CF-Connecting-IP') ?? '');
    try {
      // Redirects are for the browser to follow. Nothing is kept here: reports are for those who may see them.
      return await fetch(env.UPSTREAM + url.pathname + url.search, {
        method: request.method, headers, body: request.body, redirect: 'manual', cache: 'no-store',
      });
    } catch {
      return new Response('TagProof does not answer at the moment. Please try again in a minute.', {
        status: 502, headers: { 'content-type': 'text/plain; charset=utf-8', 'cache-control': 'no-store', 'retry-after': '60' },
      });
    }
  },
};
