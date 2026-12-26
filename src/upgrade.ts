/**
 * Brings the checks of a newer audit into a plan and journeys that are already in use, and may have been edited since.
 * It only adds. Nothing that is checked today is removed or changed: an event the new audit did not see may be the very
 * thing that broke, and a rule somebody wrote by hand is there for a reason. What was not taken over is said in `notes`.
 */
import { isMap, isScalar, isSeq, parseDocument, type Document, type ToStringOptions, type YAMLMap, type YAMLSeq } from 'yaml';
import { parseJourneys, parsePlan, stepLabel, type StepDef } from './config.js';
import type { Destination } from './types.js';
import { lineDiff } from './util.js';
import { VENDOR_SHORT } from './vendors.js';

export interface PlanFiles { journeys: string; plan: string }
export interface Upgrade extends PlanFiles {
  /** What is checked from now on, in words. Empty: nothing to add, and both files are returned as they were. */
  added: string[];
  /** What the new audit found but was left alone, and why. */
  notes: string[];
  /** The changed lines of each file (`+ ` / `- `). */
  changes: { journeys: string[]; plan: string[] };
}

type Raw = Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any
const ACTIONS = ['goto', 'click', 'fill', 'select', 'reload', 'wait'] as const;
const actionOf = (s: Raw) => JSON.stringify(ACTIONS.filter((a) => s[a] !== undefined).map((a) => [a, s[a]]));
const idOf = (e: unknown): string => (typeof e === 'string' ? e : (e as Raw).event);
/** The same expectation under the id the merged plan uses, written as it was: `ga4.page_view` or `{ event, min, max }`. */
const withId = (e: string | Raw, id: string) => (typeof e === 'string' ? id : { ...e, event: id });
const sameEvent = (a: Raw, b: Raw) => a.destination === b.destination && String(a.event).toLowerCase() === String(b.event).toLowerCase();
const eventName = (e: Raw) => `${VENDOR_SHORT[e.destination as Destination] ?? e.destination} ${e.event}`;

function open(text: string, file: string): Document {
  const doc = parseDocument(text);
  if (doc.errors.length) throw new Error(`Invalid ${file}: ${doc.errors[0].message}`);
  return doc;
}

/** Writes the document in the style that changes the fewest lines of the original, with its line endings. */
function write(doc: Document, original: string): string {
  let best = '', fewest = Infinity;
  for (const indentSeq of [true, false]) for (const indent of [2, 4]) for (const flowCollectionPadding of [true, false]) {
    const text = doc.toString({ lineWidth: 0, indent, indentSeq, flowCollectionPadding } satisfies ToStringOptions);
    const n = lineDiff(original, text).length;
    if (n < fewest) { best = text; fewest = n; }
  }
  return original.includes('\r\n') ? best.replace(/\r?\n/g, '\r\n') : best;
}

/** Everything in `before` is still in `after`, in the same order. Lists may have grown; nothing else may differ. */
function keeps(before: unknown, after: unknown): boolean {
  if (Array.isArray(before)) {
    if (!Array.isArray(after)) return false;
    let at = 0;
    return before.every((b) => { while (at < after.length && !keeps(b, after[at])) at++; return at++ < after.length; });
  }
  if (before && typeof before === 'object') return !!after && typeof after === 'object' && Object.entries(before).every(([k, v]) => keeps(v, (after as Raw)[k]));
  return Object.is(before, after);
}

/**
 * @param current  the files in use
 * @param proposed the files a new audit wrote
 * @param base     the files the project started from. With them, a check that somebody took out on purpose stays out.
 */
