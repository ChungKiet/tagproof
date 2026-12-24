// One command demo: start the demo shop in both modes, scan each, write reports/broken and reports/fixed,
// then audit the demo GTM containers into reports/gtm-broken and reports/gtm-fixed.
import { spawn } from 'node:child_process';
import { startServer } from '../demo-shop/server.mjs';

const runs = [
  { name: 'broken', fixed: false },
  { name: 'fixed', fixed: true },
  // GTM mode: the site only pushes dataLayer events, a container sends everything, and --gtm explains each failure.
  { name: 'gtm-mode-broken', fixed: false, gtm: 'broken', container: 'gtm-container.json' },
  { name: 'gtm-mode-fixed', fixed: true, gtm: 'fixed', container: 'gtm-container.fixed.json' },
];
let failedUnexpectedly = false;
for (const r of runs) {
  const server = await startServer({ port: 0, fixed: r.fixed, gtm: r.gtm });
  console.log(`\n=== ${r.name.toUpperCase()} demo shop (${server.url}) ===`);
  // Async spawn: the demo server lives in this process and must keep answering requests.
  const status = await new Promise((resolve) => spawn(process.execPath, [
    'dist/cli.js', 'run',
    '--journeys', 'examples/demo-shop/journeys.yaml',
    '--plan', 'examples/demo-shop/tracking-plan.yaml',
    '--base-url', server.url,
    '--out', `reports/${r.name}`,
    ...(r.container ? ['--gtm', `examples/demo-shop/${r.container}`] : []),
  ], { stdio: 'inherit' }).on('exit', resolve));
  await server.close();
  // The broken shop is supposed to fail; the fixed one is supposed to pass.
  if ((status === 0) === !r.fixed) failedUnexpectedly = true;
}
for (const r of [{ name: 'gtm-broken', file: 'gtm-container.json', fixed: false }, { name: 'gtm-fixed', file: 'gtm-container.fixed.json', fixed: true }]) {
  console.log(`\n=== GTM container audit: ${r.file} ===`);
  const status = await new Promise((resolve) => spawn(process.execPath, [
    'dist/cli.js', 'gtm', '--container', `examples/demo-shop/${r.file}`,
    '--plan', 'examples/demo-shop/tracking-plan.yaml', '--out', `reports/${r.name}`, '--no-info',
  ], { stdio: 'inherit' }).on('exit', resolve));
  if ((status === 0) === !r.fixed) failedUnexpectedly = true;
}
// Site-wide crawl audit: every page template, as a first-time visitor, then after accepting cookies.
for (const r of [{ name: 'crawl-broken', fixed: false }, { name: 'crawl-fixed', fixed: true }]) {
  const server = await startServer({ port: 0, fixed: r.fixed });
  console.log(`\n=== Crawl audit: ${r.fixed ? 'FIXED' : 'BROKEN'} demo shop (${server.url}) ===`);
  const status = await new Promise((resolve) => spawn(process.execPath, [
    'dist/cli.js', 'crawl', '--url', `${server.url}/`, '--consent-click', '#consent-accept', '--stub-libraries', '--out', `reports/${r.name}`,
  ], { stdio: 'inherit' }).on('exit', resolve));
  await server.close();
  if ((status === 0) === !r.fixed) failedUnexpectedly = true;
}
if (failedUnexpectedly) {
  console.error('\nUnexpected result: the broken shop / container should fail and the fixed ones should pass.');
  process.exit(1);
}
console.log('\nOpen reports/broken/report.html and reports/gtm-broken/gtm-report.html to see every planted bug,');
console.log('reports/gtm-mode-broken/report.html for the same shop run by the broken container, with root causes,');
console.log('and reports/crawl-broken/crawl-report.html for the site-wide template audit.');
