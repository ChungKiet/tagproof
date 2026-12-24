#!/usr/bin/env node
import { Command, Option } from 'commander';
import { mkdir, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { loadJourneys, loadPlan } from './config.js';
import { loadContainer } from './gtm/container.js';
import { analyzeContainer, GTM_RULE_LABELS } from './gtm/lint.js';
import { counts, gtmToJson, renderGtmHtml, renderGtmMarkdown } from './gtm/report.js';
import { renderHtml, RULE_LABELS } from './report/html.js';
import { renderJunit } from './report/junit.js';
import { renderMarkdown } from './report/markdown.js';
import { scan, VERSION } from './scan.js';
import type { ScanReport } from './types.js';

const color = process.stdout.isTTY && !process.env.NO_COLOR;
const paint = (code: number) => (s: string) => (color ? `\x1b[${code}m${s}\x1b[0m` : s);
const red = paint(31), yellow = paint(33), green = paint(32), dim = paint(2), bold = paint(1);

function printSummary(report: ScanReport): void {
  console.log('');
  for (const run of report.runs) {
    const errs = report.issues.filter((i) => i.journey === run.journey && i.device === run.device && i.severity === 'error').length;
    console.log(`${errs ? red('✗') : green('✓')} ${run.journey} ${dim(`[${run.device}]`)} ${dim(`${run.hits.length} hits`)}${errs ? red(` ${errs} error(s)`) : ''}`);
  }
  const shown = [...report.issues].sort((a, b) => (a.severity === b.severity ? 0 : a.severity === 'error' ? -1 : 1));
  if (shown.length) console.log('');
  for (const i of shown) {
    const tag = i.severity === 'error' ? red('ERROR') : yellow('WARN ');
    const where = i.journey === '(all)' ? '' : dim(` (${i.journey} · ${i.device}${i.stepIndex !== undefined ? ` · step ${i.stepIndex + 1}` : ''})`);
    console.log(`${tag} ${bold(RULE_LABELS[i.rule] ?? i.rule)}: ${i.message}${where}`);
  }
  const { summary } = report;
  console.log('');
  console.log(
    summary.passed
      ? green(`PASSED · ${summary.runs} runs · ${summary.hits} hits · ${summary.warnings} warning(s)`)
      : red(`FAILED · ${summary.errors} error(s), ${summary.warnings} warning(s) · ${summary.runs} runs · ${summary.hits} hits`),
  );
}

const program = new Command();
program.name('tagproof').description('QA for analytics tracking: GA4, Meta Pixel, TikTok Pixel, Google Ads and the dataLayer.').version(VERSION);

program
  .command('run')
  .description('Run user journeys in real browsers and check the tracking they send against a tracking plan.')
  .requiredOption('-j, --journeys <file>', 'journeys YAML file')
  .requiredOption('-p, --plan <file>', 'tracking plan YAML file')
  .option('-o, --out <dir>', 'directory for report.html, report.json, report.md and junit.xml', 'tagproof-report')
  .option('-b, --base-url <url>', 'override base_url from the journeys file')
  .option('-d, --devices <list>', 'comma-separated devices, e.g. desktop-chrome,iphone')
  .option('--only <text>', 'only run journeys whose name contains this text')
  .option('--headed', 'show the browser while running')
  .option('--passthrough', 'let tracking requests reach Google / Meta (default: answered locally)')
  .option('--screenshots', 'save a screenshot after every step')
  .option('--gtm <file>', 'GTM container export: explain missing / duplicate events by replaying each run through it')
  .addOption(new Option('--fail-on <level>', 'exit with code 1 on').choices(['error', 'warning', 'never']).default('error'))
  .action(async (o) => {
    const plan = await loadPlan(o.plan);
    const journeys = await loadJourneys(o.journeys, plan);
    if (o.baseUrl) journeys.base_url = o.baseUrl;
    if (o.passthrough) journeys.block_vendor_requests = false;
    if (o.screenshots) journeys.screenshots = true;
    const outDir = path.resolve(o.out);
    await mkdir(outDir, { recursive: true });

    console.log(bold(`tagproof ${VERSION}`) + dim(` · plan "${plan.name}" · ${journeys.base_url}`));
    const gtm = o.gtm ? await loadContainer(o.gtm) : undefined;
    const report = await scan(plan, journeys, {
      gtm,
      headed: o.headed,
      outDir,
      only: o.only,
      devices: o.devices ? String(o.devices).split(',').map((s: string) => s.trim()).filter(Boolean) : undefined,
      onStep: (journey, device, step) => {
        const mark = step.ok ? dim('·') : red('✗');
        console.log(`  ${mark} ${dim(`${journey} [${device}]`)} ${step.index + 1}. ${step.label}${step.error ? red(` — ${step.error}`) : ''}`);
      },
    });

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
    const analysis = analyzeContainer(container, plan);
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

program.parseAsync().catch((err) => {
  console.error(red(err instanceof Error ? err.message : String(err)));
  process.exitCode = 2;
});
