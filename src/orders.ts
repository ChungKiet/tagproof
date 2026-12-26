import type { JourneyDef, Plan, PlanEventDef, StepDef } from './config.js';

/** Event names that stand for a finished order: those of the tools TagProof reads, and what sites commonly push themselves. */
const ORDER_EVENT = /^((complete|place|submit)[_\s-]?(an[_\s-]?)?(order|purchase|payment)|purchased?|(order|purchase|checkout|payment|transaction)[_\s-]?(completed?|placed|success(ful)?|succeeded|confirmed|confirmation|submitted|paid))$/i;
/** Words on a button, in a selector or in a name that place an order. Buttons that only lead to the checkout are not meant. */
const ORDER_WORDS = /(place|submit|complete|confirm|send)[\s_-]*(the |your |my |a |one )?(test[\s_-]*)?(order|purchase|payment)|\bpay[\s_-]*now\b|\btest[\s_-]order\b/i;

export const isOrderEvent = (event: string): boolean => ORDER_EVENT.test(event);

/** An event that stands for one order: sent twice, it can make two. */
export const standsForOrder = (e: PlanEventDef): boolean => !!e.unique_by || isOrderEvent(e.event) || /purchase/i.test(e.id);

const expectsOrder = (step: StepDef, plan: Plan): string | undefined =>
  step.expect.filter((x) => typeof x === 'string' || x.min > 0).map((x) => (typeof x === 'string' ? x : x.event))
    .find((id) => plan.events.some((e) => e.id === id && standsForOrder(e)));

/**
 * Why a journey that says nothing about orders may still place one, or undefined. Files from before `places_order`
 * existed say nothing, and a wrong guess here costs a scan, while a wrong guess the other way costs an order.
 */
export function maybeOrder(journey: JourneyDef, plan: Plan): string | undefined {
  if (journey.places_order !== undefined) return undefined;
  for (const s of journey.steps) {
    const event = expectsOrder(s, plan);
    if (event) return `it expects ${event}`;
    if (s.click !== undefined && ORDER_WORDS.test(`${s.name ?? ''} ${s.click}`)) return `it clicks "${s.name ?? s.click}"`;
  }
  return ORDER_WORDS.test(journey.name) ? 'its name says so' : undefined;
}

/** Steps of an order journey that would place a second order: two clicks that should each send one, or the same order button twice. */
export function secondOrder(journey: JourneyDef, plan: Plan): [number, number] | undefined {
  if (!journey.places_order) return undefined;
  const clicks = journey.steps.flatMap((s, i) => (s.click === undefined ? [] : [{ i, key: expectsOrder(s, plan) ? '(sends the order event)' : '', button: ORDER_WORDS.test(`${s.name ?? ''} ${s.click}`) ? s.click : '' }]));
  for (const [n, a] of clicks.entries()) {
    const b = clicks.slice(n + 1).find((x) => (a.key && x.key) || (a.button && x.button === a.button));
    if (b) return [a.i, b.i];
  }
  return undefined;
}
