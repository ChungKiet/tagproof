import type { JourneyDef, Plan, PlanEventDef } from '../config.js';
import type { Hit, Issue, RunResult } from '../types.js';
import { VENDOR_NAME } from '../vendors.js';

export interface RuleContext {
  plan: Plan;
  run: RunResult;
  journey: JourneyDef;
  byId: Map<string, PlanEventDef>;
  /** Plan event a hit belongs to, if any. */
  planEventOf(hit: Hit): PlanEventDef | undefined;
  hitsOf(def: PlanEventDef, stepIndex?: number): Hit[];
  issues: IssueCollector;
}

export function describe(def: PlanEventDef): string {
  return `${VENDOR_NAME[def.destination]} "${def.event}"`;
}

/**
 * Collects issues and merges repeats of the same problem in one run
 * (e.g. the same missing param on every page view) into one issue with a count.
 */
export class IssueCollector {
  private byKey = new Map<string, Issue>();
  readonly list: Issue[] = [];

  constructor(private run: RunResult) {}

  add(key: string | null, issue: Omit<Issue, 'journey' | 'device' | 'fingerprint'>, hitId?: string): void {
    const fullKey = key ? `${this.run.journey}|${this.run.device}|${key}` : null;
    const existing = fullKey ? this.byKey.get(fullKey) : undefined;
    if (existing) {
      if (hitId) existing.hitIds = [...(existing.hitIds ?? []), hitId];
      const d = existing.details ?? (existing.details = {});
      d.occurrences = Number(d.occurrences ?? 1) + 1;
      return;
    }
    const fingerprint = fullKey ?? `${this.run.journey}|${this.run.device}|${issue.rule}|${issue.planEvent ?? ''}|${issue.stepIndex ?? ''}`;
    const full: Issue = { fingerprint, ...issue, journey: this.run.journey, device: this.run.device };
    if (hitId) full.hitIds = [...(issue.hitIds ?? []), hitId];
    this.list.push(full);
    if (fullKey) this.byKey.set(fullKey, full);
  }
}

export function createContext(plan: Plan, journey: JourneyDef, run: RunResult): RuleContext {
  const byId = new Map(plan.events.map((e) => [e.id, e]));
  const byWire = new Map(plan.events.map((e) => [`${e.destination}:${e.event}`, e]));
  const planEventOf = (hit: Hit) => byWire.get(`${hit.destination}:${hit.event}`);
  return {
    plan,
    run,
    journey,
    byId,
    planEventOf,
    hitsOf: (def, stepIndex) =>
      run.hits.filter((h) => h.destination === def.destination && h.event === def.event && (stepIndex === undefined || h.stepIndex === stepIndex)),
    issues: new IssueCollector(run),
  };
}
