/**
 * Static analysis of a GTM container: problems you can find without loading the site.
 * Every finding says what is wrong, why it matters and how to fix it, and points at the tags,
 * triggers or variables involved.
 */
import type { Plan } from '../config.js';
import { VENDOR_NAME } from '../vendors.js';
import { classify, GA4_ECOMMERCE_EVENTS, isPurchase, type TagInfo } from './classify.js';
import {
  BUILTIN_TRIGGERS, INTERNAL_VARIABLES, refsIn, strings, value,
  type Container, type RawCondition, type RawTrigger, type RawVariable,
} from './container.js';

export type GtmSeverity = 'error' | 'warning' | 'info';

export interface GtmRef {
  kind: 'tag' | 'trigger' | 'variable' | 'plan';
  id: string;
  name: string;
}

export interface GtmFinding {
  /** Stable across container versions: rule + names involved, never ids that change on re-import. */
  fingerprint: string;
  rule: string;
  severity: GtmSeverity;
  message: string;
  fix: string;
  refs: GtmRef[];
}

export interface GtmAnalysis {
  container: { publicId: string; name: string; versionId: string };
  tags: TagInfo[];
  /** Trigger id → name, built-in triggers included. */
  triggerNames: Record<string, string>;
  findings: GtmFinding[];
  stats: {
    tags: number; activeTags: number; pausedTags: number; triggers: number; variables: number;
    byVendor: Record<string, number>; usesConsentMode: boolean;
  };
}

export const GTM_RULE_LABELS: Record<string, string> = {
  undefined_variable: 'Undefined variable',
  missing_trigger: 'Trigger does not exist',
  missing_tag_reference: 'Referenced tag does not exist',
  never_fires: 'Tag can never fire',
  blocked_by_own_trigger: 'Blocked by its own trigger',
  sequence_cycle: 'Tag sequence loops',
  invalid_regex: 'Invalid regular expression',
  impossible_condition: 'Condition can never match',
  duplicate_tag: 'Same event sent twice',
  duplicate_base_code: 'Pixel loaded twice',
  conversion_on_every_page: 'Conversion on every page',
  conversion_reload_risk: 'Conversion re-sent on reload',
  missing_transaction_id: 'No transaction id',
  missing_event_id: 'No deduplication id',
  ecommerce_items_missing: 'Ecommerce event without items',
  value_without_currency: 'Value without currency',
  ga4_no_google_tag: 'No Google tag for this GA4 ID',
  google_tag_too_late: 'Google tag loads too late',
  legacy_universal_analytics: 'Universal Analytics (shut down)',
  consent_default_too_late: 'Consent defaults set too late',
  ad_tag_ignores_consent: 'Ad tag ignores consent',
  no_consent_mode: 'No Consent Mode setup',
  pii_to_ga4: 'Personal data sent to GA4',
  pii_to_vendor: 'Personal data sent to a vendor',
  pii_advanced_matching: 'Personal data in advanced matching',
  document_write: 'document.write without support',
  multiple_measurement_ids: 'Several GA4 measurement IDs',
  hardcoded_id: 'ID repeated instead of a variable',
  paused_tags: 'Paused tags',
  unused_triggers: 'Unused triggers',
  unused_variables: 'Unused variables',
  plan_event_not_in_container: 'Plan event has no tag',
  plan_param_not_mapped: 'Required parameter not mapped',
  event_name_not_in_plan: 'Trigger waits for an unknown event',
  tag_not_in_plan: 'Tag event not in plan',
};

// ---------- triggers ----------

interface TriggerInfo {
  id: string;
  name: string;
  type: string;
  conditions: RawCondition[];
  /** Custom Event trigger: the event name it waits for (EQUALS) or a regex (MATCH_REGEX). */
  eventName?: string;
  eventRegex?: string;
  builtin: boolean;
}

/** Order in which GTM processes page-level triggers; event triggers come after. */
const PHASE: Record<string, number> = { CONSENT_INIT: 0, INIT: 1, PAGEVIEW: 2, DOM_READY: 3, WINDOW_LOADED: 4 };
const PAGE_LOAD = new Set(['PAGEVIEW', 'DOM_READY', 'WINDOW_LOADED', 'INIT', 'CONSENT_INIT']);

const arg = (c: RawCondition, k: 'arg0' | 'arg1') => value(c.parameter, k) ?? '';
const negated = (c: RawCondition) => value(c.parameter, 'negate') === 'true';

function triggerInfo(t: RawTrigger): TriggerInfo {
  const conditions = [...(t.filter ?? []), ...(t.autoEventFilter ?? [])];
  const info: TriggerInfo = { id: t.triggerId, name: t.name, type: t.type, conditions, builtin: false };
  for (const c of t.customEventFilter ?? []) {
    if (arg(c, 'arg0').replace(/\s/g, '') !== '{{_event}}' || negated(c)) { conditions.push(c); continue; }
    if (c.type === 'EQUALS') info.eventName = arg(c, 'arg1');
    else if (c.type === 'MATCH_REGEX') info.eventRegex = arg(c, 'arg1');
    else conditions.push(c);
  }
  return info;
}

