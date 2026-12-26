import type { JourneyFile, Plan } from '../config.js';
import type { Issue, RunResult } from '../types.js';
import { globToRegex } from '../util.js';
import { createContext } from './context.js';
import { checkConsistency, checkJourney } from './journey.js';
import { isGoogleInternal } from './pageview.js';
import { checkConsent, checkPii } from './privacy.js';
import { checkSchema } from './schema.js';
import { checkServer } from './server.js';

export const RULES = [
  'step_failed', 'missing_event', 'duplicate_event', 'unexpected_event', 'duplicate_transaction',
  'value_mismatch', 'value_with_shipping', 'value_unreadable', 'cross_tool_mismatch', 'missing_param', 'wrong_type',
  'invalid_value', 'missing_items', 'item_missing_field', 'item_wrong_type', 'missing_event_id',
  'pii_leak', 'consent_violation', 'consent_not_updated', 'unplanned_event', 'never_observed',
  'gtm_tag_not_sent', 'hit_outside_gtm',
  'server_event_missing', 'server_dedup_missing_id', 'server_dedup_id_mismatch', 'server_event_name_mismatch',
  'server_double_count', 'server_identity_mismatch', 'server_value_mismatch', 'server_bad_timestamp',
  'server_unhashed_pii', 'server_missing_required', 'server_consent_violation', 'server_match_keys',
] as const;

export function evaluate(plan: Plan, journeys: JourneyFile, runs: RunResult[]) {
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
  const coverage = plan.events.map((e) => ({
    planEvent: e.id,
    observed: runs.reduce((n, r) => n + r.hits.filter((h) => h.destination === e.destination && h.event === e.event).length, 0),
  }));
  // Neither does it when a request to that tool could not be read.
  const unread = new Set(runs.flatMap((r) => r.steps.flatMap((x) => x.unread ?? [])));
  const result = coverage.map((c) => (c.observed === 0 && (stopped || unread.has(plan.events.find((e) => e.id === c.planEvent)!.destination)) ? { ...c, notChecked: true } : c));
  for (const c of result) {
    if (c.observed === 0 && !('notChecked' in c)) {
      issues.push({
        fingerprint: `(all)|(all)|never_observed|${c.planEvent}`,
        rule: 'never_observed', severity: 'warning', journey: '(all)', device: '(all)', planEvent: c.planEvent,
        message: `Plan event "${c.planEvent}" was never sent in any journey. Either a journey does not cover it or the tag is broken.`,
      });
    }
  }
  return { issues, coverage: result };
}
