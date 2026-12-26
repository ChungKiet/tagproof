/**
 * A tracking plan from requirements that a person chose, without YAML. The audit only lends its visits: which buttons
 * lead to the checkout. What it saw the site send is shown next to each choice and never becomes a requirement.
 */
import { stringify } from 'yaml';
import { z } from 'zod';
import { parseJourneys, parsePlan } from '../config.js';
import { hideStep } from '../hide.js';
import type { AuditReport, StepAction, VisitSummary } from './types.js';

const PurchaseStep = z.object({ do: z.enum(['press', 'link', 'type', 'choose', 'box', 'option']), name: z.string().trim().max(200), value: z.string().trim().max(300).default('') });

const Choices = z.object({
  site: z.string().default(''),
  /** The address as it was typed. Audits hide keys in it (`?preview=***`), and the visits need them. */
  address: z.string().default(''),
  approved_on: z.string().default(''),
  /** GA4 property that must receive the events; empty: any. */
  measurement_id: z.string().trim().default(''),
  actions: z.array(z.string()).default([]),
  /** Where every action has to be checked. Left out: on each device the audit used. */
  devices: z.array(z.enum(['computer', 'phone'])).nullish(),
  value: z.boolean().default(false),
  currency: z.string().trim().default(''),
  items: z.boolean().default(false),
  once: z.boolean().default(false),
  consent: z.enum(['', 'strict', 'cookieless', 'none']).default(''),
  purchase: z.object({ test: z.boolean().default(false), by: z.string().trim().max(120).default(''), steps: z.array(PurchaseStep).max(20).default([]) }).default({ test: false, by: '', steps: [] }),
});
export type PlanChoices = z.input<typeof Choices>;

const ACTIONS: { event: string; label: string; roles: string[] }[] = [
  { event: 'page_view', label: 'Opens a page', roles: ['home', 'product', 'cart', 'browse', 'contact'] },
  { event: 'view_item', label: 'Looks at a product', roles: ['product', 'option'] },
  // Some shops send it from the page the button leads to.
  { event: 'add_to_cart', label: 'Adds it to the cart', roles: ['add_to_cart', 'cart'] },
  { event: 'view_cart', label: 'Opens the cart', roles: ['cart'] },
  { event: 'begin_checkout', label: 'Starts the checkout', roles: ['checkout'] },
];
const LEFT_OUT = new Set(['call', 'chat', 'empty_form', 'test_lead', 'thanks']);
const DEVICES: Record<string, string> = { computer: 'desktop-chrome', phone: 'android' };

export interface PlanDraft {
  /** What the audit can tell about each action. For information only. */
  actions: { event: string; label: string; reached: boolean; seen: string }[];
  ga4Ids: string[];
  banner: { accept: boolean; reject: boolean };
  errors: { field: string; message: string }[];
  /** Null while something is missing or wrong. */
  result: null | {
    journeys: string;
    plan: string;
    requirements: { label: string; event: string; must: string[]; on: string[]; gaps: string[] }[];
    consent: string[];
    visits: { name: string; steps: { name: string; expects: string[] }[] }[];
    untested: string[];
    /** Requirements the visits do not reach, counted per device. Until they do, no scan can pass. */
    unreachable: number;
    ordersPerRun: number;
  };
}

