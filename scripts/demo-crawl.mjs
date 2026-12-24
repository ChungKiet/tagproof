// Crawl the broken demo shop (or the fixed one with --fixed) and write reports/crawl/crawl-report.html.
import { spawn } from 'node:child_process';
import { startServer } from '../demo-shop/server.mjs';

const fixed = process.argv.includes('--fixed');
const server = await startServer({ port: 0, fixed });
const status = await new Promise((resolve) => spawn(process.execPath, [
  'dist/cli.js', 'crawl', '--url', `${server.url}/`, '--consent-click', '#consent-accept', '--stub-libraries', '--out', 'reports/crawl', '--fail-on', 'never',
], { stdio: 'inherit' }).on('exit', resolve));
await server.close();
process.exitCode = status;
