#!/usr/bin/env node
import { Command, Option } from 'commander';
import { spawnSync } from 'node:child_process';
import { mkdir, readFile, stat, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import path from 'node:path';
import { audit, AuditError } from './audit/audit.js';
import { draftPlan } from './audit/plan-draft.js';
import type { AuditReport } from './audit/types.js';
import { writeAudit } from './audit/write.js';
import { loadJourneys, loadPlan } from './config.js';
import { auditCrawl, CRAWL_RULE_LABELS, pathOf } from './crawl/audit.js';
import { crawl } from './crawl/crawler.js';
import { describe, describeText } from './describe.js';
import { hide, hider, hideUrl, privateIn } from './hide.js';
import { crawlToJson, renderCrawlHtml, renderCrawlMarkdown } from './crawl/report.js';
import { loadContainer } from './gtm/container.js';
import { analyzeContainer, GTM_RULE_LABELS } from './gtm/lint.js';
import { counts, gtmToJson, renderGtmHtml, renderGtmMarkdown } from './gtm/report.js';
import { renderHtml, RULE_LABELS } from './report/html.js';
import { renderJunit } from './report/junit.js';
import { renderMarkdown } from './report/markdown.js';
import { notDone, scan, VERSION } from './scan.js';
import { RelaySource, ServerSink, type ServerEventSource } from './server/sink.js';
import type { ScanReport } from './types.js';
import { presetOf } from './preset.js';
import { upgradePlan } from './upgrade.js';

const color = process.stdout.isTTY && !process.env.NO_COLOR;
const paint = (code: number) => (s: string) => (color ? `\x1b[${code}m${s}\x1b[0m` : s);
const red = paint(31), yellow = paint(33), green = paint(32), dim = paint(2), bold = paint(1);

function printSummary(report: ScanReport): void {
  console.log('');
  for (const run of report.runs) {
    const errs = report.issues.filter((i) => i.journey === run.journey && i.device === run.device && i.severity === 'error').length;
    const srv = run.serverHits ? dim(` + ${run.serverHits.length} server`) : '';
    console.log(`${errs ? red('✗') : green('✓')} ${run.journey} ${dim(`[${run.device}]`)} ${dim(`${run.hits.length} hits`)}${srv}${errs ? red(` ${errs} error(s)`) : ''}`);
  }
  const shown = [...report.issues].sort((a, b) => (a.severity === b.severity ? 0 : a.severity === 'error' ? -1 : 1));
  if (shown.length) console.log('');
  for (const i of shown) {
    const tag = i.severity === 'error' ? red('ERROR') : yellow('WARN ');
    const where = i.journey === '(all)' ? '' : dim(` (${i.journey} · ${i.device}${i.stepIndex !== undefined ? ` · step ${i.stepIndex + 1}` : ''})`);
    console.log(`${tag} ${bold(RULE_LABELS[i.rule] ?? i.rule)}: ${i.message}${where}`);
  }
  const { summary } = report;
  for (const u of report.server?.unknownRequests ?? []) console.log(yellow(`WARN  server sink: unknown endpoint ${u.method} ${u.url} (not a CAPI, MP or Events API path)`));
  console.log('');
  console.log(
    summary.passed
      ? green(`PASSED · ${summary.runs} runs · ${summary.hits} hits · ${summary.warnings} warning(s)`)
      : summary.status === 'incomplete'
      ? yellow(`NOT FULLY CHECKED · ${notDone(report)}, no tracking error in the rest · ${summary.runs} runs · ${summary.hits} hits`)
      : red(`FAILED · ${summary.errors} error(s), ${summary.warnings} warning(s) · ${summary.runs} runs · ${summary.hits} hits`),
  );
}

if (process.env.TAGPROOF_PARENT_PIPE) {
  // tagproof-server holds the other end: it closes when the server is gone, and nobody waits for the result any more.
  const orphaned = () => process.exit(3);
  process.stdin.on('end', orphaned).on('error', orphaned).resume();
  (process.stdin as typeof process.stdin & { unref?: () => void }).unref?.();
}

async function earlier(file: string): Promise<AuditReport> {
  const r = JSON.parse(await readFile(file, 'utf8')) as AuditReport;
  if (!Array.isArray(r?.findings) || !Array.isArray(r.visits) || !r.startedAt) throw new Error(`${file} is not the audit.json of an audit`);
  return r;
}

const program = new Command();
program.name('tagproof').description('QA for analytics tracking: GA4, Meta Pixel, TikTok Pixel, Google Ads and the dataLayer.').version(VERSION);

program
  .command('audit')
  .description('Check the tracking and cookie consent of a website from its address alone. No setup, nothing to install on the site.')
  .argument('<url>', 'address of the site, e.g. shop.example.com')
  .option('-o, --out <dir>', 'directory for audit.html, audit.json, audit.md and the monitoring files', 'tagproof-audit')
  .option('--pdf', 'also write audit.pdf')
  .option('--brand-name <name>', 'your company name in the report, instead of TagProof')
  .option('--brand-logo <file>', 'your logo in the report (PNG, JPEG, SVG, WebP; up to 1 MB)')
  .option('-d, --devices <list>', 'devices for the visit to the checkout', 'desktop-chrome,android')
  .option('--max-pages <n>', 'pages to sample across the site', '15')
  .option('--product <url>', 'product page to use, if the audit picks none or the wrong one')
  .option('--compare <file>', 'audit.json of an earlier audit: check the same product and pages again, and say what is fixed, still there, new or cannot be compared')
  .option('--test-lead', 'fill in the contact form and send it ONCE, as "TagProof Test". Only on your own site or with the owner\'s permission')
  .option('--form-page <url>', 'page with the contact form, if the audit picks none or the wrong one')
  .option('--accept <selector>', 'CSS selector of the banner\'s accept button, if it is not found')
  .option('--reject <selector>', 'CSS selector of the banner\'s reject button, if it is not found')
  .option('--same-origin', 'keep audit page navigation on the original storefront (Chromium)')
  .option('--no-screenshots', 'omit page pictures from this audit and its exported reports')
  .option('--no-funnel', 'do not put a product in the cart')
  .option('--allow-private', 'allow localhost and private networks (your own staging site)')
  .option('--settle <ms>', 'wait after each step; GA4 sends events up to 5 seconds late', '5500')
  .option('--stub-libraries', 'answer gtm.js, gtag.js, fbevents.js... with an empty file (for sites that send hits without them)')
  .option('--headed', 'show the browser')
  .option('--progress-json', 'print progress as JSON lines (used by tagproof-server)')
  .addOption(new Option('--fail-on <level>', 'exit with code 1 on').choices(['error', 'warning', 'never']).default('error'))
  .action(async (url, o) => {
    const num = (v: string, name: string) => { const n = Number(v); if (!Number.isFinite(n) || n < 0) throw new Error(`--${name} must be a number`); return n; };
    const outDir = path.resolve(o.out);
    await mkdir(outDir, { recursive: true });
    if (!o.progressJson) console.log(bold(`tagproof ${VERSION}`) + dim(` · audit ${hide(String(url))}`));
    const before = o.compare ? await earlier(o.compare) : undefined;
    let last = 0;
    const { report, files } = await audit({
      url, sameOrigin: o.sameOrigin, outDir: o.screenshots ? outDir : undefined, devices: String(o.devices).split(',').map((s: string) => s.trim()).filter(Boolean), maxPages: num(o.maxPages, 'max-pages'), funnel: o.funnel,
      accept: o.accept, reject: o.reject, product: o.product ?? before?.product?.path, compareWith: before, allowPrivate: o.allowPrivate, settleMs: num(o.settle, 'settle'), stubLibraries: o.stubLibraries, headed: o.headed,
      testLead: o.testLead, formPage: o.formPage,
      onSeen: (fact) => console.log(o.progressJson ? JSON.stringify({ seen: fact }) : dim(`       ${fact}`)),
      ...(o.progressJson ? { onPart: (part) => console.log(JSON.stringify({ part })) } : {}),
      onProgress: (p, message) => {
        last = Math.max(last, p); // parallel work reports out of order
        if (o.progressJson) console.log(JSON.stringify({ progress: last, message }));
        else console.log(dim(`  ${String(last).padStart(3)}% ${message}`));
      },
    });
    const kept: { file: string; proposal: string; changes: string[] }[] = [];
    // The service gives every audit a directory of its own; a person may have edited the files of the last one.
    const written = await writeAudit(report, files, { dir: outDir, brandName: o.brandName, brandLogo: o.brandLogo, pdf: o.pdf, ...(o.progressJson ? {} : { onKept: (k) => kept.push(k) }) });
    if (!o.progressJson) {
      console.log('');
      for (const f of report.findings) {
        console.log(`${f.severity === 'error' ? red('FIX    ') : f.certainty === 'check' ? dim('CHECK  ') : yellow('IMPROVE')} ${bold(f.title)}`);
        console.log(dim(`        ${f.certainty === 'check' ? f.verify : f.fix}`));
      }
      const c = report.compared;
      if (c) {
        console.log('');
        console.log(bold(`Since ${c.at.slice(0, 10)}: `) + `${green(`${c.fixed.length} fixed`)}, ${c.open.length} still there, ${c.fresh.length} new, ${c.unsure.length} cannot be compared`);
        for (const f of c.unsure) console.log(yellow(`  not compared: ${f.title}: ${f.why}`));
        for (const n of c.notes) console.log(dim(`  ${n}`));
      }
      const { errors, checks } = report.summary;
      const warnings = report.summary.warnings - checks;
      console.log('');
      console.log((errors ? red(`${errors} to fix, ${warnings} to improve, ${checks} to check`) : report.summary.complete ? green(`Nothing to fix · ${warnings} to improve · ${checks} to check`) : yellow(`Not fully checked · nothing to fix in the rest · ${warnings} to improve · ${checks} to check`)) + dim(` · ${report.pages.visited} pages`));
      console.log(dim(`Report: ${path.join(outDir, 'audit.html')}`));
      if (!report.summary.complete) for (const a of report.areas) if (a.status === 'partial') console.log(yellow(`Not fully checked: ${a.note}`));
      for (const k of kept) {
        console.log(yellow(`${k.file} was already there and stays as it is. This audit would change ${k.changes.length} line${k.changes.length === 1 ? '' : 's'} (all in ${k.proposal}; rename it to use it):`));
        for (const line of k.changes.slice(0, 20)) console.log(line.startsWith('+') ? green(`  ${line}`) : red(`  ${line}`));
        if (k.changes.length > 20) console.log(dim(`  … and ${k.changes.length - 20} more`));
      }
      if (files) console.log(dim(`Repeat these checks any time: tagproof run -j ${path.join(o.out, 'journeys.yaml')} -p ${path.join(o.out, 'tracking-plan.yaml')}`));
    }
    const fail = o.failOn === 'never' ? false : o.failOn === 'warning' ? report.findings.length > 0 : !report.summary.passed;
    process.exitCode = fail ? 1 : 0;
  });

program
  .command('install')
  .description('Install the test browser (once per machine), in the version TagProof works with.')
  .argument('[browsers...]', 'chromium, webkit (iPhone, Safari), firefox', ['chromium'])
  .option('--with-deps', 'also install the system libraries it needs (Linux)')
  .action((browsers: string[], o) => {
    const cli = path.join(path.dirname(createRequire(import.meta.url).resolve('playwright/package.json')), 'cli.js');
    const r = spawnSync(process.execPath, [cli, 'install', ...(o.withDeps ? ['--with-deps'] : []), ...browsers], { stdio: 'inherit' });
    process.exitCode = r.status ?? 1;
  });

program
  .command('run')
  .description('Run user journeys in real browsers and check the tracking they send against a tracking plan.')
  .requiredOption('-j, --journeys <file>', 'journeys YAML file')
  .requiredOption('-p, --plan <file>', 'tracking plan YAML file')
  .option('-o, --out <dir>', 'directory for report.html, report.json, report.md and junit.xml', 'tagproof-report')
  .option('-b, --base-url <url>', 'override base_url from the journeys file')
  .option('-d, --devices <list>', 'comma-separated devices, e.g. desktop-chrome,iphone')
  .option('--only <text>', 'only run journeys whose name contains this text')
  .option('--progress-json', 'also print what each part is doing as JSON lines (used by tagproof-server)')
  .option('--allow-orders', 'allow one order: run the first journey with places_order: true, once; without it such journeys are left out and reported as not checked')
  .option('--visits-at-once <n>', 'how many visits look at the site at the same time; a visit that places an order is always alone', '2')
  .option('--headed', 'show the browser while running')
  .option('--passthrough', 'let tracking requests reach Google / Meta (default: answered locally)')
  .option('--screenshots', 'save a screenshot after every step')
  .option('--gtm <file>', 'GTM container export: explain missing / duplicate events by replaying each run through it')
  .option('--server-sink <port>', 'listen on this port for the site backend\'s server-side events (Meta CAPI, GA4 Measurement Protocol, TikTok Events API) and check they deduplicate with the browser')
  .option('--server-host <host>', 'interface for --server-sink', '127.0.0.1')
  .option('--public-only', 'refuse localhost and private networks, also after a redirect, and end visits to pages that run away (used by tagproof-server)')
  .option('--server-relay <url>', 'read server-side events received by the TagProof service (used by tagproof-server)')
  .option('--server-wait <ms>', 'after each journey, wait this long for late server-side events', '1500')
  .addOption(new Option('--fail-on <level>', 'exit with code 1 on').choices(['error', 'warning', 'never']).default('error'))
  .action(async (o) => {
    const plan = await loadPlan(o.plan);
    const journeys = await loadJourneys(o.journeys, plan);
    if (o.baseUrl) journeys.base_url = o.baseUrl;
    if (o.passthrough) journeys.block_vendor_requests = false;
    if (o.screenshots) journeys.screenshots = true;
    const atOnce = Number(o.visitsAtOnce);
    if (!Number.isInteger(atOnce) || atOnce < 1) throw new Error('--visits-at-once must be 1 or more');
    const outDir = path.resolve(o.out);
    await mkdir(outDir, { recursive: true });

    console.log(bold(`tagproof ${VERSION}`) + dim(` · plan "${plan.name}" · ${hideUrl(journeys.base_url)}`));
    const gtm = o.gtm ? await loadContainer(o.gtm) : undefined;
    let sink: ServerEventSource | undefined;
    let local: ServerSink | undefined;
    if (o.serverRelay) sink = new RelaySource(o.serverRelay);
    if (o.serverSink !== undefined) {
      local = new ServerSink();
      sink = local;
      const url = await local.start(Number(o.serverSink), o.serverHost);
      console.log(dim(`Server sink on ${url}: point the backend's Graph API, MP and TikTok base URL here.`));
    }
    const report = await scan(plan, journeys, {
      gtm,
      ...(sink ? { server: { sink, waitMs: Number(o.serverWait) } } : {}),
      headed: o.headed,
      outDir,
      only: o.only,
      allowOrders: o.allowOrders,
      publicOnly: o.publicOnly,
      visitsAtOnce: atOnce,
      ...(o.progressJson ? { onPart: (part) => console.log(JSON.stringify({ part })) } : {}),
      devices: o.devices ? String(o.devices).split(',').map((s: string) => s.trim()).filter(Boolean) : undefined,
      onStep: (journey, device, step) => {
        const mark = step.ok ? dim('·') : red('✗');
        console.log(`  ${mark} ${dim(`${journey} [${device}]`)} ${step.index + 1}. ${step.label}${step.error ? red(` — ${step.error}`) : ''}`);
      },
    }).finally(() => local?.close());

    await writeFile(path.join(outDir, 'report.json'), JSON.stringify(report, null, 2));
    await writeFile(path.join(outDir, 'report.html'), renderHtml(report));
    await writeFile(path.join(outDir, 'junit.xml'), renderJunit(report));
    await writeFile(path.join(outDir, 'report.md'), renderMarkdown(report));
    printSummary(report);
    console.log(dim(`Report: ${path.join(outDir, 'report.html')}`));

    const fail = o.failOn === 'never' ? false : o.failOn === 'warning' ? report.issues.length > 0 : !report.summary.passed;
    process.exitCode = fail ? 1 : 0;
  });

program
  .command('validate')
  .description('Check that a tracking plan (and optionally a journeys file) is valid, without running a browser.')
  .requiredOption('-p, --plan <file>', 'tracking plan YAML file')
  .option('-j, --journeys <file>', 'journeys YAML file')
  .action(async (o) => {
    const plan = await loadPlan(o.plan);
    console.log(green(`✓ plan "${plan.name}": ${plan.events.length} events`));
    if (o.journeys) {
      const j = await loadJourneys(o.journeys, plan);
      console.log(green(`✓ journeys: ${j.journeys.length} journeys, ${j.journeys.reduce((n, x) => n + x.steps.length, 0)} steps`));
    }
  });

program
  .command('describe')
  .description('Say in words what a tracking plan and journeys require: events, devices, cookies and who receives what. Runs no browser.')
  .requiredOption('-p, --plan <file>', 'tracking plan YAML file')
  .requiredOption('-j, --journeys <file>', 'journeys YAML file')
  .option('-b, --base-url <url>', 'the address the scan will use instead of base_url')
  .option('-d, --devices <list>', 'the devices the scan will use, comma-separated')
  .option('--server-events', 'the scan will also receive what the backend sends')
  .option('--json', 'print JSON (used by tagproof-server)')
  .action(async (o) => {
    const plan = await loadPlan(o.plan);
    const d = describe(plan, await loadJourneys(o.journeys, plan), { baseUrl: o.baseUrl, devices: o.devices?.split(',').map((x: string) => x.trim()).filter(Boolean), serverEvents: o.serverEvents });
    console.log(o.json ? JSON.stringify(d) : describeText(d));
  });

program
  .command('plan-draft')
  .description('Write a tracking plan and journeys from requirements chosen by a person, using the visits of an audit. Prints JSON (used by tagproof-server).')
  .requiredOption('--from <file>', 'audit.json of a finished audit')
  .requiredOption('--choices <file>', 'JSON file with the requirements')
  .action(async (o) => {
    const json = async (f: string) => JSON.parse(await readFile(f, 'utf8'));
    console.log(JSON.stringify(draftPlan(await json(o.from), await json(o.choices))));
  });

program
  .command('preset')
  .description('Take the plan and journeys of one shop as the start for another. Its address, accounts, typed values, order permission and comments stay behind. Prints JSON.')
  .requiredOption('-j, --journeys <file>', 'journeys YAML file of the first shop')
  .requiredOption('-p, --plan <file>', 'tracking plan YAML file of the first shop')
  .option('--site <url>', 'address of the other shop')
  .action(async (o) => {
    console.log(JSON.stringify(presetOf({ journeys: await readFile(o.journeys, 'utf8'), plan: await readFile(o.plan, 'utf8') }, o.site)));
  });

program
  .command('upgrade-plan')
  .description('Bring the checks of a newer audit into the plan and journeys you use. Only adds: your own rules stay.')
  .requiredOption('-j, --journeys <file>', 'journeys YAML file in use')
  .requiredOption('-p, --plan <file>', 'tracking plan YAML file in use')
  .requiredOption('--from <dir>', 'output directory of the newer audit')
  .option('--base <dir>', 'output directory of the audit the files came from: what you took out since then stays out')
  .option('--write', 'write the files (the old ones are kept as *.bak); without it, only show what would change')
  .option('--json', 'print the result as JSON and write nothing (used by tagproof-server)')
  .action(async (o) => {
    const files = async (j: string, p: string) => ({ journeys: await readFile(j, 'utf8'), plan: await readFile(p, 'utf8') });
    // An audit that found files there already wrote its own next to them, as *.new.yaml.
    const newest = async (dir: string, name: string) => { const f = path.join(dir, `${name}.new.yaml`); return (await stat(f).catch(() => null)) ? f : path.join(dir, `${name}.yaml`); };
    const current = await files(o.journeys, o.plan);
    const up = upgradePlan(current, await files(await newest(o.from, 'journeys'), await newest(o.from, 'tracking-plan')),
      o.base ? await files(path.join(o.base, 'journeys.yaml'), path.join(o.base, 'tracking-plan.yaml')) : undefined);
    if (o.json) { console.log(JSON.stringify(up)); return; }
    for (const a of up.added) console.log(green(`+ ${a}`));
    for (const n of up.notes) console.log(yellow(`! ${n}`));
    if (!up.added.length) { console.log('Nothing to add: your files already have every check of this audit.'); return; }
    for (const [file, lines] of [[o.journeys, up.changes.journeys], [o.plan, up.changes.plan]] as const) {
      if (lines.length) console.log(bold(`\n${file}`));
      for (const line of lines) console.log(line.startsWith('+') ? green(line) : red(line));
    }
    if (!o.write) { console.log(dim('\nNothing was written. Run again with --write to use it.')); return; }
    await writeFile(`${o.journeys}.bak`, current.journeys);
    await writeFile(`${o.plan}.bak`, current.plan);
    await writeFile(o.journeys, up.journeys);
    await writeFile(o.plan, up.plan);
    console.log(dim(`\nWritten. The files as they were: ${o.journeys}.bak and ${o.plan}.bak`));
  });

program
  .command('gtm')
  .description('Audit a Google Tag Manager container export (Admin → Export Container) without loading the site.')
  .requiredOption('-c, --container <file>', 'GTM container export (JSON)')
  .option('-p, --plan <file>', 'tracking plan YAML file, to check that the container implements it')
  .option('-o, --out <dir>', 'directory for gtm-report.html, gtm-report.json and gtm-report.md', 'tagproof-report')
  .option('--no-info', 'hide notes (paused tags, unused triggers and variables, ...) in the console')
  .addOption(new Option('--fail-on <level>', 'exit with code 1 on').choices(['error', 'warning', 'never']).default('error'))
  .action(async (o) => {
    const container = await loadContainer(o.container);
    const plan = o.plan ? await loadPlan(o.plan) : undefined;
    const analysis = hider()(analyzeContainer(container, plan));
    const outDir = path.resolve(o.out);
    await mkdir(outDir, { recursive: true });
    await writeFile(path.join(outDir, 'gtm-report.json'), JSON.stringify(gtmToJson(analysis), null, 2));
    await writeFile(path.join(outDir, 'gtm-report.html'), renderGtmHtml(analysis));
    await writeFile(path.join(outDir, 'gtm-report.md'), renderGtmMarkdown(analysis));

    const { stats } = analysis;
    console.log(bold(`tagproof ${VERSION}`) + dim(` · GTM ${analysis.container.publicId} · ${stats.activeTags} active tags, ${stats.triggers} triggers, ${stats.variables} variables${plan ? ` · plan "${plan.name}"` : ''}`));
    console.log('');
    for (const f of analysis.findings) {
      if (f.severity === 'info' && !o.info) continue;
      const tag = f.severity === 'error' ? red('ERROR') : f.severity === 'warning' ? yellow('WARN ') : dim('NOTE ');
      console.log(`${tag} ${bold(GTM_RULE_LABELS[f.rule] ?? f.rule)}: ${f.message}`);
      console.log(dim(`      fix: ${f.fix}`));
    }
    const n = counts(analysis);
    console.log('');
    console.log(n.error ? red(`${n.error} error(s), ${n.warning} warning(s), ${n.info} note(s)`) : green(`No errors · ${n.warning} warning(s), ${n.info} note(s)`));
    console.log(dim(`Report: ${path.join(outDir, 'gtm-report.html')}`));
    const fail = o.failOn === 'never' ? false : o.failOn === 'warning' ? n.error + n.warning > 0 : n.error > 0;
    process.exitCode = fail ? 1 : 0;
  });

program
  .command('crawl')
  .description('Crawl a site like a first-time visitor and audit tracking on every page template.')
  .requiredOption('-u, --url <url>', 'start URL; the crawl stays on its origin')
  .option('-o, --out <dir>', 'directory for crawl-report.html, crawl-report.json and crawl-report.md', 'tagproof-report')
  .option('--max-pages <n>', 'page budget', '100')
  .option('--per-template <n>', 'pages to visit per page template (product, article, ...)', '3')
  .option('--max-depth <n>', 'link depth from the start page', '4')
  .option('--concurrency <n>', 'pages loaded in parallel', '4')
  .option('--settle <ms>', 'wait after load for late tags', '800')
  .option('-d, --device <name>', 'device profile', 'desktop-chrome')
  .option('--consent-click <selector>', 'CSS selector of the banner\'s accept button: also records what each page sends after consent')
  .option('--no-consent-required', 'do not require ad tags to wait for the cookie banner')
  .option('--no-sitemap', 'do not read robots.txt / sitemap.xml, follow links only')
  .option('--include <regex>', 'only visit paths matching this regex')
  .option('--exclude <regex>', 'skip paths matching this regex (e.g. "^/(cart|account)")')
  .option('--passthrough', 'let tracking hits reach the vendors (default: answered locally)')
  .option('--stub-libraries', 'answer gtm.js, gtag.js, fbevents.js... with an empty file (for sites that send hits without them)')
  .option('--headed', 'show the browser')
  .addOption(new Option('--fail-on <level>', 'exit with code 1 on').choices(['error', 'warning', 'never']).default('error'))
  .action(async (o) => {
    const num = (v: string, name: string) => { const n = Number(v); if (!Number.isFinite(n) || n < 0) throw new Error(`--${name} must be a number`); return n; };
    console.log(bold(`tagproof ${VERSION}`) + dim(` · crawl ${hideUrl(o.url)}`));
    const found = await crawl({
      url: o.url, maxPages: num(o.maxPages, 'max-pages'), perTemplate: Math.max(1, num(o.perTemplate, 'per-template')),
      maxDepth: num(o.maxDepth, 'max-depth'), concurrency: Math.max(1, num(o.concurrency, 'concurrency')), settleMs: num(o.settle, 'settle'),
      device: o.device, consentClick: o.consentClick, sitemap: o.sitemap, passthrough: o.passthrough, stubLibraries: o.stubLibraries, headed: o.headed,
      include: o.include ? new RegExp(o.include) : undefined, exclude: o.exclude ? new RegExp(o.exclude) : undefined,
      onPage: (p, n) => console.log(dim(`  ${String(n).padStart(3)} ${p.error ? 'ERR' : p.status ?? '---'} ${hide(pathOf(p.url))}`)),
    });
    const safe = hider(privateIn(o.url));
    const audit = safe(auditCrawl(found, { consentRequired: o.consentRequired }));
    const result = safe({ ...found, pages: found.pages.map((p) => ({ ...p, hits: p.hits.map((h) => ({ ...h, params: {}, items: undefined, request: { url: '', method: '' } })) })) });
    const outDir = path.resolve(o.out);
    await mkdir(outDir, { recursive: true });
    await writeFile(path.join(outDir, 'crawl-report.json'), JSON.stringify(crawlToJson(result, audit), null, 2));
    await writeFile(path.join(outDir, 'crawl-report.html'), renderCrawlHtml(result, audit));
    await writeFile(path.join(outDir, 'crawl-report.md'), renderCrawlMarkdown(result, audit));
    console.log('');
    for (const f of audit.findings) console.log(`${f.severity === 'error' ? red('ERROR') : yellow('WARN ')} ${bold(CRAWL_RULE_LABELS[f.rule] ?? f.rule)}: ${f.message}`);
    const s = audit.summary;
    console.log('');
    console.log((s.errors ? red(`${s.errors} error(s), ${s.warnings} warning(s)`) : green(`No errors · ${s.warnings} warning(s)`)) + dim(` · ${s.pages} pages, ${s.templates} templates`));
    console.log(dim(`Report: ${path.join(outDir, 'crawl-report.html')}`));
    const fail = o.failOn === 'never' ? false : o.failOn === 'warning' ? s.errors + s.warnings > 0 : s.errors > 0;
    process.exitCode = fail ? 1 : 0;
  });

program.parseAsync().catch((err) => {
  const text = hide(err instanceof Error ? err.message : String(err));
  // A fresh install has the Playwright package but not its browser.
  if (!(err instanceof AuditError) && /Executable doesn't exist|playwright install/.test(text)) {
    console.error(red('The test browser is not installed yet. Run "tagproof install" once (npx github:ChungKiet/tagproof install).'));
  } else console.error(red(text));
  // The service shows this sentence to the person who typed the address; other errors stay in its log.
  if (err instanceof AuditError && process.argv.includes('--progress-json')) console.log(JSON.stringify({ error: text.replace(/ \(use --[^)]*\)/, '') }));
  process.exitCode = 2;
});
