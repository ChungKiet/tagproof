import { readFileSync } from 'node:fs';
import type { JourneyFile, Plan } from './config.js';
import type { Container } from './gtm/container.js';
import { explainWithGtm } from './gtm/rootcause.js';
import { evaluate } from './rules/index.js';
import { BrowserPool, runJourney, type RunOptions } from './runner.js';
import type { ReceivedEvent, ServerEventSource } from './server/sink.js';
import type { ConsentState, RunResult, ScanReport, ServerHit } from './types.js';

export const VERSION: string = (() => {
  try {
    return JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version;
  } catch {
    return '0.0.0';
  }
})();

export interface ScanOptions extends RunOptions {
  /** Override the devices of every journey. */
  devices?: string[];
  /** Only run journeys whose name contains this text. */
  only?: string;
  /** GTM container export: replay each run through it to explain missing and duplicate events. */
  gtm?: Container;
  /** Collect the site backend's server-side events (CAPI, MP, Events API) during each run. */
  server?: { sink: ServerEventSource; waitMs?: number };
}

/** Give server events of one run an id and the journey step (and consent) they happened in. */
export function attachServerHits(run: RunResult, received: ReceivedEvent[], consentSteps: (ConsentState | undefined)[]): ServerHit[] {
  let n = 0;
  return received.map((e) => {
    let step = -1;
    for (const s of run.steps) if (s.at !== undefined && s.at <= e.receivedAt) step = s.index;
    let consent: ConsentState = 'unknown';
    for (let i = 0; i <= step; i++) consent = consentSteps[i] ?? consent;
    return { ...e, id: `s${++n}`, stepIndex: step < 0 ? 0 : step, userConsent: consent };
  });
}

export async function scan(plan: Plan, journeys: JourneyFile, opts: ScanOptions = {}): Promise<ScanReport> {
  // A filter that matches nothing must not look like a scan that found nothing.
  const wanted = journeys.journeys.filter((j) => !opts.only || j.name.toLowerCase().includes(opts.only.toLowerCase()));
  if (!wanted.length) throw new Error(`No journey has "${opts.only}" in its name, so there is nothing to check. Journeys: ${journeys.journeys.map((j) => j.name).join(', ')}`);
  const started = Date.now();
  const pool = new BrowserPool(opts.headed);
  const runs: RunResult[] = [];
  try {
    for (const journey of wanted) {
      for (const device of opts.devices ?? journey.devices ?? journeys.devices) {
        await opts.server?.sink.drain(); // late events of an earlier run or of no run at all
        const run = await runJourney(journeys, journey, device, pool, { ...opts, plan });
        if (opts.server) {
          if (opts.server.waitMs) await new Promise((r) => setTimeout(r, opts.server!.waitMs));
          run.serverHits = attachServerHits(run, await opts.server.sink.drain(), journey.steps.map((s) => s.consent));
        }
        runs.push(run);
      }
    }
  } finally {
    await pool.close();
  }
  const { issues, coverage } = evaluate(plan, journeys, runs);
  let gtm: ScanReport['gtm'];
  if (opts.gtm) {
    const { added, simulated } = explainWithGtm(plan, runs, issues, opts.gtm);
    issues.push(...added);
    gtm = { container: opts.gtm.publicId, version: opts.gtm.versionId, simulatedRuns: simulated };
  }
  const errors = issues.filter((i) => i.severity === 'error').length;
  const stepsNotRun = runs.reduce((n, r) => n + wanted.find((j) => j.name === r.journey)!.steps.length - r.steps.filter((s) => s.ok).length, 0);
  const trackingErrors = issues.some((i) => i.severity === 'error' && i.rule !== 'step_failed');
  const status = trackingErrors ? 'failed' : stepsNotRun || !runs.length ? 'incomplete' : 'passed';
  return {
    tool: { name: 'tagproof', version: VERSION },
    plan: plan.name,
    baseUrl: journeys.base_url,
    startedAt: new Date(started).toISOString(),
    durationMs: Date.now() - started,
    runs,
    issues,
    coverage,
    ...(gtm ? { gtm } : {}),
    ...(opts.server ? {
      server: {
        sink: opts.server.sink.url,
        events: runs.reduce((n, r) => n + (r.serverHits?.length ?? 0), 0),
        unknownRequests: opts.server.sink.unknown.map(({ method, url }) => ({ method, url })),
      },
    } : {}),
    summary: {
      runs: runs.length,
      hits: runs.reduce((n, r) => n + r.hits.length, 0),
      errors,
      warnings: issues.length - errors,
      passed: status === 'passed',
      status,
      stepsNotRun,
    },
  };
}