export function upgradePlan(current: PlanFiles, proposed: PlanFiles, base?: PlanFiles): Upgrade {
  parseJourneys(current.journeys, parsePlan(current.plan));
  parseJourneys(proposed.journeys, parsePlan(proposed.plan));
  const planDoc = open(current.plan, 'tracking plan'), jDoc = open(current.journeys, 'journeys file');
  const plan = planDoc.toJS() as Raw, journeys = jDoc.toJS() as Raw;
  const newPlan = open(proposed.plan, 'new plan').toJS() as Raw, newJourneys = open(proposed.journeys, 'new journeys').toJS() as Raw;
  const basePlan = base && (open(base.plan, 'first plan').toJS() as Raw), baseJourneys = base && (open(base.journeys, 'first journeys').toJS() as Raw);
  const added: string[] = [], notes: string[] = [];

  // Settings a newer version writes. Without the first files nobody can tell "not known then" from "taken out".
  for (const [doc, now, next, was] of [[planDoc, plan, newPlan, basePlan], [jDoc, journeys, newJourneys, baseJourneys]] as const) {
    for (const k of Object.keys(next)) {
      if (['events', 'journeys', 'name', 'description'].includes(k) || now[k] !== undefined || !was || was[k] !== undefined) continue;
      doc.set(k, doc.createNode(next[k]));
      added.push(`Setting ${k}: ${JSON.stringify(next[k])}`);
    }
  }
  if (newPlan.consent?.required && !plan.consent?.required) notes.push('The site shows a cookie banner, but the plan does not require consent. Set "consent: required: true" if visitors have to agree first.');

  // Events: known by what they are, because the id may have been renamed.
  const events = planDoc.get('events', true) as YAMLSeq;
  const ids = new Map<string, string>(); // id in the new files → id in the merged plan
  const newIds = new Set<string>();
  for (const e of newPlan.events as Raw[]) {
    const same = (plan.events as Raw[]).filter((x) => sameEvent(x, e));
    const there = same.find((x) => x.id === e.id) ?? same[0];
    if (there) { ids.set(e.id, there.id); continue; }
    if (basePlan?.events.some((x: Raw) => sameEvent(x, e))) { notes.push(`${eventName(e)}: taken out of the plan before, so it stays out.`); continue; }
    if (plan.events.some((x: Raw) => x.id === e.id)) { notes.push(`${eventName(e)}: not added, because the plan uses the id "${e.id}" for another event.`); continue; }
    events.add(planDoc.createNode(e));
    ids.set(e.id, e.id);
    newIds.add(e.id);
    added.push(`${eventName(e)}: new in the plan`);
  }
  for (const e of plan.events as Raw[]) {
    if (basePlan?.events.some((x: Raw) => sameEvent(x, e)) && !newPlan.events.some((x: Raw) => sameEvent(x, e))) {
      notes.push(`${eventName(e)}: in the plan, but this audit did not see it. It is still checked: it may have stopped working.`);
    }
  }
  const nameOf = (id: string) => eventName([...plan.events, ...newPlan.events].find((e: Raw) => e.id === id));

  const seq = jDoc.get('journeys', true) as YAMLSeq;
  const more = new Map<string, Set<string>>(); // event id → steps that now expect it
  const kept = new Map<string, string[]>(); // event and reason → steps left alone
  const left = (id: string, why: string, where: string) => { const k = `${id}\n${why}`; kept.set(k, [...(kept.get(k) ?? []), where]); };
  const taken = new Set<number>();
  let grown = 0;
  for (const nj of newJourneys.journeys as Raw[]) {
    const before = baseJourneys?.journeys.find((j: Raw) => j.name === nj.name) as Raw | undefined;
    const at = findJourney(journeys.journeys, nj, taken);
    if (at < 0) {
      if (before) { notes.push(`Journey "${nj.name}": taken out or rewritten before, so it is left alone.`); continue; }
      const steps = nj.steps.map((s: Raw) => {
        const { expect, ...rest } = s;
        const known = (expect ?? []).filter((x: unknown) => ids.has(idOf(x))).map((x: string | Raw) => withId(x, ids.get(idOf(x))!));
        return known.length ? { ...rest, expect: known } : rest;
      });
      seq.add(jDoc.createNode({ ...nj, steps }));
      added.push(`Journey "${nj.name}": new, ${steps.length} step${steps.length === 1 ? '' : 's'}`);
      continue;
    }
    taken.add(at);
    const cj = journeys.journeys[at] as Raw;
    const used = new Set<number>(), lost: string[] = [];
    const expectedIn = (j: Raw, id: string) => j.steps.some((s: Raw) => (s.expect ?? []).some((x: unknown) => idOf(x) === id));
    const wanted = (id: string) => nj.steps.filter((s: Raw) => (s.expect ?? []).some((x: unknown) => idOf(x) === id)).length;
    for (const [i, ns] of (nj.steps as Raw[]).entries()) {
      const si = findStep(cj.steps, ns, used);
      if (si >= 0) used.add(si);
      const node = si >= 0 ? jDoc.getIn(['journeys', at, 'steps', si], true) : undefined;
      for (const x of ns.expect ?? []) {
        const id = ids.get(idOf(x));
        if (!id) continue;
        // One place is enough for an event sent once. A second one would ask for it twice.
        if (wanted(idOf(x)) === 1 && expectedIn(cj, id)) continue;
        if (si < 0) { lost.push(`${nameOf(id)} at "${stepLabel(ns as StepDef, i)}"`); continue; }
        const cs = cj.steps[si] as Raw;
        if ((cs.expect ?? []).some((y: unknown) => idOf(y) === id)) continue;
        const where = `"${stepLabel(cs as StepDef, si)}" of "${cj.name}"`;
        if ((cs.expect_none ?? []).includes(id)) { left(id, 'must not be sent there in your journeys', where); continue; }
        const bs = before?.steps.find((s: Raw) => (s.name ?? actionOf(s)) === (ns.name ?? actionOf(ns)));
        if (bs?.expect?.some((y: unknown) => ids.get(idOf(y)) === id || idOf(y) === id)) { left(id, 'was taken out there before', where); continue; }
        const list = isMap(node) ? (node as YAMLMap).get('expect', true) : undefined;
        const plain = isMap(node) && !node.anchor && (list === undefined || (isSeq(list) && !list.anchor) || (isScalar(list) && list.value === null));
        if (!isMap(node) || !plain) { // an anchor or alias (&name, *name): a change would reach other steps too
          left(id, 'the step is shared with others through a YAML alias', where);
          continue;
        }
        const entry = withId(x, id);
        if (isSeq(list)) list.add(jDoc.createNode(entry)); else node.set('expect', jDoc.createNode([entry]));
        grown++;
        more.set(id, (more.get(id) ?? new Set()).add(`${at}/${si}`));
      }
    }
    if (lost.length) notes.push(`"${cj.name}": some steps are not in your journey, so these are not checked there: ${lost.join(', ')}.`);
  }
  for (const [k, steps] of kept) {
    const [id, why] = k.split('\n');
    notes.push(`${nameOf(id)}: not added at ${steps[0]}${steps.length > 1 ? ` and ${steps.length - 1} more step${steps.length > 2 ? 's' : ''}` : ''} (${why}).`);
  }
  for (const [id, steps] of more) if (!newIds.has(id)) added.push(`${nameOf(id)}: checked at ${steps.size} more step${steps.size === 1 ? '' : 's'}`);

  if (!added.length) return { ...current, added, notes, changes: { journeys: [], plan: [] } };
  const out = { journeys: write(jDoc, current.journeys), plan: write(planDoc, current.plan) };
  parseJourneys(out.journeys, parsePlan(out.plan));
  const merged = open(out.journeys, 'merged journeys').toJS() as Raw;
  const expects = (list: Raw[]) => list.flatMap((j) => j.steps).reduce((n: number, x: Raw) => n + (x.expect?.length ?? 0), 0);
  if (!keeps(plan, open(out.plan, 'merged plan').toJS()) || !keeps(journeys, merged)
    || expects(merged.journeys.slice(0, journeys.journeys.length)) !== expects(journeys.journeys) + grown) {
    throw new Error('The files could not be merged without changing what is checked today. Nothing was written.');
  }
  return { ...out, added, notes, changes: { journeys: lineDiff(current.journeys, out.journeys), plan: lineDiff(current.plan, out.plan) } };
}

