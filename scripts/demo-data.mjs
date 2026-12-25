// Makes everything the public pages /demo and /audit/example show, by running TagProof itself:
//   npm run build && node scripts/demo-data.mjs
// 1. an audit of the demo shop with its built-in mistakes
// 2. two scans of the repaired shop: with a good GTM container, and after two typical mistakes in it
// 3. a reconciliation of generated orders with generated GA4 and Meta purchases (needs Go)
import { execFile } from 'node:child_process';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { startServer } from '../demo-shop/server.mjs';
import { audit } from '../dist/audit/audit.js';
import { writeAudit } from '../dist/audit/write.js';

const run = promisify(execFile);
const out = 'server/internal/api/web';
const dir = await mkdtemp(path.join(tmpdir(), 'tagproof-demo-'));
await mkdir(`${out}/demo`, { recursive: true });

// The shop runs on this machine while it is checked; the pages call it demo-shop.example.
const rename = (text, shopUrl) => {
  const { host } = new URL(shopUrl);
  return text.replaceAll(`http://${host}`, 'https://demo-shop.example').replaceAll(host, 'demo-shop.example')
    .replaceAll(`http%3A%2F%2F${encodeURIComponent(host)}`, 'https%3A%2F%2Fdemo-shop.example').replaceAll(encodeURIComponent(host), 'demo-shop.example')
    .replaceAll('127.0.0.1', 'demo-shop.example');
};
const save = async (file, text) => {
  await writeFile(`${out}/${file}`, text);
  console.log(`${file}: ${(text.length / 1024).toFixed(0)} KB`);
};

async function makeAudit() {
  const shop = await startServer({ port: 0 });
  try {
    const { report, files } = await audit({ url: shop.url, allowPrivate: true, stubLibraries: true, settleMs: 700, bannerWaitMs: 2000, outDir: dir });
    await writeAudit(report, files, { dir });
    const note = '<div class="verdict warn" style="margin-bottom:20px"><strong style="font-size:17px">This is an example</strong>A real audit of the TagProof demo shop, which has mistakes built in. <a href="/audit">Check your own site</a> or <a href="/demo">see the whole demo</a></div>';
    await save('example-audit.html', rename(await readFile(path.join(dir, 'audit.html'), 'utf8'), shop.url).replace('<header>', `${note}<header>`));
    await save('example-audit.json', rename(await readFile(path.join(dir, 'audit.json'), 'utf8'), shop.url));
    console.log(`  ${report.summary.errors} errors, ${report.summary.warnings} warnings`);
  } finally {
    await shop.close();
  }
}

/** The good container after somebody published two mistakes: an old purchase tag is back, and a trigger was renamed. */
async function brokenVersion() {
  const read = async (f) => JSON.parse(await readFile(`examples/demo-shop/${f}`, 'utf8'));
  const [good, bad] = [await read('gtm-container.fixed.json'), await read('gtm-container.json')];
  const v = good.containerVersion;
  const find = (list, name) => {
    const x = list.find((i) => i.name === name);
    if (!x) throw new Error(`the demo container has no "${name}"`);
    return structuredClone(x);
  };
  const oldTag = { ...find(bad.containerVersion.tag, 'GA4 - purchase (old gtag)'), tagId: '901', firingTriggerId: v.tag.find((t) => t.name === 'GA4 - purchase').firingTriggerId };
  const renamed = { ...find(bad.containerVersion.trigger, 'CE - Purchase (Meta)'), triggerId: '902' };
  v.tag.push(oldTag);
  v.trigger.push(renamed);
  v.tag.find((t) => t.name === 'Meta - Purchase').firingTriggerId = ['902'];
  return good;
}

async function scan(name, gtm) {
  const shop = await startServer({ port: 0, gtm });
  const to = path.join(dir, name);
  try {
    await run(process.execPath, ['dist/cli.js', 'run', '--journeys', 'examples/demo-shop/journeys.yaml', '--plan', 'examples/demo-shop/tracking-plan.yaml',
      '--base-url', shop.url, '--out', to, '--fail-on', 'never'], { maxBuffer: 1 << 26 });
    const report = JSON.parse(rename(await readFile(path.join(to, 'report.json'), 'utf8'), shop.url));
    const html = rename(await readFile(path.join(to, 'report.html'), 'utf8'), shop.url);
    console.log(`scan ${name}: ${report.summary.errors} errors, ${report.summary.warnings} warnings, ${report.summary.hits} hits`);
    return { html, brief: { summary: report.summary, durationMs: report.durationMs, issues: report.issues.map(({ evidence, ...i }) => i) } };
  } finally {
    await shop.close();
  }
}

const back = (text, to) => `<p style="margin:0 0 20px;padding:12px 16px;border:1px solid currentColor">${text} <a href="${to}">Back to the demo</a></p>`;

async function makeScans() {
  const good = await scan('good', 'fixed');
  const bad = await scan('bad', await brokenVersion());
  if (good.brief.summary.errors || !bad.brief.summary.errors) throw new Error('the good container must pass and the changed one must fail');
  await save('demo/scans.json', JSON.stringify({ good: good.brief, bad: bad.brief }, null, 1));
  await save('demo/scan-report.html', bad.html.replace('<body><main>', `<body><main>${back('Example: a real scan of the TagProof demo shop.', '/demo/monitoring')}`));
}

async function makeOrders() {
  const to = path.join(dir, 'recon');
  await run('go', ['run', './cmd/tagproof-recon', 'demo', '--out', to], { cwd: 'server', maxBuffer: 1 << 26 });
  await save('demo/orders.json', JSON.stringify(JSON.parse(await readFile(path.join(to, 'report.json'), 'utf8'))));
  await save('demo/orders-report.html', (await readFile(path.join(to, 'report.html'), 'utf8'))
    .replace('<main>', `<main>${back('Example: the orders and purchases in this report are generated.', '/demo/orders')}`));
}

try {
  await makeAudit();
  await makeScans();
  await makeOrders();
} finally {
  await rm(dir, { recursive: true, force: true });
}
