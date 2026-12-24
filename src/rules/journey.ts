import type { ExpectationDef } from '../config.js';
import { describe, type RuleContext } from './context.js';

function bounds(e: ExpectationDef): { event: string; min: number; max: number } {
  if (typeof e === 'string') return { event: e, min: 1, max: 1 };
  return { event: e.event, min: e.min, max: e.max ?? Number.POSITIVE_INFINITY };
}

/** Per-step checks: the events each step should (and should not) send, and the values they carry. */
export function checkJourney(ctx: RuleContext): void {
  for (const result of ctx.run.steps) {
    const step = ctx.journey.steps[result.index];
    if (!result.ok) {
      ctx.issues.add(null, {
        rule: 'step_failed', severity: 'error', stepIndex: result.index,
        message: `Step "${result.label}" could not run: ${result.error}. Later steps were skipped.`,
      });
      continue;
    }

    for (const exp of step.expect) {
      const { event, min, max } = bounds(exp);
      const def = ctx.byId.get(event)!;
      const hits = ctx.hitsOf(def, result.index);
      if (hits.length < min) {
        ctx.issues.add(null, {
          rule: 'missing_event', severity: 'error', stepIndex: result.index, planEvent: def.id,
          message: `${describe(def)} was not sent after "${result.label}"${min > 1 ? ` (expected at least ${min}, got ${hits.length})` : ''}.`,
        });
      } else if (hits.length > max) {
        ctx.issues.add(null, {
          rule: 'duplicate_event', severity: 'error', stepIndex: result.index, planEvent: def.id,
          hitIds: hits.map((h) => h.id),
          message: `${describe(def)} was sent ${hits.length} times after "${result.label}" (expected ${max === 1 ? 'once' : `at most ${max}`}).`,
        });
      }
    }

    for (const event of step.expect_none) {
      const def = ctx.byId.get(event)!;
      const hits = ctx.hitsOf(def, result.index);
      if (hits.length) {
        ctx.issues.add(null, {
          rule: 'unexpected_event', severity: 'error', stepIndex: result.index, planEvent: def.id,
          hitIds: hits.map((h) => h.id),
          message: `${describe(def)} was sent ${hits.length} time(s) after "${result.label}", where it should not fire.`,
        });
      }
    }

    if (step.expect_value) {
      const { selector, events, param, tolerance } = step.expect_value;
      const shown = result.domValues?.[selector];
      if (shown === null || shown === undefined) {
        ctx.issues.add(null, {
          rule: 'value_unreadable', severity: 'warning', stepIndex: result.index,
          message: `Could not read a number from "${selector}" to compare with the tracked ${param}.`,
        });
      } else {
        for (const id of events) {
          const def = ctx.byId.get(id)!;
          for (const hit of ctx.hitsOf(def, result.index)) {
            const sent = Number(hit.params[param]);
            if (hit.params[param] === undefined || Number.isNaN(sent)) continue; // reported by schema rules
            if (Math.abs(sent - shown) > tolerance) {
              ctx.issues.add(`value_mismatch|${id}|${result.index}`, {
                rule: 'value_mismatch', severity: 'error', stepIndex: result.index, planEvent: id,
                message: `${describe(def)} sent ${param} = ${sent}, but the page shows ${shown} (${selector}).`,
                details: { sent, shown, difference: Number((sent - shown).toFixed(2)) },
              }, hit.id);
            }
          }
        }
      }
    }
  }

  // The same order id sent more than once (double fire, or re-sent on reload / back button).
  for (const def of ctx.plan.events) {
    if (!def.unique_by) continue;
    const groups = new Map<string, typeof ctx.run.hits>();
    for (const hit of ctx.hitsOf(def)) {
      const key = hit.params[def.unique_by];
      if (key === undefined || key === '') continue;
      const k = String(key);
      groups.set(k, [...(groups.get(k) ?? []), hit]);
    }
    for (const [key, hits] of groups) {
      if (hits.length < 2) continue;
      const steps = [...new Set(hits.map((h) => h.stepIndex + 1))];
      ctx.issues.add(null, {
        rule: 'duplicate_transaction', severity: 'error', stepIndex: hits[1].stepIndex, planEvent: def.id,
        hitIds: hits.map((h) => h.id),
        message: `${describe(def)} with ${def.unique_by} "${key}" was sent ${hits.length} times (step${steps.length > 1 ? 's' : ''} ${steps.join(', ')}). Revenue for this order is counted ${hits.length}x.`,
        details: { [def.unique_by]: key },
      });
    }
  }
}

/** Events that should agree across tools (e.g. GA4 and Meta purchase value) in the same step. */
export function checkConsistency(ctx: RuleContext): void {
  for (const rule of ctx.plan.consistency) {
    const defs = rule.events.map((id) => ctx.byId.get(id)!);
    for (const result of ctx.run.steps) {
      const firsts = defs.map((d) => ctx.hitsOf(d, result.index)[0]);
      if (firsts.some((h) => !h)) continue;
      for (const field of rule.fields) {
        const values = firsts.map((h) => h!.params[field]);
        if (values.some((v) => v === undefined)) continue;
        const numeric = values.every((v) => typeof v === 'number');
        const agree = numeric
          ? Math.max(...(values as number[])) - Math.min(...(values as number[])) <= rule.tolerance
          : new Set(values.map((v) => String(v))).size === 1;
        if (!agree) {
          ctx.issues.add(`cross_tool_mismatch|${rule.events.join('+')}|${field}`, {
            rule: 'cross_tool_mismatch', severity: 'error', stepIndex: result.index,
            hitIds: firsts.map((h) => h!.id),
            message: `"${field}" differs between ${defs.map((d, i) => `${describe(d)} (${JSON.stringify(values[i])})`).join(' and ')}.`,
            details: { field, values },
          });
        }
      }
    }
  }
}