/** The same journey: by name, or, when it was renamed, by most of its steps on the same devices. */
function findJourney(list: Raw[], nj: Raw, taken: Set<number>): number {
  const free = (j: Raw, i: number) => !taken.has(i) && !!j;
  const byName = list.findIndex((j, i) => free(j, i) && j.name === nj.name);
  if (byName >= 0) return byName;
  const wanted = nj.steps.map(actionOf) as string[];
  return list.findIndex((j, i) => {
    if (!free(j, i) || JSON.stringify(j.devices ?? []) !== JSON.stringify(nj.devices ?? [])) return false;
    const has = new Set(j.steps.map(actionOf));
    return wanted.filter((a) => has.has(a)).length * 2 > wanted.length;
  });
}

/** The same step: by what it does, else by its name (the new audit may have picked another product). */
function findStep(steps: Raw[], ns: Raw, used: Set<number>): number {
  const find = (ok: (s: Raw) => boolean) => steps.findIndex((s, i) => !used.has(i) && ok(s));
  const exact = find((s) => actionOf(s) === actionOf(ns) && s.name === ns.name);
  if (exact >= 0) return exact;
  const named = ns.name ? find((s) => s.name === ns.name) : -1;
  return named >= 0 ? named : find((s) => actionOf(s) === actionOf(ns));
}
