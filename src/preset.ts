/**
 * A tracking plan and journeys of one shop as the start for another. What belongs to the first shop alone stays behind:
 * its address, its analytics and ad accounts, everything that is typed into its forms, the permission to order there, and
 * comments and notes, where people write down passwords. The result says what was left out and what a person has to look at.
 */
import { parse as parseYaml, stringify } from 'yaml';
import { parseJourneys, parsePlan, type JourneyFile, type Plan } from './config.js';
import { hide } from './hide.js';

export interface Preset {
  journeys: string;
  plan: string;
  /** What was not copied, in words. */
  left_out: string[];
  /** What was copied and may not fit the other shop. */
  look_at: string[];
  /** The rules as the answers of the requirements form. */
  choices: { actions: string[]; devices: string[]; value: boolean; currency: string; items: boolean; once: boolean; consent: '' | 'strict' | 'cookieless' | 'none' };
}

/** Stands where the first shop had something of its own. No form takes it for an answer. */
export const FILL_IN = 'CHANGE-ME';
const NEW_SITE = 'https://change-me.example';

type Raw = Record<string, unknown>;
const isMap = (x: unknown): x is Raw => typeof x === 'object' && x !== null && !Array.isArray(x);

/** The parts of a file that TagProof reads, as they were written: no comments, no fields of somebody's own. */
function known(raw: unknown, read: unknown): unknown {
  if (Array.isArray(raw) && Array.isArray(read)) return raw.map((x, i) => known(x, read[i]));
  if (isMap(raw) && isMap(read)) return Object.fromEntries(Object.entries(raw).filter(([k]) => read[k] !== undefined).map(([k, v]) => [k, known(v, read[k])]));
  return raw;
}

const some = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

