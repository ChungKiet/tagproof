import { isPlanned, type JourneyDef, type JourneyFile, type Plan, type PlanEventDef } from '../config.js';
import type { Issue, RequirementResult, RunResult } from '../types.js';
import { globToRegex } from '../util.js';
import { createContext, describe } from './context.js';
import { checkConsistency, checkJourney } from './journey.js';
import { isGoogleInternal } from './pageview.js';
import { checkConsent, checkPii } from './privacy.js';
import { checkSchema } from './schema.js';
import { checkServer } from './server.js';

export const RULES = [
  'step_failed', 'missing_event', 'duplicate_event', 'unexpected_event', 'duplicate_transaction',
  'value_mismatch', 'value_with_shipping', 'value_unreadable', 'cross_tool_mismatch', 'missing_param', 'wrong_type',
  'invalid_value', 'missing_items', 'item_missing_field', 'item_wrong_type', 'missing_event_id',
  'pii_leak', 'consent_violation', 'consent_not_updated', 'unplanned_event', 'never_observed', 'requirement_not_checked',
  'gtm_tag_not_sent', 'hit_outside_gtm',
  'server_event_missing', 'server_dedup_missing_id', 'server_dedup_id_mismatch', 'server_event_name_mismatch',
  'server_double_count', 'server_identity_mismatch', 'server_value_mismatch', 'server_bad_timestamp',
  'server_unhashed_pii', 'server_missing_required', 'server_consent_violation', 'server_match_keys',
] as const;

/** A journey that places an order, on the device it would have used, left out because nobody allowed the order. */
export interface OrderNotPlaced { journey: string; device: string }

const NO_ORDER = 'no order was allowed in this run';

/**
 * What became of one required event, device by device. Required is what `required_on` says and what a step of these
 * runs expects. Only a step that ran and was read can answer; everything else is "not checked".
 */
function requirement(def: PlanEventDef, journeys: JourneyDef[], runs: RunResult[], left: OrderNotPlaced[]): RequirementResult[] {
  const found = new Map<string, { sent: number; missing: number; open: string[] }>();
  const at = (device: string) => found.get(device) ?? found.set(device, { sent: 0, missing: 0, open: [] }).get(device)!;
  for (const device of def.required_on ?? []) at(device);
  const mins = (j: JourneyDef) => j.steps.flatMap((s, index) => s.expect.flatMap((x) => {
    const e = typeof x === 'string' ? { event: x, min: 1 } : x;
    return e.event === def.id && e.min > 0 ? [{ index, min: e.min }] : [];
  }));
  for (const run of runs) {
    const journey = journeys.find((j) => j.name === run.journey)!;
    for (const { index, min } of mins(journey)) {
      const step = run.steps.find((s) => s.index === index), to = at(run.device);
      if (!step?.ok) to.open.push(`step ${index + 1} of "${run.journey}" did not run`);
      else if (run.hits.filter((h) => h.stepIndex === index && isPlanned(def, h)).length >= min) to.sent++;
      else if (step.unread?.includes(def.destination)) to.open.push(`what the page sent while it closed at "${step.label}" could not be read`);
      else to.missing++;
    }
  }
  for (const l of left) if (mins(journeys.find((j) => j.name === l.journey)!).length) at(l.device).open.push(NO_ORDER);
  return [...found].map(([device, f]) => f.missing ? { device, status: 'missing' }
    : f.open.length || !f.sent ? { device, status: 'not_checked', reason: f.open[0] ?? 'no visit on this device gets to the step that should send it' }
    : { device, status: 'sent' });
}

export function evaluate(plan: Plan, journeys: JourneyFile, runs: RunResult[], left: OrderNotPlaced[] = []) {
  const issues: Issue[] = [];
  const ignore = plan.ignore_events.map(globToRegex);

  for (const run of runs) {
    const journey = journeys.journeys.find((j) => j.name === run.journey)!;
    const ctx = createContext(plan, journey, run);
    checkJourney(ctx);
    checkSchema(ctx);
    checkConsistency(ctx);
    checkPii(ctx);
    checkConsent(ctx);
    checkServer(ctx);

    if (plan.report_unplanned) {
      for (const hit of run.hits) {
        if (ctx.planEventOf(hit) || isGoogleInternal(hit) || ignore.some((r) => r.test(hit.event))) continue;
        // A push without an event key ({ ecommerce: null }, user data) only updates GTM's data model.
        if (hit.destination === 'datalayer' && hit.event === '(message)') continue;
        ctx.issues.add(`unplanned_event|${hit.destination}|${hit.event}`, {
          rule: 'unplanned_event', severity: 'warning', stepIndex: hit.stepIndex,
          message: `${hit.destination} event "${hit.event}" is not in the tracking plan.`,
        }, hit.id);
      }
    }
    issues.push(...ctx.issues.list);
  }

  // Once a journey stops early, not having seen an event proves nothing.
  const stopped = runs.some((r) => r.steps.some((x) => !x.ok));
  const coverage = plan.events.map((e) => {
    const devices = requirement(e, journeys.journeys, runs, left);
    return { planEvent: e.id, observed: runs.reduce((n, r) => n + r.hits.filter((h) => isPlanned(e, h)).length, 0), ...(devices.length ? { devices } : {}) };
  });
  // Neither does it when a request to that tool could not be read.
  const unread = new Set(runs.flatMap((r) => r.steps.flatMap((x) => x.unread ?? [])));
  const result = coverage.map((c) => (c.observed === 0 && (stopped || unread.has(plan.events.find((e) => e.id === c.planEvent)!.destination)) ? { ...c, notChecked: true } : c));
  for (const c of result) {
    const def = plan.events.find((e) => e.id === c.planEvent)!;
    // A step that failed and a request that could not be read have their own finding. This is what neither explains.
    for (const d of c.devices ?? []) {
      if (d.status !== 'not_checked' || !def.required_on?.includes(d.device) || d.reason === NO_ORDER || runs.some((r) => r.device === d.device && journeys.journeys.find((j) => j.name === r.journey)!.steps.some((s) => s.expect.some((x) => (typeof x === 'string' ? x : x.event) === def.id)))) continue;
      issues.push({
        fingerprint: `(all)|${d.device}|requirement_not_checked|${def.id}`,
        rule: 'requirement_not_checked', severity: 'warning', journey: '(all)', device: d.device, planEvent: def.id,
        message: `${describe(def)} is required on ${d.device} and was not checked: ${d.reason}. This is not a pass.`,
      });
    }
    if (c.observed === 0 && !('notChecked' in c) && !def.required_on && !(c.devices ?? []).some((d) => d.reason === NO_ORDER)) {
      issues.push({
        fingerprint: `(all)|(all)|never_observed|${c.planEvent}`,
        rule: 'never_observed', severity: 'warning', journey: '(all)', device: '(all)', planEvent: c.planEvent,
        message: `Plan event "${c.planEvent}" was never sent in any journey. Either a journey does not cover it or the tag is broken.`,
      });
    }
  }
  for (const l of left) {
    const events = [...new Set(journeys.journeys.find((j) => j.name === l.journey)!.steps.flatMap((s) => s.expect.map((x) => (typeof x === 'string' ? x : x.event))))];
    issues.push({
      fingerprint: `${l.journey}|${l.device}|requirement_not_checked|order`,
      rule: 'requirement_not_checked', severity: 'warning', journey: l.journey, device: l.device,
      message: `"${l.journey}" places an order and was left out, because ${NO_ORDER}.${events.length ? ` Not checked: ${events.join(', ')}.` : ''}`,
    });
  }
  return { issues, coverage: result };
}
