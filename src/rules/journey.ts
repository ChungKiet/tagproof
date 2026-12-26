import { isPlanned, valueChecks, type ExpectationDef } from '../config.js';
import type { Destination, Hit } from '../types.js';
import { describe, type RuleContext } from './context.js';
import { VENDOR_NAME } from '../vendors.js';
import { doublePageViewCause } from './pageview.js';

/** Plan events a step should send. */
const expectedIds = (step: { expect: ExpectationDef[] }): string[] => step.expect.map((e) => bounds(e).event);

function bounds(e: ExpectationDef): { event: string; min: number; max: number } {
  if (typeof e === 'string') return { event: e, min: 1, max: 1 };
  return { event: e.event, min: e.min, max: e.max ?? Number.POSITIVE_INFINITY };
}

/**
 * What sending one order several times can do to the numbers. The browser only shows what was sent; each tool has
 * its own way to recognise a repeat, so this never says what the tool ended up counting.
 */
function repeatEffect(destination: Destination, hits: Hit[]): string {
  switch (destination) {
    case 'ga4':
      return 'GA4 normally keeps one purchase per transaction_id and user, so its revenue may still be right, but nothing else that reads this event is protected.';
    case 'gads':
      return 'Google Ads drops repeats with the same transaction_id for one conversion action; relying on that hides the double trigger.';
    case 'meta':
    case 'tiktok': {
      const ids = new Set(hits.map((h) => h.eventId || h.id));
      return ids.size === 1 ? 'All of them carry the same event id, which lets the tool recognise the repeats.' : 'They do not share an event id, so the tool can count the order more than once.';
    }
    default:
      return 'Every tag that listens to it can fire each time.';
  }
}

const money = (n: number) => Number(n.toFixed(2));

/**
 * Google defines the value of a GA4 purchase as the sum of price x quantity, without shipping and tax. Flagged only
 * when the numbers in the event itself prove the difference is exactly shipping and tax.
 * https://developers.google.com/analytics/devguides/collection/protocol/ga4/reference/events#purchase
 */
function checkGa4Value(ctx: RuleContext): void {
  for (const hit of ctx.run.hits) {
    if (hit.destination !== 'ga4' || hit.event !== 'purchase' || !hit.items?.length) continue;
    const num = (v: unknown) => (v === undefined || v === '' ? NaN : Number(v));
    const value = num(hit.params.value);
    const goods = money(hit.items.reduce((sum, i) => sum + num(i.price) * (i.quantity === undefined ? 1 : num(i.quantity)), 0));
    const extra = money((num(hit.params.shipping) || 0) + (num(hit.params.tax) || 0));
    if (Number.isNaN(value) || Number.isNaN(goods) || extra <= 0.02 || Math.abs(value - goods - extra) > 0.02) continue;
    const planEvent = ctx.planEventOf(hit)?.id;
    if (ctx.issues.list.some((i) => i.rule === 'value_mismatch' && i.planEvent === planEvent && i.hitIds?.includes(hit.id))) continue; // said already
    ctx.issues.add('value_with_shipping', {
      rule: 'value_with_shipping', severity: 'warning', stepIndex: hit.stepIndex, planEvent,
      message: `GA4 "purchase" sent value = ${value}, which is the goods (${goods}) plus shipping and tax (${extra}). Google defines value without them, so GA4 revenue will be higher than the sales of goods. If you want the order total here, keep it, but compare it with the order total only.`,
      details: { value, goods, shippingAndTax: extra },
    }, hit.id);
  }
}

/** Per-step checks: the events each step should (and should not) send, and the values they carry. */
export function checkJourney(ctx: RuleContext): void {
  for (const result of ctx.run.steps) {
    const step = ctx.journey.steps[result.index];
    if (!result.ok) {
      const later = ctx.journey.steps.length - result.index - 1;
      const events = [...new Set(ctx.journey.steps.slice(result.index).flatMap(expectedIds))];
      ctx.issues.add(null, {
        rule: 'step_failed', severity: 'error', stepIndex: result.index,
        message: `Step "${result.label}" could not run: ${result.error}.${later ? ` ${later === 1 ? 'The step after it was' : `The ${later} steps after it were`} skipped.` : ''}${events.length ? ` Not checked: ${events.join(', ')}.` : ''}`,
        details: { stepsSkipped: later, notChecked: events },
      });
      continue;
    }

    for (const exp of step.expect) {
      const { event, min, max } = bounds(exp);
      const def = ctx.byId.get(event)!;
      const hits = ctx.hitsOf(def, result.index);
      if (hits.length < min) {
        const unread = result.unread?.includes(def.destination);
        const elsewhere = def.tracking_id && !hits.length ? [...new Set(ctx.run.hits.filter((h) => h.stepIndex === result.index && isPlanned({ ...def, tracking_id: undefined }, h)).map((h) => h.trackingId ?? 'an unknown id'))] : [];
        ctx.issues.add(null, {
          rule: 'missing_event', severity: unread ? 'warning' : 'error', stepIndex: result.index, planEvent: def.id,
          message: `${describe(def)} was not sent after "${result.label}"${min > 1 ? ` (expected at least ${min}, got ${hits.length})` : ''}.${elsewhere.length ? ` It was sent to ${elsewhere.join(', ')} instead.` : ''}${unread ? ` Not proven: the page sent ${VENDOR_NAME[def.destination]} something while it closed that could not be read.` : ''}`,
        });
      } else if (hits.length > max) {
        ctx.issues.add(null, {
          rule: 'duplicate_event', severity: 'error', stepIndex: result.index, planEvent: def.id,
          hitIds: hits.map((h) => h.id),
          message: `${describe(def)} was sent ${hits.length} times after "${result.label}" (expected ${max === 1 ? 'once' : `at most ${max}`}).${def.destination === 'ga4' && def.event === 'page_view' ? doublePageViewCause(hits, ctx.run.hits.filter((h) => h.stepIndex === result.index)) : ''}`,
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

    for (const { selector, events, param, tolerance } of valueChecks(step)) {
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

  checkGa4Value(ctx);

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
        message: `${describe(def)} with ${def.unique_by} "${key}" was sent ${hits.length} times (step${steps.length > 1 ? 's' : ''} ${steps.join(', ')}). ${repeatEffect(def.destination, hits)}`,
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