type Step = VisitSummary['steps'][number];
const and = (xs: string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs.at(-1)}`);

/** Numbers that payment providers publish for tests. */
const TEST_CARDS = new Set(['4242424242424242', '4111111111111111', '4012888888881881', '4000056655665556', '4000000000000002', '4000000000003220', '4000002500003155', '4000002760003184', '5555555555554444', '5105105105105100', '5200828282828210', '2223003122003222', '378282246310005', '371449635398431', '6011111111111117', '6011000990139424', '3056930009020004', '36227206271667', '3566002020360505', '3530111333300000', '6200000000000005']);
/** A number that could be a real card. It would be stored on the server and charged by every run. */
function looksLikeCard(text: string): boolean {
  const n = text.replace(/[\s-]/g, '');
  if (!/^\d{13,19}$/.test(n) || TEST_CARDS.has(n)) return false;
  return [...n].reverse().reduce((sum, d, i) => { const x = Number(d) * (i % 2 ? 2 : 1); return sum + (x > 9 ? x - 9 : x); }, 0) % 10 === 0;
}

/** Finds a control by the words a visitor sees. "css=..." is taken as it is. */
function selector(role: string, name: string): string {
  if (name.startsWith('css=')) return name;
  const words = name.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&').replace(/\s+/g, '\\s+');
  return `role=${role}[name=/^\\s*${words}\\s*[*:]?\\s*$/i]`;
}
const ROLES = { press: 'button', link: 'link', type: 'textbox', choose: 'combobox', box: 'checkbox', option: 'radio' } as const;
function purchaseStep(s: z.output<typeof PurchaseStep>): Record<string, unknown> {
  const at = selector(ROLES[s.do], s.name);
  const name = { press: `Press "${s.name}"`, link: `Follow the link "${s.name}"`, type: `Fill in "${s.name}"`, choose: `Choose "${s.value}" in "${s.name}"`, box: `Tick "${s.name}"`, option: `Pick "${s.name}"` }[s.do];
  if (s.do === 'type') return { name, fill: { selector: at, value: s.value, pii: /@/.test(s.value) || /name|mail|phone|street|address/i.test(s.name) } };
  if (s.do === 'choose') return { name, select: { selector: at, value: s.value } };
  return { name, click: at };
}

export function draftPlan(report: AuditReport, input: PlanChoices): PlanDraft {
  const c = Choices.parse(input);
  const errors: PlanDraft['errors'] = [];
  const bad = (field: string, message: string) => { errors.push({ field, message }); };

  const accepting = report.visits.filter((v) => v.name === 'Accepts cookies' || v.name === 'Visits the site');
  const refusing = report.visits.find((v) => v.name === 'Refuses cookies');
  const usable = (v: VisitSummary) => v.steps.filter((s) => s.ok && !LEFT_OUT.has(s.role));
  const sent = (s: Step, event: string) => s.hits.filter((h) => h.destination === 'ga4' && h.event === event).length;
  // An action can end on a later step than it began: look where the event came, or else where it belongs.
  const stepsOf = (steps: Step[], a: (typeof ACTIONS)[number]): Step[] => {
    if (a.event === 'page_view') return steps.filter((s) => a.roles.includes(s.role) && s.action?.goto !== undefined);
    if (!steps.some((s) => s.role === a.roles[0])) return [];
    const at = steps.filter((s) => a.roles.includes(s.role));
    return [at.find((s) => sent(s, a.event)) ?? at[0]];
  };

  const actions = ACTIONS.map((a) => {
    const at = accepting.map((v) => ({ device: v.device, steps: stepsOf(usable(v), a) }));
    const reached = at.filter((x) => x.steps.length);
    const yes = reached.filter((x) => x.steps.some((s) => sent(s, a.event))), no = reached.filter((x) => !yes.includes(x));
    return {
      event: a.event, label: a.label, reached: reached.length > 0,
      seen: !reached.length ? 'The audit did not get this far.' : [yes.length ? `Sent on the ${and(yes.map((x) => x.device))}` : '', no.length ? `${yes.length ? 'not' : 'Not sent'} on the ${and(no.map((x) => x.device))}` : ''].filter(Boolean).join(', ') + '.',
    };
  });
  const banner = { accept: accepting.some((v) => v.steps.some((s) => s.role === 'accept' && s.ok)), reject: !!refusing?.steps.some((s) => s.role === 'reject') && !!refusing.steps.every((s) => s.ok) };
  const out: PlanDraft = { actions, ga4Ids: report.tools.find((t) => t.key === 'ga4')?.ids ?? [], banner, errors, result: null };

  if (!accepting.some((v) => usable(v).length) || accepting.some((v) => usable(v).some((s) => !s.action))) {
    bad('', 'This audit was made by an older version, which did not note the steps. Run the audit again first.');
    return out;
  }

  // ---------- the choices ----------
  if (c.measurement_id && !/^G-[A-Z0-9]{4,20}$/i.test(c.measurement_id)) bad('measurement_id', 'A measurement ID looks like G-ABC123DEF4. It is in GA4 under Admin, Data streams.');
  const unknown = c.actions.filter((x) => !ACTIONS.some((a) => a.event === x));
  if (unknown.length) bad('actions', `Unknown action: ${unknown.join(', ')}`);
  const chosen = ACTIONS.filter((a) => c.actions.includes(a.event));
  if (!chosen.length && !c.purchase.test) bad('actions', 'Choose at least one action that GA4 has to report.');
  if (c.currency && !/^[A-Z]{3}$/i.test(c.currency)) bad('currency', 'A currency has three letters, for example USD.');
  if (c.currency && !c.value) bad('currency', 'To require a currency, also tick "Value and currency".');
  if (!c.consent) bad('consent', 'Choose what may happen before a visitor accepts cookies.');
  if (c.devices && !c.devices.length) bad('devices', 'Choose where it has to be checked: on a computer, on a phone, or both.');
  const devices = c.devices?.length ? [...new Set(c.devices)] : [...new Set(accepting.map((v) => v.device))];
  const visits = accepting.filter((v) => devices.includes(v.device));
  if (!errors.some((e) => e.field === 'devices') && !visits.some((v) => usable(v).length)) bad('devices', `The audit has no visit on the ${devices.join(' or ')} that worked. Choose the other one, or run the audit again.`);
  const buyer = visits.find((v) => v.device === 'computer') ?? visits[0];
  if (c.purchase.test) {
    if (!c.purchase.by) bad('purchase_by', 'Write down who allowed the test orders. Without permission, choose not to test the purchase.');
    if (!buyer || !usable(buyer).some((s) => s.role === 'checkout')) bad('purchase_steps', 'The audit did not reach the checkout, so a test order cannot start there. Fix that first, or choose not to test the purchase.');
    else if (!c.purchase.steps.length) bad('purchase_steps', 'Describe the way from the checkout to the thank-you page, or choose not to test the purchase.');
    c.purchase.steps.forEach((s, i) => {
      if (!s.name) bad('purchase_steps', `Step ${i + 1}: write the words on the button or field.`);
      else if ((s.do === 'type' || s.do === 'choose') && !s.value) bad('purchase_steps', `Step ${i + 1}: write what to ${s.do === 'type' ? 'fill in' : 'choose'}.`);
      if (s.do === 'press' && c.purchase.steps.some((x, k) => k < i && x.do === 'press' && x.name.toLowerCase() === s.name.toLowerCase())) bad('purchase_steps', `Step ${i + 1}: "${s.name}" is pressed twice. That could place a second order.`);
      if (looksLikeCard(s.value)) bad('purchase_steps', `Step ${i + 1}: this could be a real card number. Use a test card of your payment provider.`);
    });
  }
  if (errors.length) return out;

  // ---------- the files ----------
  const id = (event: string) => `ga4.${event}`;
  const tracking = c.measurement_id ? { tracking_id: c.measurement_id.toUpperCase() } : {};
  const currency = { type: 'string', required: true, ...(c.currency ? { enum: [c.currency.toUpperCase()] } : { pattern: '^[A-Z]{3}$' }) };
  const events: Record<string, unknown>[] = chosen.map((a) => {
    const shop = a.event !== 'page_view';
    return {
      id: id(a.event), destination: 'ga4', event: a.event, ...tracking, description: a.label, required_on: devices.map((d) => DEVICES[d] ?? 'desktop-chrome'),
      ...(shop && c.value ? { params: { value: { type: 'number', required: true, min: 0 }, currency } } : {}),
      ...(shop && c.items ? { items: { required: true } } : {}),
    };
  });
  if (c.purchase.test) {
    events.push({
      id: id('purchase'), destination: 'ga4', event: 'purchase', ...tracking, description: `Test order, allowed by ${c.purchase.by}`, required_on: [DEVICES[buyer.device] ?? 'desktop-chrome'],
      params: { transaction_id: { type: 'string', required: true }, value: { type: 'number', required: true, min: 0 }, currency }, items: { required: true }, unique_by: 'transaction_id',
    });
  }

  const expectation = (event: string) => (c.once ? id(event) : { event: id(event), min: 1 });
  // A key that the audit hid in an address: the start page gets it back, elsewhere the page is opened without it.
  const typed = URL.canParse(c.address) ? new URL(c.address) : null, start = typed && typed.pathname + typed.search;
  const page = (goto: string) => (start && hideStep(start) === goto ? start : goto.replace(/[?&][^?&#=]*=\*\*\*(?=[&#]|$)/g, '').replace(/^([^?&]*)&/, '$1?'));
  const action = (a: StepAction) => Object.fromEntries(Object.entries(a).filter(([, v]) => v !== undefined).map(([k, v]) => [k, k === 'goto' ? page(v as string) : v]));
  const gaps = new Map<string, string[]>(), on = new Map<string, string[]>();
  const add = (m: Map<string, string[]>, k: string, v: string) => m.set(k, [...(m.get(k) ?? []), v]);
  const journeys: Record<string, unknown>[] = [];

  for (const device of devices) {
    const v = visits.find((x) => x.device === device), steps = v ? usable(v) : [];
    if (!v || !steps.length) {
      for (const a of chosen) add(gaps, a.event, `Not checked on the ${device}: the audit has no visit there that worked.`);
      continue;
    }
    // Until the visitor has answered, a tag that waits for consent sends nothing, and that is right.
    const answer = c.consent === 'none' ? -1 : steps.findIndex((s) => s.role === 'accept');
    const expected = new Map<Step, string[]>();
    for (const a of chosen) {
      const at = stepsOf(steps, a).filter((s) => steps.indexOf(s) > answer);
      if (at.length) add(on, a.event, v.device);
      else add(gaps, a.event, `Not checked on the ${v.device}: ${v.stopped ? v.stopped.replace(/^./, (x) => x.toLowerCase()) : 'the audit found no such step there'}.`);
      for (const s of at) expected.set(s, [...(expected.get(s) ?? []), a.event]);
    }
    journeys.push({
      name: `Customer on a ${v.device}`, devices: [DEVICES[v.device] ?? 'desktop-chrome'], places_order: false,
      steps: steps.map((s) => ({ name: s.name, ...action(s.action!), ...(expected.has(s) ? { expect: expected.get(s)!.map(expectation) } : {}) })),
    });
  }
  if (c.consent !== 'none' && banner.reject) {
    journeys.push({ name: 'Visitor refuses cookies', devices: ['desktop-chrome'], places_order: false, steps: usable(refusing!).map((s) => ({ name: s.name, ...action(s.action!) })) });
  }
  if (c.purchase.test) {
    const typed: Record<string, unknown>[] = c.purchase.steps.map(purchaseStep);
    typed[typed.length - 1].expect = [id('purchase')];
    journeys.push({
      name: 'Test order', devices: [DEVICES[buyer.device] ?? 'desktop-chrome'], places_order: true,
      steps: [...usable(buyer).map((s) => ({ name: s.name, ...action(s.action!) })), ...typed, { name: 'Reload the thank-you page', reload: true, expect_none: [id('purchase')] }],
    });
  }

  const site = c.site || new URL(report.origin).hostname;
  const plan = stringify({
    name: `${site} requirements`,
    description: `Requirements chosen and approved by a person${c.approved_on ? ` on ${c.approved_on}` : ''}. What the audit saw was not taken over as a requirement.${c.purchase.test ? ` Test orders were allowed by ${c.purchase.by}.` : ''}`,
    consent: { required: c.consent !== 'none', allow_ga4_cookieless_pings: c.consent !== 'strict' },
    report_unplanned: false,
    events,
  }, { lineWidth: 0 });
  const files = stringify({ base_url: report.origin, settle_ms: 5500, vendor_scripts: 'load', click_through_overlays: true, other_tools: c.consent !== 'none', journeys }, { lineWidth: 0 });
  parseJourneys(files, parsePlan(plan)); // both must load again exactly as written

  // ---------- the same in words ----------
  const extra = (event: string) => [
    ...(event !== 'page_view' && c.value ? [`the value and the currency${c.currency ? ` ${c.currency.toUpperCase()}` : ''}`] : []),
    ...(event !== 'page_view' && c.items ? ['the products'] : []), ...(c.once ? ['sent once, not twice'] : []),
  ];
  const untested = [
    ...(c.purchase.test ? [] : ['The purchase. No order is placed.']),
    'Whether GA4 counted what was sent. Compare the orders with GA4 for that.',
    ...accepting.filter((v) => !devices.includes(v.device)).map((v) => `Anything on the ${v.device}: you left it out.`),
    ...ACTIONS.filter((a) => !chosen.includes(a)).map((a) => `${a.label} (${a.event}): not required, so a missing event is not reported.`),
    ...(c.consent !== 'none' && !banner.reject ? ['Refusing cookies: the audit found no working refuse button.'] : []),
  ];
  out.result = {
    journeys: files, plan, untested, unreachable: [...gaps.values()].flat().length, ordersPerRun: c.purchase.test ? 1 : 0,
    requirements: [
      ...chosen.map((a) => ({ label: a.label, event: a.event, must: extra(a.event), on: on.get(a.event) ?? [], gaps: gaps.get(a.event) ?? [] })),
      ...(c.purchase.test ? [{ label: 'Places an order', event: 'purchase', must: ['the order number', `the value and the currency${c.currency ? ` ${c.currency.toUpperCase()}` : ''}`, 'the products', 'sent once, also after a reload'], on: [buyer.device], gaps: [] }] : []),
    ],
    consent: c.consent === 'none' ? ['Tracking may start at once. Consent is not checked.'] : [
      c.consent === 'strict' ? 'No tracking tool may send anything before the visitor accepts cookies, or after they refuse.' : 'Before the visitor accepts cookies, and after they refuse, only Google may send, and only signals that say storage is denied.',
      ...(banner.accept ? [] : ['The audit found no cookie banner to accept. Until there is one, everything the site sends breaks this rule.']),
    ],
    visits: (journeys as { name: string; steps: { name: string; expect?: (string | { event: string })[]; expect_none?: string[] }[] }[]).map((j) => ({
      name: j.name,
      steps: j.steps.map((s) => ({ name: s.name, expects: [...(s.expect ?? []).map((e) => (typeof e === 'string' ? e : e.event).replace('ga4.', '')), ...(s.expect_none ?? []).map((e) => `no ${e.replace('ga4.', '')}`)] })),
    })),
  };
  return out;
}