export function presetOf(files: { journeys: string; plan: string }, site?: string): Preset {
  const read = { plan: parsePlan(files.plan), journeys: null as unknown as JourneyFile };
  read.journeys = parseJourneys(files.journeys, read.plan);
  const plan = known(parseYaml(files.plan), read.plan) as Raw & { events: Raw[]; consistency?: { events: string[] }[] };
  const file = known(parseYaml(files.journeys), read.journeys) as Raw & { journeys: (Raw & { steps: Raw[] })[] };
  const left: string[] = [], look: string[] = [];
  const old = new URL(read.journeys.base_url), base = site ? new URL(site) : new URL(NEW_SITE);

  // ---------- the plan ----------
  plan.name = `${base.hostname.replace(/^www\./, '')} requirements`;
  delete plan.description;
  const ids = new Set(plan.events.filter((e) => e.tracking_id).map((e) => String(e.tracking_id)));
  if (ids.size) left.push(`The accounts that receive the events (${[...ids].join(', ')}). Any account is accepted until you name the new one.`);
  for (const e of plan.events) { delete e.tracking_id; delete e.description; }
  // What a Google Ads conversion is called belongs to one ad account.
  const ads = new Set(plan.events.filter((e) => e.destination === 'gads').map((e) => String(e.id)));
  if (ads.size) {
    left.push(`${some(ads.size, 'Google Ads conversion', 'Google Ads conversions')}: the label belongs to the ad account of the other shop.`);
    plan.events = plan.events.filter((e) => !ads.has(String(e.id)));
    if (!plan.events.length) {
      plan.events = [{ id: 'ga4.page_view', destination: 'ga4', event: 'page_view' }];
      look.push('No event is left in the plan. One that asks for a page view stands in its place.');
    }
    if (plan.consistency) plan.consistency = plan.consistency.map((c) => ({ ...c, events: c.events.filter((x) => !ads.has(x)) })).filter((c) => c.events.length > 1);
  }

  // ---------- the journeys ----------
  file.base_url = base.origin;
  left.push(`The address ${old.host}.`);
  const orders = file.journeys.filter((j) => j.places_order === true);
  if (orders.length) {
    left.push(`${some(orders.length, 'journey that places a test order', 'journeys that place test orders')}. Permission to order counts for one shop.`);
    file.journeys = file.journeys.filter((j) => !orders.includes(j));
  }
  let typed = 0, asked = 0;
  const pages = new Set<string>(), elsewhere = new Set<string>();
  for (const j of file.journeys) {
    if (j.places_order === false) { delete j.places_order; asked++; }
    for (const step of j.steps) {
      if (isMap(step.fill)) { step.fill = { ...step.fill, value: FILL_IN }; typed++; }
      if (typeof step.goto === 'string') {
        const at = new URL(step.goto, old);
        if (at.origin !== old.origin) elsewhere.add(at.host);
        else if (at.pathname !== '/') pages.add(at.pathname);
        if (at.search || at.hash.includes('=')) left.push(`What followed the address ${at.pathname} (${[...at.searchParams.keys()].join(', ') || 'a fragment'}).`);
        step.goto = at.origin === old.origin ? at.pathname : at.origin + at.pathname;
      }
      if (Array.isArray(step.expect)) step.expect = step.expect.filter((x) => !ads.has(isMap(x) ? String(x.event) : String(x)));
      if (Array.isArray(step.expect_none)) step.expect_none = step.expect_none.filter((x) => !ads.has(String(x)));
      const checks = step.expect_value === undefined ? [] : ([step.expect_value].flat() as { events: string[] }[]).map((c) => ({ ...c, events: c.events.filter((x) => !ads.has(x)) })).filter((c) => c.events.length);
      if (checks.length) step.expect_value = checks; else delete step.expect_value;
    }
  }
  if (typed) left.push(`What is typed into ${some(typed, 'field', 'fields')}. It could be a password or somebody's data. ${FILL_IN} stands there now.`);
  if (pages.size) look.push(`These pages may not exist on the other shop: ${[...pages].join(', ')}.`);
  if (elsewhere.size) look.push(`Steps that open another site: ${[...elsewhere].join(', ')}.`);
  if (asked) look.push('That a journey places no order was confirmed for the other shop. A journey that looks like buying is not run until you say so here too.');
  if (file.journeys.some((j) => j.steps.some((s) => s.click !== undefined || s.select !== undefined || s.fill !== undefined))) look.push('Buttons and fields are found the way the other theme names them. The first scan says which ones it does not find.');
  const money = read.plan.events.flatMap((e) => (e.params.currency?.enum ?? []).map(String));
  if (money.length) look.push(`The currency has to be ${[...new Set(money)].join(' or ')}.`);
  if (!file.journeys.length) {
    file.journeys = [{ name: 'Home page', steps: [{ name: 'Open the home page', goto: '/' }] }];
    look.push('No journey is left. One that opens the home page stands in its place.');
  }

  // Whatever still looks like a key or an address of a person: in a name, a selector or a rule.
  const clean = (value: unknown): unknown => {
    if (typeof value === 'string') { const safe = hide(value); if (safe !== value) hidden++; return safe; }
    if (Array.isArray(value)) return value.map(clean);
    return isMap(value) ? Object.fromEntries(Object.entries(value).map(([k, v]) => [k, clean(v)])) : value;
  };
  let hidden = 0;
  const out = { journeys: stringify(clean(file), { lineWidth: 0 }), plan: stringify(clean(plan), { lineWidth: 0 }) };
  if (hidden) left.push(`${some(hidden, 'text that looks', 'texts that look')} like a key or a person's data.`);
  if (/^\s*#|\s#\s/m.test(files.plan + '\n' + files.journeys)) left.push('Comments in the files.');
  parseJourneys(out.journeys, parsePlan(out.plan)); // both must load
  return { ...out, left_out: [...new Set(left)], look_at: look, choices: choicesOf(read.plan, read.journeys) };
}

/** What the plan demands of GA4, as the answers somebody would give in the requirements form. A rule counts only if every shop event has it. */
function choicesOf(plan: Plan, file: JourneyFile): Preset['choices'] {
  const form = ['page_view', 'view_item', 'add_to_cart', 'view_cart', 'begin_checkout'];
  const events = plan.events.filter((e) => e.destination === 'ga4' && form.includes(e.event)), shop = events.filter((e) => e.event !== 'page_view');
  const on = new Set(events.flatMap((e) => e.required_on ?? [])), all = (test: (e: Plan['events'][number]) => boolean) => shop.length > 0 && shop.every(test);
  // An event that is only named has to come exactly once.
  const mine = new Set(events.map((e) => e.id)), awaited = file.journeys.flatMap((j) => j.steps.flatMap((s) => s.expect)).filter((x) => mine.has(typeof x === 'string' ? x : x.event));
  const money = new Set(shop.flatMap((e) => (e.params.currency?.enum ?? []).map(String)));
  return {
    actions: form.filter((x) => events.some((e) => e.event === x)),
    devices: on.size ? [...(on.has('desktop-chrome') || [...on].some((d) => /desktop/.test(d)) ? ['computer'] : []), ...([...on].some((d) => !/desktop/.test(d)) ? ['phone'] : [])] : ['computer', 'phone'],
    value: all((e) => !!e.params.value?.required && !!e.params.currency?.required), currency: money.size === 1 ? [...money][0] : '',
    items: all((e) => !!e.items?.required), once: awaited.length > 0 && awaited.every((x) => typeof x === 'string' || x.max === 1),
    consent: plan.consent.required ? (plan.consent.allow_ga4_cookieless_pings ? 'cookieless' : 'strict') : 'none',
  };
}
