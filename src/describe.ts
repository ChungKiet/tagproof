/**
 * What a plan and its journeys require, in words that a person can read and agree to. Nothing here decides a scan: it
 * says what `scan` will do with the same files, with the same address and devices.
 */
import { stepLabel, valueChecks, type JourneyDef, type JourneyFile, type ParamRuleDef, type Plan, type PlanEventDef } from './config.js';
import { hideStep, hideUrl } from './hide.js';
import { maybeOrder } from './orders.js';
import { VENDOR_NAME } from './vendors.js';

export interface Requirement {
  /** Id in the plan. */
  id: string;
  tool: string;
  event: string;
  label: string;
  /** Only what is sent to this id counts; empty: any. */
  to: string;
  must: string[];
  /** Devices a visit checks it on. */
  on: string[];
  /** What the visitor has chosen about cookies when it is checked. */
  when: string[];
  gaps: string[];
  /** No visit expects it and no device requires it: what the site sends is held to the rules, a missing event is not reported. */
  optional: boolean;
}

export interface Description {
  site: string;
  devices: string[];
  requirements: Requirement[];
  cookies: string[];
  other: string[];
  visits: { name: string; devices: string[]; order: boolean; steps: { name: string; expects: string[] }[] }[];
}

const and = (xs: (string | number)[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs.at(-1)}`);
const DEVICES: Record<string, string> = { 'desktop-chrome': 'Desktop Chrome', 'desktop-safari': 'Desktop Safari', 'desktop-firefox': 'Desktop Firefox', iphone: 'iPhone', android: 'Android', ipad: 'iPad' };
const deviceName = (d: string) => DEVICES[d] ?? d;
const uniq = <T>(xs: T[]) => [...new Set(xs)];
const CHOICE = { granted: 'after cookies are accepted', denied: 'after cookies are refused', unknown: 'before cookies are answered' };

function rule(name: string, r: ParamRuleDef): string {
  const says = [
    r.enum ? r.enum.join(' or ') : r.type ? { string: 'a text', number: 'a number', boolean: 'true or false', array: 'a list', object: 'an object' }[r.type] : '',
    r.min !== undefined && r.max !== undefined ? `from ${r.min} to ${r.max}` : r.min !== undefined ? `${r.min} or more` : r.max !== undefined ? `${r.max} or less` : '',
    r.pattern === '^[A-Z]{3}$' ? 'three capital letters' : r.pattern ? `in the form ${r.pattern}` : '',
  ].filter(Boolean).join(', ');
  return `${name}${r.required ? '' : ', if it is sent'}${says ? `: ${says}` : ''}`;
}

export function describe(plan: Plan, file: JourneyFile, o: { baseUrl?: string; devices?: string[]; serverEvents?: boolean } = {}): Description {
  // As scan() chooses them: an order is placed once, on the journey's own first device.
  const devicesOf = (j: JourneyDef) => (j.places_order ? (j.devices?.length ? j.devices : file.devices).slice(0, 1) : o.devices?.length ? o.devices : j.devices ?? file.devices).map(deviceName);
  const name = (d: PlanEventDef) => `${VENDOR_NAME[d.destination]} ${d.event}`;
  const named = (id: string) => { const d = plan.events.find((e) => e.id === id); return d ? name(d) : id; };
  const strict = plan.consent.required;

  const requirements = plan.events.map((d): Requirement => {
    const on: string[] = [], when: string[] = [], gaps: string[] = [], must: string[] = [];
    let expected = !!d.required_on?.length;
    const once = new Set<boolean>(), never: string[] = [], compared: string[] = [];
    for (const j of file.journeys) {
      let choice: keyof typeof CHOICE = 'unknown';
      const guess = maybeOrder(j, plan), answered = j.steps.some((s) => s.consent);
      for (const [i, s] of j.steps.entries()) {
        if (s.consent) choice = s.consent;
        const at = `"${hideStep(stepLabel(s, i))}"`;
        for (const x of s.expect) {
          const e: { event: string; min: number; max?: number } = typeof x === 'string' ? { event: x, min: 1, max: 1 } : x;
          if (e.event !== d.id) continue;
          if (e.max === 0) { never.push(at); continue; }
          if (e.min === 0) continue;
          expected = true;
          if (guess) { gaps.push(`"${j.name}" is not run: it may place an order, and nobody has said whether it does`); continue; }
          on.push(...devicesOf(j));
          if (answered || strict) when.push(CHOICE[choice]);
          once.add(e.max === 1);
          if (e.min > 1 || (e.max ?? 1) > 1) must.push(`sent ${e.max === undefined ? `${e.min} times or more` : e.max === e.min ? `${e.min} times` : `${e.min} to ${e.max} times`} at ${at}`);
          if (j.places_order) gaps.push(`Only checked when a person starts a scan with a test order ("${j.name}")`);
        }
        if (s.expect_none.includes(d.id)) never.push(at);
        for (const c of valueChecks(s)) if (c.events.includes(d.id)) compared.push(`${c.param}: the same as shown on the page at ${at}`);
      }
    }
    must.unshift(
      ...Object.entries(d.params).sort(([, a], [, b]) => Number(b.required) - Number(a.required)).map(([k, r]) => rule(k, r)),
      ...(d.items ? [`${d.items.required ? `${d.items.min > 1 ? `${d.items.min} products or more` : 'the products'}` : 'the products, if they are sent'}${d.items.required_fields.length ? `, each with ${and(d.items.required_fields)}` : ''}`] : []),
    );
    if (d.require_event_id) must.push('an event id');
    if (d.server && !o.serverEvents) gaps.push('What the server sends is not checked: server events are off');
    else if (d.server) must.push(d.server === 'required' ? 'the same event from the server, with the same id' : 'the same id as the server, if the server sends it too');
    if (once.has(true)) must.push(once.has(false) ? 'sent once, where the visit says so' : 'sent once, not twice');
    if (d.unique_by) must.push(`each ${d.unique_by} only once`);
    must.push(...uniq(compared), ...(never.length ? [`not sent at ${and(uniq(never))}`] : []));
    for (const device of (d.required_on ?? []).map(deviceName)) if (!on.includes(device)) gaps.push(`Required on ${device}, but no visit there gets to it. Until one does, no scan can pass`);
    return {
      id: d.id, tool: VENDOR_NAME[d.destination], event: d.event, label: d.description?.trim() || name(d), to: d.tracking_id ?? '',
      must: uniq(must), on: uniq(on), when: uniq(when), gaps: uniq(gaps), optional: !expected,
    };
  });

  return {
    site: hideUrl(o.baseUrl || file.base_url),
    devices: uniq(file.journeys.flatMap(devicesOf)),
    requirements,
    cookies: !strict ? ['Tracking may start at once. Consent is not checked.'] : [
      plan.consent.allow_ga4_cookieless_pings
        ? 'Before the visitor accepts cookies, and after they refuse, only Google may send, and only signals that say storage is denied.'
        : 'No tracking tool may send anything before the visitor accepts cookies, or after they refuse.',
      ...(file.other_tools ? ['The same goes for other tools that are found, such as Hotjar or Clarity, and for tracking cookies.'] : []),
      ...(file.journeys.some((j) => j.steps.some((s) => s.consent === 'denied')) ? [] : ['No visit refuses cookies, so what happens then is not checked.']),
    ],
    other: [
      ...plan.consistency.map((c) => `${and(c.events.map(named))} must agree on ${and(c.fields)}.`),
      plan.report_unplanned ? `Events that are not in this list are reported${plan.ignore_events.length ? `, except ${and(plan.ignore_events)}` : ''}.` : 'Events that are not in this list are not reported.',
    ],
    visits: file.journeys.map((j) => ({
      name: j.name, devices: devicesOf(j), order: !!j.places_order,
      steps: j.steps.map((s, i) => ({
        name: hideStep(stepLabel(s, i)),
        expects: [...s.expect.map((x) => (typeof x === 'string' ? x : x.max === 0 ? `no ${x.event}` : x.event)), ...s.expect_none.map((e) => `no ${e}`)],
      })),
    })),
  };
}

export function describeText(d: Description): string {
  const out = [`${d.site} · ${and(d.devices)}`, ''];
  for (const r of d.requirements) {
    out.push(`${r.tool} ${r.event}${r.to ? ` (${r.to})` : ''}${r.label === `${r.tool} ${r.event}` ? '' : `: ${r.label}`}`);
    if (r.on.length) out.push(`  checked on ${and(r.on)}${r.when.length ? `, ${and(r.when)}` : ''}`);
    for (const m of r.must) out.push(`  - ${m}`);
    for (const g of r.gaps) out.push(`  ! ${g}`);
    if (r.optional) out.push('  ! No visit expects it: when it is missing, nothing is reported');
  }
  return [...out, '', 'Cookies', ...d.cookies.map((x) => `  ${x}`), '', 'Also', ...d.other.map((x) => `  ${x}`)].join('\n');
}
