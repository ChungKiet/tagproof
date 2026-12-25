// Makes the example report shown at /audit/example: a real audit of the demo shop with its built-in mistakes.
//   npm run build && node scripts/example-report.mjs
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { startServer } from '../demo-shop/server.mjs';
import { audit } from '../dist/audit/audit.js';
import { writeAudit } from '../dist/audit/write.js';

const shop = await startServer({ port: 0 });
const dir = await mkdtemp(path.join(tmpdir(), 'tagproof-example-'));
try {
  const { report, files } = await audit({ url: shop.url, allowPrivate: true, stubLibraries: true, settleMs: 700, bannerWaitMs: 2000, outDir: dir });
  await writeAudit(report, files, { dir });
  const note = '<div class="verdict warn" style="margin-bottom:20px"><strong style="font-size:17px">This is an example</strong>A real audit of the TagProof demo shop, which has mistakes built in. <a href="/audit">Check your own site</a></div>';
  const html = (await readFile(path.join(dir, 'audit.html'), 'utf8'))
    .replaceAll(new URL(shop.url).host, 'demo-shop.example').replaceAll('http://demo-shop.example', 'https://demo-shop.example').replaceAll(new URL(shop.url).hostname, 'demo-shop.example')
    .replace('<header>', `${note}<header>`);
  const out = 'server/internal/api/web/example-audit.html';
  await writeFile(out, html);
  console.log(`${out}: ${(html.length / 1024).toFixed(0)} KB, ${report.summary.errors} errors, ${report.summary.warnings} warnings, ${(report.durationMs / 1000).toFixed(0)} s`);
} finally {
  await shop.close();
  await rm(dir, { recursive: true, force: true });
}
