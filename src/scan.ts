import { readFileSync } from 'node:fs';
import { PrivateAddressError, resolvePublic, startGuardProxy, type GuardProxy } from './audit/guard.js';
import { stepLabel, type JourneyDef, type JourneyFile, type Plan } from './config.js';
import type { Container } from './gtm/container.js';
import { explainWithGtm } from './gtm/rootcause.js';
import { hider, hideUrl, privateIn, type Hider } from './hide.js';
import { maybeOrder } from './orders.js';
import { evaluate, type OrderNotPlaced } from './rules/index.js';
import { BrowserPool, runJourney, type RunOptions } from './runner.js';
import type { ReceivedEvent, ServerEventSource } from './server/sink.js';
import type { ConsentState, Issue, RunResult, ScanReport, ServerHit } from './types.js';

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
  /** Allow one order: the first journey with `places_order: true` runs, once. Every other is left out and reported as not checked. */
  allowOrders?: boolean;
  /**
   * The scan runs on a server that others also rely on: its browsers reach public addresses only, also after a redirect,
   * and are contained like those of an audit.
   */
  publicOnly?: boolean;
  /** GTM container export: replay each run through it to explain missing and duplicate events. */
  gtm?: Container;
  /** How many visits look at the site at the same time; 2 when left out. One that places an order is always alone. */
  visitsAtOnce?: number;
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

const isPrivate = (host: string) => `${host} is a private or local address, which this server does not let scans open`;

/** Says what a scan could not do, for its verdict. Empty when it did everything. */
export function notDone({ summary, ordersNotPlaced }: ScanReport): string {
  const many = (n: number, one: string, more: string) => `${n} ${n === 1 ? one : more}`;
  return [
    ...(summary.stepsNotRun ? [`${many(summary.stepsNotRun, 'step', 'steps')} did not run`] : []),
    ...(summary.requirementsNotChecked ? [`${many(summary.requirementsNotChecked, 'required event was', 'required events were')} not checked`] : []),
    ...(ordersNotPlaced?.length ? [`${many(ordersNotPlaced.length, 'visit that places an order was', 'visits that place an order were')} left out`] : []),
  ].join(', ');
}

/** What a visit reports in short, in words. */
function explain(error: string): string {
  const [, kind, about] = /^(RUNAWAY|BOTCHECK|PRIVATE) (.*)$/s.exec(error) ?? [];
  if (kind === 'RUNAWAY') return `The page ${about}, so the visit was ended`;
  if (kind === 'BOTCHECK') return `The site took this visit for a bot (HTTP ${about}). Allow it in the bot protection of the site and scan again`;
  if (kind === 'PRIVATE') return `The visit was led to ${isPrivate(about)}`;
  return error;
}

