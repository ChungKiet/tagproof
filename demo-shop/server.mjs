// Tiny static server for the demo shop. `--fixed` serves correct tracking; default serves the broken one.
// `--gtm broken|fixed` serves the correct site with its tracking run by a GTM container
// (examples/demo-shop/gtm-container.json or gtm-container.fixed.json) through demo-shop/public/minigtm.js.
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), 'public');
const TYPES = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8', '.svg': 'image/svg+xml' };

const CONTAINERS = { broken: 'gtm-container.json', fixed: 'gtm-container.fixed.json' };

export async function startServer({ port = 4173, fixed = false, host = '127.0.0.1', gtm } = {}) {
  let gtmScript = '';
  if (gtm) {
    if (!CONTAINERS[gtm]) throw new Error(`gtm must be one of: ${Object.keys(CONTAINERS).join(', ')}`);
    const file = path.join(root, '..', '..', 'examples', 'demo-shop', CONTAINERS[gtm]);
    // Inline, like the container gtm.js carries; </ is escaped so the JSON cannot close the script.
    const json = (await readFile(file, 'utf8')).replace(/<\//g, '<\\/');
    gtmScript = `<script>window.__DEMO_GTM__ = ${json};</script><script src="/minigtm.js"></script>`;
    fixed = true; // the site itself is correct; only the container differs
  }
  const server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', 'http://localhost');
    let file = path.normalize(path.join(root, url.pathname === '/' ? 'index.html' : url.pathname));
    if (!file.startsWith(root)) { res.writeHead(403).end(); return; }
    try {
      let body = await readFile(file);
      const type = TYPES[path.extname(file)] ?? 'application/octet-stream';
      if (type.startsWith('text/html')) {
        body = Buffer.from(body.toString('utf8')
          .replace('<!--MODE-->', `<script>window.__DEMO_FIXED__ = ${fixed};</script>${gtm ? '<script>window.__DEMO_GTM__ = true;</script>' : ''}`)
          .replace('<script src="/tracking.js"></script>', `<script src="/tracking.js"></script>${gtmScript}`));
      }
      res.writeHead(200, { 'content-type': type, 'cache-control': 'no-store' }).end(body);
    } catch {
      res.writeHead(404, { 'content-type': 'text/plain' }).end('not found');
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
  const { url } = await startServer({ port, fixed, gtm });
  const mode = gtm ? `tracking by the ${gtm.toUpperCase()} GTM container` : fixed ? 'FIXED tracking' : 'BROKEN tracking';
  console.log(`Demo shop (${mode}) on ${url}`);
}