/** Edit distance, for "did you mean" hints on event names. */
function distance(a: string, b: string): number {
  const d = Array.from({ length: a.length + 1 }, (_, i) => [i, ...Array(b.length).fill(0)]);
  for (let j = 1; j <= b.length; j++) d[0][j] = j;
  for (let i = 1; i <= a.length; i++) {
    for (let j = 1; j <= b.length; j++) {
      d[i][j] = Math.min(d[i - 1][j] + 1, d[i][j - 1] + 1, d[i - 1][j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
    }
  }
  return d[a.length][b.length];
}

/** The closest candidate if it is plausibly a typo or a different naming style (addToCart vs add_to_cart). */
export function closest(name: string, candidates: Iterable<string>): string | undefined {
  const norm = (s: string) => s.toLowerCase().replace(/[\s_\-.]/g, '');
  let best: string | undefined;
  let bestD = Infinity;
  for (const c of candidates) {
    const d = norm(c) === norm(name) ? 0 : distance(name.toLowerCase(), c.toLowerCase());
    if (d < bestD) { bestD = d; best = c; }
  }
  return best !== undefined && bestD <= Math.max(2, Math.floor(name.length / 4)) ? best : undefined;
}

// ---------- personal data ----------

const PII_NAME = /(^|[^a-z])(e-?mail|phone|tel|telephone|mobile|first_?name|last_?name|full_?name|surname|address|street|zip|postcode|postal|birth|dob)([^a-z]|$)/i;
const HASHED = /hash|sha-?256|sha256|md5/i;

/** Variables whose value is likely personal data (by name, dataLayer key, DOM selector or URL query key). */
function piiVariables(vars: RawVariable[]): Set<string> {
  const out = new Set<string>();
  for (const v of vars) {
    if (HASHED.test(v.name)) continue;
    const p = v.parameter;
    const name = v.name.replace(/([a-z])([A-Z])/g, '$1_$2');
    const dlKey = v.type === 'v' ? value(p, 'name') ?? '' : '';
    const selector = v.type === 'd' ? `${value(p, 'elementId') ?? ''} ${value(p, 'elementSelector') ?? ''}` : '';
    const query = v.type === 'u' && value(p, 'component') === 'QUERY' ? value(p, 'queryKey') ?? '' : '';
    const code = v.type === 'jsm' ? value(p, 'javascript') ?? '' : '';
    if (
      PII_NAME.test(name) || PII_NAME.test(dlKey.replace(/\./g, ' ')) ||
      /type=["']?(email|tel)|#e-?mail|#phone/i.test(selector) || PII_NAME.test(query) ||
      (/input\[type=["']?email|\.email\b/i.test(code) && !HASHED.test(code))
    ) out.add(v.name);
  }
  return out;
}

// ---------- analysis ----------

export function analyzeContainer(c: Container, plan?: Plan): GtmAnalysis {
  const findings: GtmFinding[] = [];
  const add = (f: Omit<GtmFinding, 'fingerprint'>, key: string) =>
    findings.push({ fingerprint: `${f.rule}|${key}`, ...f });

  const tags = c.tags.map((t) => classify(t, c));
  const active = tags.filter((t) => !t.tag.paused);
  const tagRef = (t: TagInfo): GtmRef => ({ kind: 'tag', id: t.tag.tagId, name: t.tag.name });

  const triggers = new Map<string, TriggerInfo>(c.triggers.map((t) => [t.triggerId, triggerInfo(t)]));
  for (const [id, b] of Object.entries(BUILTIN_TRIGGERS)) {
    triggers.set(id, { id, name: b.name, type: b.type, conditions: [], builtin: true });
  }
  const trigRef = (t: TriggerInfo): GtmRef => ({ kind: 'trigger', id: t.id, name: t.name });
  const firing = (t: TagInfo) => (t.tag.firingTriggerId ?? []).map((id) => triggers.get(id)).filter((x): x is TriggerInfo => !!x);
  const varByName = new Map(c.variables.map((v) => [v.name, v]));
  /** Active tags that fire on a trigger, and a sentence naming them. */
  const silenced = (triggerId: string) => {
    const list = active.filter((t) => t.tag.firingTriggerId?.includes(triggerId));
    const text = list.length ? ` Affected: ${list.map((t) => `"${t.tag.name}"`).join(', ')}.` : '';
    return { refs: list.map(tagRef), text };
  };
  const varRef = (name: string): GtmRef => ({ kind: 'variable', id: varByName.get(name)?.variableId ?? '', name });

  // ---- integrity: references ----
  const usedVars = new Map<string, string[]>(); // variable name -> where it is used
  const use = (name: string, where: string) => usedVars.set(name, [...(usedVars.get(name) ?? []), where]);
  for (const t of c.tags) for (const [, s] of strings(t.parameter)) refsIn(s).forEach((n) => use(n, `tag "${t.name}"`));
  for (const tr of c.triggers) {
    const all = [...(tr.filter ?? []), ...(tr.customEventFilter ?? []), ...(tr.autoEventFilter ?? [])];
    for (const cond of all) for (const [, s] of strings(cond.parameter)) refsIn(s).forEach((n) => use(n, `trigger "${tr.name}"`));
    for (const [, s] of strings(tr.parameter)) refsIn(s).forEach((n) => use(n, `trigger "${tr.name}"`));
  }
  for (const v of c.variables) for (const [, s] of strings(v.parameter)) refsIn(s).forEach((n) => use(n, `variable "${v.name}"`));

  for (const [name, where] of usedVars) {
    if (varByName.has(name) || c.builtIns.has(name) || INTERNAL_VARIABLES.has(name)) continue;
    const places = [...new Set(where)];
    const hint = closest(name, [...varByName.keys(), ...c.builtIns]);
    add({
      rule: 'undefined_variable', severity: 'error',
      message: `{{${name}}} is used in ${places.slice(0, 3).join(', ')}${places.length > 3 ? ` and ${places.length - 3} more` : ''}, but no such variable exists${c.builtIns.size ? ' (or the built-in variable is not enabled)' : ''}. It resolves to undefined at runtime.${hint ? ` Did you mean {{${hint}}}?` : ''}`,
      fix: hint ? `Rename the reference to {{${hint}}}, or create the variable.` : 'Create the variable, enable the built-in variable, or remove the reference.',
      refs: [{ kind: 'variable', id: '', name }],
    }, name);
  }

  const tagNames = new Map(c.tags.map((t) => [t.name, t]));
  const usedAsSequence = new Set<string>();
  for (const t of tags) {
    for (const id of [...(t.tag.firingTriggerId ?? []), ...(t.tag.blockingTriggerId ?? [])]) {
      if (triggers.has(id)) continue;
      add({
        rule: 'missing_trigger', severity: 'error',
        message: `Tag "${t.tag.name}" refers to trigger id ${id}, which is not in the container.`,
        fix: 'Re-select the trigger in the tag, or re-import the missing trigger.',
        refs: [tagRef(t)],
      }, `${t.tag.name}|${id}`);
    }
    for (const s of [...(t.tag.setupTag ?? []), ...(t.tag.teardownTag ?? [])]) {
      usedAsSequence.add(s.tagName);
      if (!tagNames.has(s.tagName)) {
        add({
          rule: 'missing_tag_reference', severity: 'error',
          message: `Tag "${t.tag.name}" runs "${s.tagName}" in its tag sequence, but no tag has that name.`,
          fix: 'Pick the setup / cleanup tag again in Advanced Settings → Tag Sequencing.',
          refs: [tagRef(t)],
        }, `${t.tag.name}|seq|${s.tagName}`);
      }
    }
    if (t.configTagRef && !tagNames.has(t.configTagRef)) {
      add({
        rule: 'missing_tag_reference', severity: 'error',
        message: `GA4 event tag "${t.tag.name}" points to configuration tag "${t.configTagRef}", which does not exist. The event has no measurement ID.`,
        fix: 'Set the Measurement ID on the event tag directly (G-…), or point it to an existing Google tag.',
        refs: [tagRef(t)],
      }, `${t.tag.name}|config|${t.configTagRef}`);
    }
  }

  // Tag sequences that loop (A sets up B, B sets up A) never run.
  const seqEdges = new Map(c.tags.map((t) => [t.name, [...(t.setupTag ?? []), ...(t.teardownTag ?? [])].map((s) => s.tagName)]));
  const reported = new Set<string>();
  for (const start of seqEdges.keys()) {
    const stack: string[] = [];
    const visit = (n: string): string[] | null => {
      if (stack.includes(n)) return [...stack.slice(stack.indexOf(n)), n];
      stack.push(n);
      for (const next of seqEdges.get(n) ?? []) { const cycle = visit(next); if (cycle) return cycle; }
      stack.pop();
      return null;
    };
    const cycle = visit(start);
    if (cycle) {
      const key = [...new Set(cycle)].sort().join('|');
      if (reported.has(key)) continue;
      reported.add(key);
      add({
        rule: 'sequence_cycle', severity: 'error',
        message: `Tag sequencing loops: ${cycle.map((n) => `"${n}"`).join(' → ')}. GTM refuses to run tags in a loop.`,
        fix: 'Remove one of the setup / cleanup links so the sequence has an end.',
        refs: cycle.slice(0, -1).map((n) => ({ kind: 'tag' as const, id: tagNames.get(n)?.tagId ?? '', name: n })),
      }, key);
    }
  }

  // ---- tags that can never fire ----
  for (const t of active) {
    const fire = t.tag.firingTriggerId ?? [];
    if (!fire.length && !usedAsSequence.has(t.tag.name)) {
      add({
        rule: 'never_fires', severity: 'warning',
        message: `Tag "${t.tag.name}" has no firing trigger and is not used in any tag sequence, so it never runs.`,
        fix: 'Add a firing trigger, pause it, or delete it.',
        refs: [tagRef(t)],
      }, t.tag.name);
      continue;
    }
    const block = new Set(t.tag.blockingTriggerId ?? []);
    const self = fire.filter((id) => block.has(id));
    const allPagesBlock = block.has('2147479553') && firing(t).every((tr) => PAGE_LOAD.has(tr.type) && !tr.conditions.length);
    if ((self.length && self.length === fire.length) || allPagesBlock) {
      add({
        rule: 'blocked_by_own_trigger', severity: 'error',
        message: `Tag "${t.tag.name}" is blocked by ${allPagesBlock ? 'All Pages' : `the same trigger it fires on (${self.map((id) => `"${triggers.get(id)?.name}"`).join(', ')})`}, so it never fires.`,
        fix: 'Remove the exception, or use a narrower one.',
        refs: [tagRef(t), ...self.map((id) => trigRef(triggers.get(id)!))],
      }, t.tag.name);
    }
  }

  // ---- trigger conditions ----
  for (const tr of triggers.values()) {
    for (const cond of tr.conditions) {
      const a0 = arg(cond, 'arg0'), a1 = arg(cond, 'arg1');
      if (cond.type === 'MATCH_REGEX' || cond.type === 'MATCH_REGEX_IGNORE_CASE') {
        try { new RegExp(a1); } catch {
          add({
            rule: 'invalid_regex', severity: 'error',
            message: `Trigger "${tr.name}" uses an invalid regular expression: ${a1}. GTM treats it as never matching.${silenced(tr.id).text}`,
            fix: 'Fix the expression (test it in GTM preview or a regex tester).',
            refs: [trigRef(tr), ...silenced(tr.id).refs],
          }, `${tr.name}|${a1}`);
        }
      }
      // {{Page Path}} never contains the protocol or the host.
      if (/\{\{\s*Page Path\s*\}\}/.test(a0) && /^(https?:)?\/\//i.test(a1) && ['EQUALS', 'STARTS_WITH', 'CONTAINS'].includes(cond.type) && !negated(cond)) {
        add({
          rule: 'impossible_condition', severity: 'error',
          message: `Trigger "${tr.name}" checks {{Page Path}} ${cond.type.toLowerCase().replace('_', ' ')} "${a1}", but Page Path never includes "https://" or the domain, so the trigger never fires.${silenced(tr.id).text}`,
          fix: `Compare with the path only (e.g. "${a1.replace(/^(https?:)?\/\/[^/]+/i, '') || '/'}") or use {{Page URL}}.`,
          refs: [trigRef(tr), ...silenced(tr.id).refs],
        }, `${tr.name}|${a1}`);
      }
    }
    if (tr.eventName !== undefined && tr.eventName !== tr.eventName.trim()) {
      add({
        rule: 'impossible_condition', severity: 'error',
        message: `Custom Event trigger "${tr.name}" waits for "${tr.eventName}" with leading or trailing spaces; no dataLayer event has that name.${silenced(tr.id).text}`,
        fix: `Use "${tr.eventName.trim()}".`,
        refs: [trigRef(tr), ...silenced(tr.id).refs],
      }, `${tr.name}|space`);
    }
  }

  /** A tracking id with Constant variables resolved ({{GA4 ID}} -> G-ABC123). */
  const resolveId = (id: string) => {
    const refs = refsIn(id);
    if (refs.length === 1 && id.trim() === `{{${refs[0]}}}`) {
      const v = varByName.get(refs[0]);
      if (v?.type === 'c') return (value(v.parameter, 'value') ?? id).toUpperCase();
    }
    return id.toUpperCase();
  };

  // ---- duplicates ----
  // Same vendor, kind and event; ids must agree, but a tag whose id is unknown (Custom HTML relying
  // on an already-loaded gtag / pixel) is compatible with any id.
  const byEvent = new Map<string, TagInfo[]>();
  for (const t of active) {
    if (t.kind === 'config' || t.kind === 'linker' || t.kind === 'consent' || t.kind === 'unknown') continue;
    for (const e of t.events.length ? t.events : ['(remarketing)']) {
      const key = `${t.vendor}|${t.kind}|${e}`;
      byEvent.set(key, [...(byEvent.get(key) ?? []), t]);
    }
  }
  const groups = new Map<string, TagInfo[]>();
  for (const [key, list] of byEvent) {
    const known = new Set(list.flatMap((t) => t.trackingIds.map(resolveId)));
    if (known.size <= 1) { groups.set(key, list); continue; }
    for (const id of known) groups.set(`${key}|${id}`, list.filter((t) => !t.trackingIds.length || t.trackingIds.map(resolveId).includes(id)));
  }
  for (const [key, list] of groups) {
    if (list.length < 2) continue;
    const shared = list[0].tag.firingTriggerId?.filter((id) => list.slice(1).some((o) => o.tag.firingTriggerId?.includes(id))) ?? [];
    if (!shared.length) continue;
    const event = key.split('|')[2];
    add({
      rule: 'duplicate_tag', severity: 'error',
      message: `${list.length} tags send ${VENDOR_NAME[list[0].vendor as keyof typeof VENDOR_NAME] ?? list[0].vendor} "${event}" on the same trigger (${shared.map((id) => `"${triggers.get(id)?.name}"`).join(', ')}): ${list.map((t) => `"${t.tag.name}"`).join(', ')}. Every occurrence is counted${isPurchase(list[0]) ? ', so revenue and conversions are inflated' : ''}.`,
      fix: 'Keep one tag (often one is an old Custom HTML version of a newer template) and pause or delete the others.',
      refs: list.map(tagRef),
    }, list.map((t) => t.tag.name).sort().join('|'));
  }
  // Pixel base code loaded by two tags: PageView doubled and the pixel initialised twice.
  const bases = new Map<string, TagInfo[]>();
  for (const t of active.filter((x) => x.kind === 'config' && (x.vendor === 'meta' || x.vendor === 'tiktok' || x.vendor === 'ga4'))) {
    for (const raw of t.trackingIds) {
      const id = resolveId(raw);
      bases.set(`${t.vendor}|${id}`, [...(bases.get(`${t.vendor}|${id}`) ?? []), t]);
    }
  }
  for (const [key, list] of bases) {
    const onLoad = list.filter((t) => firing(t).some((tr) => PAGE_LOAD.has(tr.type)));
    if (onLoad.length < 2) continue;
    const [vendor, id] = key.split('|');
    add({
      rule: 'duplicate_base_code', severity: 'error',
      message: `${VENDOR_NAME[vendor as keyof typeof VENDOR_NAME]} ${id} is loaded by ${onLoad.length} tags on page load: ${onLoad.map((t) => `"${t.tag.name}"`).join(', ')}. Page views are counted twice${vendor === 'ga4' ? ' and sessions can split' : ''}.`,
      fix: 'Keep a single base / Google tag per ID.',
      refs: onLoad.map(tagRef),
    }, onLoad.map((t) => t.tag.name).sort().join('|'));
  }

  // ---- conversions ----
  for (const t of active.filter(isPurchase)) {
    const pageTriggers = firing(t).filter((tr) => PAGE_LOAD.has(tr.type));
    const everyPage = pageTriggers.filter((tr) => !tr.conditions.length);
    const label = `${VENDOR_NAME[t.vendor as keyof typeof VENDOR_NAME] ?? t.vendor} "${t.events[0] ?? t.tag.name}"`;
    const dedup = t.vendor === 'meta' || t.vendor === 'tiktok' ? t.hasEventId : t.params.has('transaction_id');
    if (everyPage.length) {
      add({
        rule: 'conversion_on_every_page', severity: 'error',
        message: `Conversion tag "${t.tag.name}" (${label}) fires on "${everyPage[0].name}", a page-load trigger without conditions, so every page view is reported as a conversion.`,
        fix: 'Fire it on a Custom Event pushed after the order is confirmed (e.g. event equals purchase).',
        refs: [tagRef(t), trigRef(everyPage[0])],
      }, t.tag.name);
    } else if (pageTriggers.length && !dedup) {
      add({
        rule: 'conversion_reload_risk', severity: 'warning',
        message: `Conversion tag "${t.tag.name}" (${label}) fires when the confirmation page loads ("${pageTriggers[0].name}"). Reloading or revisiting that page sends it again, and the tag has no ${t.vendor === 'meta' || t.vendor === 'tiktok' ? 'event id' : 'transaction id'} that would let the platform drop the repeat.`,
        fix: 'Fire on a purchase Custom Event that the site pushes once per order, and pass the order id.',
        refs: [tagRef(t), trigRef(pageTriggers[0])],
      }, t.tag.name);
    }
    if ((t.vendor === 'ga4' || t.vendor === 'gads') && t.paramsKnown && !t.params.has('transaction_id')) {
      add({
        rule: 'missing_transaction_id', severity: t.vendor === 'ga4' ? 'error' : 'warning',
        message: t.vendor === 'ga4'
          ? `GA4 purchase tag "${t.tag.name}" sends no transaction_id (no event parameter and ecommerce data is off). GA4 cannot deduplicate purchases and revenue reports by order are empty.`
          : `Google Ads conversion "${t.tag.name}" has no Transaction ID, so Google Ads cannot drop repeat conversions for the same order.`,
        fix: t.vendor === 'ga4' ? 'Turn on "Send Ecommerce data" (dataLayer) or add a transaction_id event parameter.' : 'Set Transaction ID to the order id variable (e.g. {{DLV - ecommerce.transaction_id}}).',
        refs: [tagRef(t)],
      }, t.tag.name);
    }
    if ((t.vendor === 'meta' || t.vendor === 'tiktok') && !t.hasEventId) {
      add({
        rule: 'missing_event_id', severity: 'warning',
        message: `${label} in "${t.tag.name}" is sent without an event id, so it cannot be deduplicated against the same event from the ${t.vendor === 'meta' ? 'Conversions API' : 'Events API'}.`,
        fix: `Pass the order id as ${t.vendor === 'meta' ? 'eventID' : 'event_id'} in the browser tag and the server event.`,
        refs: [tagRef(t)],
      }, t.tag.name);
    }
  }

  for (const t of active) {
    if (t.vendor === 'ga4' && t.kind === 'event' && t.paramsKnown) {
      const name = t.events[0] ?? '';
      if (GA4_ECOMMERCE_EVENTS.has(name) && !t.params.has('items')) {
        add({
          rule: 'ecommerce_items_missing', severity: 'warning',
          message: `GA4 tag "${t.tag.name}" sends "${name}" without items (ecommerce data off, no items parameter). Item reports stay empty for this event.`,
          fix: 'Turn on "Send Ecommerce data" with Data source: Data Layer.',
          refs: [tagRef(t)],
        }, t.tag.name);
      }
    }
    if ((t.vendor === 'ga4' || t.vendor === 'gads') && t.paramsKnown && t.params.has('value') && !t.params.has('currency')) {
      add({
        rule: 'value_without_currency', severity: 'warning',
        message: `"${t.tag.name}" sends a value without a currency. ${t.vendor === 'ga4' ? 'GA4 ignores revenue without currency.' : 'Google Ads assumes the account currency, which is wrong for other currencies.'}`,
        fix: 'Add currency (ISO 4217, e.g. USD).',
        refs: [tagRef(t)],
      }, t.tag.name);
    }
  }

  // ---- GA4 setup ----
  const literal = (id: string) => (/^G-[A-Z0-9]+$/i.test(id) ? id.toUpperCase() : null);
  const configs = active.filter((t) => t.vendor === 'ga4' && t.kind === 'config');
  const configIds = new Set(configs.flatMap((t) => t.trackingIds.map(resolveId).map((x) => literal(x) ?? x)));
  const phase = (t: TagInfo) => Math.min(...firing(t).map((tr) => PHASE[tr.type] ?? 5), 9);
  for (const t of active.filter((x) => x.vendor === 'ga4' && x.kind === 'event')) {
    for (const raw of t.trackingIds) {
      const id = literal(resolveId(raw)) ?? resolveId(raw);
      if (!configIds.has(id)) {
        add({
          rule: 'ga4_no_google_tag', severity: 'warning',
          message: `GA4 event tag "${t.tag.name}" sends to ${id}, but no active Google tag / GA4 configuration tag loads that ID. Without it, page_view, session data and consent settings for this property are missing.`,
          fix: `Add a Google tag with ID ${id} on Initialization - All Pages.`,
          refs: [tagRef(t)],
        }, `${t.tag.name}|${id}`);
      }
    }
  }
  for (const cfg of configs) {
    const cfgIds = cfg.trackingIds.map(resolveId);
    const events = active.filter((t) => t.vendor === 'ga4' && t.kind === 'event' && t.trackingIds.map(resolveId).some((x) => cfgIds.includes(x)));
    const early = events.filter((t) => phase(t) < phase(cfg));
    if (early.length) {
      const cfgTrigger = firing(cfg).sort((a, b) => (PHASE[a.type] ?? 5) - (PHASE[b.type] ?? 5))[0];
      add({
        rule: 'google_tag_too_late', severity: 'warning',
        message: `Google tag "${cfg.tag.name}" fires on "${cfgTrigger?.name}", after event tags that fire earlier on the page (${early.slice(0, 3).map((t) => `"${t.tag.name}"`).join(', ')}). Those events can go out before the tag is configured.`,
        fix: 'Fire the Google tag on Initialization - All Pages.',
        refs: [tagRef(cfg), ...early.slice(0, 3).map(tagRef)],
      }, cfg.tag.name);
    }
  }
  const literalIds = new Map<string, TagInfo[]>();
  for (const t of active.filter((x) => x.vendor === 'ga4')) {
    for (const raw of t.trackingIds) {
      const id = literal(raw);
      if (id) literalIds.set(id, [...(literalIds.get(id) ?? []), t]);
    }
  }
  const allGa4Ids = new Set([...configIds].map((x) => literal(x)).filter(Boolean));
  for (const id of literalIds.keys()) allGa4Ids.add(id);
  if (allGa4Ids.size > 1) {
    add({
      rule: 'multiple_measurement_ids', severity: 'info',
      message: `The container sends to ${allGa4Ids.size} GA4 properties: ${[...allGa4Ids].join(', ')}. Fine if intended (e.g. a roll-up property); a common cause of missing data when a test ID was left in.`,
      fix: 'Confirm every ID is a live property you own.',
      refs: [],
    }, [...allGa4Ids].sort().join(','));
  }
  for (const [id, list] of literalIds) {
    if (list.length < 3) continue;
    add({
      rule: 'hardcoded_id', severity: 'info',
      message: `${id} is typed by hand in ${list.length} tags. Changing property means editing every one, and one missed tag keeps sending to the old ID.`,
      fix: `Create a Constant variable (e.g. {{GA4 ID}}) and use it everywhere.`,
      refs: list.map(tagRef),
    }, id);
  }

  const ua = active.filter((t) => t.vendor === 'ua');
  if (ua.length) {
    add({
      rule: 'legacy_universal_analytics', severity: 'warning',
      message: `${ua.length} Universal Analytics tag(s) are still active (${ua.slice(0, 3).map((t) => `"${t.tag.name}"`).join(', ')}). Universal Analytics stopped processing data in July 2023 (360: July 2024); these tags load analytics.js for nothing.`,
      fix: 'Delete them once the GA4 equivalents are in place.',
      refs: ua.map(tagRef),
    }, 'ua');
  }

  // ---- consent ----
  const consentDefaults = active.filter((t) => t.setsConsentDefault);
  const consentRequired = active.some((t) => t.tag.consentSettings?.consentStatus === 'NEEDED');
  const usesConsentMode = consentDefaults.length > 0 || consentRequired;
  for (const t of consentDefaults) {
    const late = firing(t).filter((tr) => tr.type !== 'CONSENT_INIT');
    if (late.length) {
      add({
        rule: 'consent_default_too_late', severity: 'error',
        message: `"${t.tag.name}" sets the Consent Mode defaults on "${late[0].name}" instead of Consent Initialization. Google tags that fire before it run as if consent were granted.`,
        fix: 'Fire the consent default tag on Consent Initialization - All Pages.',
        refs: [tagRef(t), trigRef(late[0])],
      }, t.tag.name);
    }
  }
  const consentAware = (t: TagInfo) =>
    t.tag.consentSettings?.consentStatus === 'NEEDED' ||
    firing(t).some((tr) =>
      /consent|cookie|cmp|onetrust|cookiebot|usercentrics|didomi|iubenda/i.test(tr.name) ||
      /consent|cookie|cmp|onetrust|cookiebot|usercentrics|didomi|iubenda/i.test(tr.eventName ?? tr.eventRegex ?? '') ||
      tr.conditions.some((cond) => /consent|cookie|cmp|onetrust|cookiebot|usercentrics|didomi|iubenda/i.test(arg(cond, 'arg0'))));
  const adTags = active.filter((t) => (t.vendor === 'meta' || t.vendor === 'tiktok') && t.kind !== 'consent');
  if (usesConsentMode || plan?.consent.required) {
    for (const t of adTags.filter((x) => !consentAware(x))) {
      add({
        rule: 'ad_tag_ignores_consent', severity: 'error',
        message: `${VENDOR_NAME[t.vendor as keyof typeof VENDOR_NAME]} tag "${t.tag.name}" has no consent requirement (Consent Settings: not set) and no consent condition on its trigger, so it fires whatever the visitor chose. Unlike Google tags, it does not read Consent Mode.`,
        fix: 'In Advanced Settings → Consent Settings, require ad_storage (and ad_user_data), or fire it on a trigger that checks the consent state.',
        refs: [tagRef(t)],
      }, t.tag.name);
    }
  }
  if (!usesConsentMode && (adTags.length || active.some((t) => t.vendor === 'gads')) && plan?.consent.required) {
    add({
      rule: 'no_consent_mode', severity: 'warning',
      message: 'The plan requires consent, but the container sets no Consent Mode defaults and no tag requires consent. Google tags will run with consent granted.',
      fix: 'Add a consent default tag (CMP template or Consent Mode template) on Consent Initialization - All Pages.',
      refs: [],
    }, 'container');
  }

  // ---- personal data ----
  const pii = piiVariables(c.variables);
  for (const t of active) {
    if (t.vendor === 'ga4') {
      for (const [key, s] of strings(t.tag.parameter)) {
        for (const name of refsIn(s).filter((n) => pii.has(n))) {
          add({
            rule: 'pii_to_ga4', severity: 'error',
            message: `GA4 tag "${t.tag.name}" sends {{${name}}} (${key}), which looks like personal data. Google's terms forbid sending PII to GA4, and it is a GDPR issue.`,
            fix: 'Remove it, or send a non-identifying id (e.g. a hashed customer id) instead.',
            refs: [tagRef(t), varRef(name)],
          }, `${t.tag.name}|${name}`);
        }
      }
    } else if (t.code !== undefined || t.vendor === 'gads') {
      const text = t.code ?? strings(t.tag.parameter).map(([, s]) => s).join('\n');
      for (const name of new Set(refsIn(text).filter((n) => pii.has(n)))) {
        const at = text.indexOf(`{{${name}}}`);
        const before = text.slice(Math.max(0, at - 250), at);
        const matching = /fbq\(\s*['"]init['"]|ttq\.identify\(|enhanced_conversions|user_data|sha256|hash/i.test(before);
        add({
          rule: matching ? 'pii_advanced_matching' : 'pii_to_vendor',
          severity: matching ? 'info' : 'error',
          message: matching
            ? `"${t.tag.name}" passes {{${name}}} as advanced matching / user data. The vendor hashes it before sending; make sure your consent text covers it.`
            : `"${t.tag.name}" sends {{${name}}}, which looks like personal data, to ${t.vendor === 'other' ? 'a third party' : VENDOR_NAME[t.vendor as keyof typeof VENDOR_NAME]} as a plain value.`,
          fix: matching ? 'Only pass it after consent for ad personalisation.' : 'Remove it, or send it only through the vendor\'s hashed advanced-matching fields.',
          refs: [tagRef(t), varRef(name)],
        }, `${t.tag.name}|${name}`);
      }
    }
  }

  // ---- Custom HTML hygiene ----
  for (const t of active.filter((x) => x.source === 'html')) {
    if (/document\.write\s*\(/.test(t.code ?? '') && value(t.tag.parameter, 'supportDocumentWrite') !== 'true') {
      add({
        rule: 'document_write', severity: 'warning',
        message: `Custom HTML tag "${t.tag.name}" calls document.write but "Support document.write" is off. GTM loads tags asynchronously, so the call is ignored or blanks the page.`,
        fix: 'Rewrite the snippet without document.write, or tick "Support document.write".',
        refs: [tagRef(t)],
      }, t.tag.name);
    }
  }

  // ---- hygiene ----
  const paused = tags.filter((t) => t.tag.paused);
  if (paused.length) {
    add({
      rule: 'paused_tags', severity: 'info',
      message: `${paused.length} paused tag(s): ${paused.slice(0, 5).map((t) => `"${t.tag.name}"`).join(', ')}${paused.length > 5 ? '…' : ''}.`,
      fix: 'Delete tags that are no longer needed; paused tags make audits slower and are easy to re-enable by mistake.',
      refs: paused.map(tagRef),
    }, 'paused');
  }
  const usedTriggers = new Set(tags.flatMap((t) => [...(t.tag.firingTriggerId ?? []), ...(t.tag.blockingTriggerId ?? [])]));
  const unusedTriggers = c.triggers.filter((t) => !usedTriggers.has(t.triggerId) && t.type !== 'TRIGGER_GROUP');
  if (unusedTriggers.length) {
    add({
      rule: 'unused_triggers', severity: 'info',
      message: `${unusedTriggers.length} trigger(s) are not used by any tag: ${unusedTriggers.slice(0, 5).map((t) => `"${t.name}"`).join(', ')}${unusedTriggers.length > 5 ? '…' : ''}.`,
      fix: 'Delete them, or attach them to the tag they were meant for (an unused trigger next to a tag that "never fires" is a common mistake).',
      refs: unusedTriggers.map((t) => trigRef(triggers.get(t.triggerId)!)),
    }, 'triggers');
  }
  const unusedVars = c.variables.filter((v) => !usedVars.has(v.name));
  if (unusedVars.length) {
    add({
      rule: 'unused_variables', severity: 'info',
      message: `${unusedVars.length} variable(s) are not referenced anywhere: ${unusedVars.slice(0, 5).map((v) => `{{${v.name}}}`).join(', ')}${unusedVars.length > 5 ? '…' : ''}.`,
      fix: 'Delete them to keep the container readable.',
      refs: unusedVars.map((v) => varRef(v.name)),
    }, 'variables');
  }

  // ---- tracking plan ----
  if (plan) crossCheckPlan(plan, active, [...triggers.values()], add);

  const order: Record<GtmSeverity, number> = { error: 0, warning: 1, info: 2 };
  findings.sort((a, b) => order[a.severity] - order[b.severity] || a.rule.localeCompare(b.rule));

  const byVendor: Record<string, number> = {};
  for (const t of active) byVendor[t.vendor] = (byVendor[t.vendor] ?? 0) + 1;
  return {
    container: { publicId: c.publicId, name: c.name, versionId: c.versionId },
    tags,
    triggerNames: Object.fromEntries([...triggers.values()].map((t) => [t.id, t.name])),
    findings,
    stats: {
      tags: tags.length, activeTags: active.length, pausedTags: paused.length,
      triggers: c.triggers.length, variables: c.variables.length, byVendor, usesConsentMode,
    },
  };
}

function crossCheckPlan(
  plan: Plan,
  active: TagInfo[],
  triggers: TriggerInfo[],
  add: (f: Omit<GtmFinding, 'fingerprint'>, key: string) => void,
): void {
  const tagRef = (t: TagInfo): GtmRef => ({ kind: 'tag', id: t.tag.tagId, name: t.tag.name });
  const sends = (vendor: string, event: string) => active.filter((t) => t.vendor === vendor && t.events.includes(event));

  for (const e of plan.events) {
    if (e.destination === 'datalayer') continue;
    // GA4 page_view is sent by the Google tag itself; Meta / TikTok PageView by the base code.
    if (e.destination === 'ga4' && e.event === 'page_view' && active.some((t) => t.vendor === 'ga4' && t.kind === 'config')) continue;
    const tags = sends(e.destination, e.event);
    if (!tags.length) {
      const near = closest(e.event, active.filter((t) => t.vendor === e.destination).flatMap((t) => t.events));
      add({
        rule: 'plan_event_not_in_container', severity: 'warning',
        message: `Plan event "${e.id}" (${VENDOR_NAME[e.destination]} "${e.event}") is not sent by any active tag in this container.${near ? ` A tag sends "${near}"; is that a naming mismatch?` : ' It must be hard-coded on the site, or it is missing.'}`,
        fix: near ? `Rename the event to "${e.event}" (or fix the plan).` : 'Add a tag for it, or confirm the site sends it outside GTM.',
        refs: [{ kind: 'plan', id: e.id, name: e.id }],
      }, e.id);
      continue;
    }
    const required = Object.entries(e.params).filter(([, r]) => r.required).map(([k]) => k);
    if (e.items?.required) required.push('items');
    for (const t of tags.filter((x) => x.paramsKnown)) {
      const missing = required.filter((k) => !t.params.has(k) && !t.params.has(k.replace(/^ecommerce\./, '')));
      if (!missing.length) continue;
      add({
        rule: 'plan_param_not_mapped', severity: 'error',
        message: `Plan event "${e.id}" requires ${missing.map((m) => `"${m}"`).join(', ')}, but tag "${t.tag.name}" does not send ${missing.length > 1 ? 'them' : 'it'}.`,
        fix: e.destination === 'ga4' && missing.some((m) => ['items', 'value', 'currency', 'transaction_id'].includes(m))
          ? 'Turn on "Send Ecommerce data" or add the parameters to the tag.'
          : 'Add the parameter(s) to the tag.',
        refs: [tagRef(t), { kind: 'plan', id: e.id, name: e.id }],
      }, `${e.id}|${t.tag.name}`);
    }
  }

  // Custom Event triggers waiting for a dataLayer event the plan does not know: usually a naming mismatch.
  const dlEvents = plan.events.filter((e) => e.destination === 'datalayer').map((e) => e.event);
  if (dlEvents.length) {
    const used = new Set(active.flatMap((t) => t.tag.firingTriggerId ?? []));
    for (const tr of triggers.filter((x) => x.eventName && used.has(x.id))) {
      const name = tr.eventName!.trim();
      if (dlEvents.includes(name) || name.startsWith('gtm.')) continue;
      const near = closest(name, dlEvents);
      if (!near) continue; // a custom event the plan simply does not cover
      const affected = active.filter((t) => t.tag.firingTriggerId?.includes(tr.id));
      add({
        rule: 'event_name_not_in_plan', severity: 'error',
        message: `Trigger "${tr.name}" waits for the dataLayer event "${name}", but the plan says the site pushes "${near}", so it never fires. Affected: ${affected.map((t) => `"${t.tag.name}"`).join(', ')}.`,
        fix: `Change the trigger's event name to "${near}" (or align the site and the plan).`,
        refs: [{ kind: 'trigger', id: tr.id, name: tr.name }, ...affected.map(tagRef)],
      }, tr.name);
    }
  }

  if (plan.report_unplanned) {
    const planned = new Set(plan.events.map((e) => `${e.destination}|${e.event}`));
    const vendors = new Set(plan.events.map((e) => e.destination));
    for (const t of active.filter((x) => x.kind === 'event' || x.kind === 'conversion')) {
      if (!vendors.has(t.vendor as never)) continue;
      for (const ev of t.events.filter((x) => !planned.has(`${t.vendor}|${x}`))) {
        add({
          rule: 'tag_not_in_plan', severity: 'info',
          message: `Tag "${t.tag.name}" sends ${VENDOR_NAME[t.vendor as keyof typeof VENDOR_NAME]} "${ev}", which is not in the tracking plan.`,
          fix: 'Document it in the plan, or remove the tag.',
          refs: [tagRef(t)],
        }, `${t.tag.name}|${ev}`);
      }
    }
  }
}