export async function scan(plan: Plan, journeys: JourneyFile, opts: ScanOptions = {}): Promise<ScanReport> {
  // A filter that matches nothing must not look like a scan that found nothing.
  const wanted = journeys.journeys.filter((j) => !opts.only || j.name.toLowerCase().includes(opts.only.toLowerCase()));
  if (!wanted.length) throw new Error(`No journey has "${opts.only}" in its name, so there is nothing to check. Journeys: ${journeys.journeys.map((j) => j.name).join(', ')}`);
  const started = Date.now();
  const safe = hider([...privateIn(journeys.base_url), ...wanted.flatMap((j) => j.steps.flatMap((s) => [...(s.fill?.pii ? [s.fill.value] : []), ...(s.goto ? privateIn(new URL(s.goto, journeys.base_url).href) : [])]))]);
  const onPart: RunOptions['onPart'] = opts.onPart && ((p) => opts.onPart!(safe(p)));
  let guard: GuardProxy | undefined;
  if (opts.publicOnly) {
    const { protocol, hostname } = new URL(journeys.base_url);
    if (!/^https?:$/.test(protocol)) throw new Error('base_url: only http and https addresses can be scanned');
    // A name that does not resolve right now is for the first step to report.
    await resolvePublic(hostname).catch((err) => { if (err instanceof PrivateAddressError) throw new Error(`base_url: ${isPrivate(hostname)}. For your own staging site, start tagproof-server with -audit-allow-private`); });
    guard = await startGuardProxy();
  }
  const pool = new BrowserPool(opts.headed, guard ? { proxy: guard.url, contain: true } : {});
  const runs: RunResult[] = [];
  const left: OrderNotPlaced[] = [];
  const devicesOf = (j: JourneyDef) => (j.places_order ? (j.devices?.length ? j.devices : journeys.devices).slice(0, 1) : opts.devices ?? j.devices ?? journeys.devices);
  const partOf = (j: JourneyDef, device: string) => ({ id: `${journeys.journeys.indexOf(j)}|${device}`, name: `${j.name} · ${device}` });
  for (const j of wanted) for (const d of devicesOf(j)) onPart?.({ ...partOf(j, d), state: 'waiting' });
  const visits: { journey: JourneyDef; device: string }[] = [];
  const visit = async (journey: JourneyDef, device: string): Promise<RunResult> => {
    const part = partOf(journey, device), total = journey.steps.length;
    onPart?.({ ...part, state: 'running', note: `Step 1 of ${total}` });
    await opts.server?.sink.drain(); // late events of an earlier run or of no run at all
    const run = await runJourney(journeys, journey, device, pool, { ...opts, plan, onPart, watch: !!guard, refused: guard?.refused, onStep: (j, d, s) => {
      if (s.error) s.error = explain(s.error);
      opts.onStep?.(j, d, safe(s));
      const next = journey.steps[s.index + 1];
      onPart?.({ ...part, ...(!s.ok ? { state: 'stopped', note: `Stopped at step ${s.index + 1} of ${total}: ${s.label}` }
        : next ? { state: 'running', note: `Step ${s.index + 2} of ${total}: ${stepLabel(next, s.index + 1)}` } : { state: 'done', note: `${total} of ${total} steps` }) });
    } });
    if (opts.server) {
      if (opts.server.waitMs) await new Promise((r) => setTimeout(r, opts.server!.waitMs));
      run.serverHits = attachServerHits(run, await opts.server.sink.drain(), journey.steps.map((s) => s.consent));
    }
    safe.add(run.secrets ?? []);
    return run;
  };
  let ordered = '';
  try {
    for (const journey of wanted) {
      const own = journey.devices?.length ? journey.devices : journeys.devices;
      const guess = maybeOrder(journey, plan);
      // Also with a permission: that was given for the order a person knows about.
      const reason = guess ? `it looks like it places an order (${guess}) and nobody has confirmed that. Write "places_order: true" under this journey if it buys something, or "places_order: false" if it does not`
        : !journey.places_order ? undefined : !opts.allowOrders ? 'no order was allowed in this run'
        : ordered ? `one run places one order at most, and "${ordered}" has placed it` : undefined;
      if (reason) {
        left.push({ journey: journey.name, device: own[0], reason });
        for (const d of devicesOf(journey)) onPart?.({ ...partOf(journey, d), state: 'skipped', note: guess ? 'It may place an order, and nobody has confirmed that' : reason });
        continue;
      }
      if (journey.places_order) ordered = journey.name;
      // One permission is one order: more devices would each place another.
      for (const device of devicesOf(journey)) visits.push({ journey, device });
    }
    // Most of a visit is waiting for late events, so two take hardly longer than one. Alone are those with an order, and all of
    // them when the site's server reports too: what it sends does not say which visit it is about.
    const atOnce = opts.headed || opts.server ? 1 : Math.max(1, opts.visitsAtOnce ?? 2);
    const open = new Set<Promise<void>>(), all: Promise<void>[] = [];
    for (const [n, v] of visits.entries()) {
      const most = v.journey.places_order ? 1 : atOnce;
      while (open.size >= most) await Promise.race(open);
      const one: Promise<void> = visit(v.journey, v.device).then((run) => { runs[n] = run; }).finally(() => open.delete(one));
      one.catch(() => undefined); // told below
      open.add(one); all.push(one);
      if (v.journey.places_order) await one;
    }
    await Promise.all(all);
  } finally {
    await pool.close();
    await guard?.close();
  }
  const { issues, coverage } = evaluate(plan, journeys, runs, left);
  let gtm: ScanReport['gtm'];
  if (opts.gtm) {
    const { added, simulated } = explainWithGtm(plan, runs, issues, opts.gtm);
    issues.push(...added);
    gtm = { container: opts.gtm.publicId, version: opts.gtm.versionId, simulatedRuns: simulated };
  }
  for (const i of issues) i.where = whereOf(i, runs, wanted);
  const errors = issues.filter((i) => i.severity === 'error').length;
  const stepsNotRun = runs.reduce((n, r) => n + wanted.find((j) => j.name === r.journey)!.steps.length - r.steps.filter((s) => s.ok).length, 0);
  const trackingErrors = issues.some((i) => i.severity === 'error' && i.rule !== 'step_failed');
  const requirementsNotChecked = coverage.reduce((n, c) => n + (c.devices ?? []).filter((d) => d.status === 'not_checked').length, 0);
  const status: ScanReport['summary']['status'] = trackingErrors ? 'failed' : stepsNotRun || requirementsNotChecked || left.length || !runs.length ? 'incomplete' : 'passed';
  return withoutPrivate({
    tool: { name: 'tagproof', version: VERSION },
    plan: plan.name,
    baseUrl: journeys.base_url,
    startedAt: new Date(started).toISOString(),
    durationMs: Date.now() - started,
    runs,
    issues,
    coverage,
    ...(left.length ? { ordersNotPlaced: left } : {}),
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
      requirementsNotChecked,
    },
  }, safe);
}

/** The report as everybody may see it. The rules have looked at the raw data by now; nothing after this needs it. */
function withoutPrivate(report: ScanReport, safe: Hider): ScanReport {
  const { runs, ...rest } = report;
  return {
    ...safe(rest),
    runs: runs.map(({ hits, serverHits, secrets: _, ...run }) => ({
      ...safe(run), sensitiveValues: [], hits: hits.map(safe.hit), ...(serverHits ? { serverHits: serverHits.map(safe.hit) } : {}),
    })),
  };
}

function whereOf(i: Issue, runs: RunResult[], journeys: JourneyDef[]): Issue['where'] {
  const step = runs.find((r) => r.journey === i.journey && r.device === i.device)?.steps.find((s) => s.index === i.stepIndex);
  const def = journeys.find((j) => j.name === i.journey);
  if (!step || !def) return undefined;
  const choice = def.steps.slice(0, step.index + 1).filter((s) => s.consent).at(-1)?.consent;
  return {
    step: step.label, n: step.index + 1, of: def.steps.length, url: hideUrl(step.url), ...(step.at ? { at: new Date(step.at).toISOString() } : {}),
    consent: choice === 'granted' ? 'Accepted' : choice === 'denied' ? 'Refused' : def.steps.some((s) => s.consent) ? 'Not answered yet' : 'No choice made',
  };
}
