/**
 * Offline GTM runtime model: given the dataLayer pushes of a page visit, predict which tags fire
 * on each event, and say why the others don't.
 *
 * Logic is three-valued. A condition that depends on something the page knows but a recording
 * does not (DOM elements, custom JavaScript, cookies, click targets) evaluates to "unknown" instead
 * of guessing; a tag that "may fire" is never reported as broken.
 */
import { classify, type TagInfo } from './classify.js';
import { BUILTIN_TRIGGERS, refsIn, value, mapList, type Container, type RawCondition, type RawVariable } from './container.js';
import { DataModel, type Json } from './datamodel.js';
import { arg, EVENT_OF_TYPE, ignoreCase, negated, triggerInfo, type TriggerInfo } from './triggers.js';

export const UNKNOWN: unique symbol = Symbol('unknown');
export type Value = Json | undefined | typeof UNKNOWN;
export type Tri = true | false | 'unknown';

export type ConsentType = 'ad_storage' | 'analytics_storage' | 'ad_user_data' | 'ad_personalization' | string;

export interface EventContext {
  event: string;
  model: DataModel;
  url: string;
  referrer?: string;
  consent: Map<ConsentType, 'granted' | 'denied'>;
}

export interface ConditionResult { text: string; actual: string; result: Tri }

export interface TriggerResult {
  trigger: TriggerInfo;
  result: Tri;
  /** One sentence: why it matched, did not match, or may match. */
  why: string;
  conditions: ConditionResult[];
}

export interface TagDecision {
  tag: TagInfo;
  fires: Tri;
  reason: string;
  firing: TriggerResult[];
  blocking: TriggerResult[];
  /** Consent types the tag requires that were not granted at the time. */
  consentMissing: string[];
}

export interface SimulatedEvent {
  index: number;
  event: string;
  url: string;
  stepIndex: number;
  decisions: TagDecision[];
  /** Consent Mode state when the event was processed (empty: no default or update yet). */
  consent: Record<string, 'granted' | 'denied'>;
}

const and = (vals: Tri[]): Tri => (vals.includes(false) ? false : vals.includes('unknown') ? 'unknown' : true);
const or = (vals: Tri[]): Tri => (vals.includes(true) ? true : vals.includes('unknown') ? 'unknown' : false);
const not = (v: Tri): Tri => (v === 'unknown' ? v : !v);

/** How GTM turns a value into the string a condition compares. */
export function asText(v: Value): string {
  if (v === UNKNOWN) return '(unknown)';
  if (v === undefined) return 'undefined';
  if (v === null) return 'null';
  if (typeof v === 'object') return Array.isArray(v) ? v.map((x) => asText(x)).join(',') : '[object Object]';
  return String(v);
}

const show = (v: Value) => (v === UNKNOWN ? 'unknown here' : typeof v === 'string' ? `"${v}"` : asText(v));

// ---------- variables ----------

/** Built-in variables this model can compute from a recording; all others are unknown. */
function builtin(name: string, ctx: EventContext, c: Container): Value {
  let url: URL | undefined;
  try { url = new URL(ctx.url); } catch { /* not a URL */ }
  switch (name) {
    case 'Event': case '_event': return ctx.event;
    case 'Page URL': return url ? url.href : UNKNOWN;
    case 'Page Hostname': return url ? url.hostname : UNKNOWN;
    case 'Page Path': return url ? url.pathname : UNKNOWN;
    case 'Referrer': return ctx.referrer ?? UNKNOWN;
    case 'Container ID': return c.publicId;
    case 'Container Version': return c.versionId;
    default: return UNKNOWN;
  }
}

export class Resolver {
  private byName: Map<string, RawVariable>;

  constructor(private c: Container) {
    this.byName = new Map(c.variables.map((v) => [v.name, v]));
  }

  /** Value of {{name}}. */
  variable(name: string, ctx: EventContext, depth = 0): Value {
    if (depth > 10) return UNKNOWN; // reference loop
    const v = this.byName.get(name);
    if (!v) return builtin(name, ctx, this.c);
    const p = v.parameter;
    switch (v.type) {
      case 'c': return this.text(value(p, 'value') ?? '', ctx, depth + 1);
      case 'v': {
        const path = this.text(value(p, 'name') ?? '', ctx, depth + 1);
        if (path === UNKNOWN) return UNKNOWN;
        const got = ctx.model.get(asText(path));
        if (got === undefined && value(p, 'setDefaultValue') === 'true') return this.text(value(p, 'defaultValue') ?? '', ctx, depth + 1);
        return got;
      }
      case 'e': return ctx.event;
      case 'u': return this.url(p, ctx);
      case 'f': return ctx.referrer ?? UNKNOWN;
      case 'smm': return this.lookup(v, ctx, depth, false);
      case 'remm': return this.lookup(v, ctx, depth, true);
      default: return UNKNOWN; // custom JS, JS variable, DOM element, cookie, auto-event...
    }
  }

  private url(p: RawVariable['parameter'], ctx: EventContext): Value {
    let u: URL;
    try { u = new URL(ctx.url); } catch { return UNKNOWN; }
    switch (value(p, 'component') ?? 'URL') {
      case 'URL': return u.href;
      case 'PROTOCOL': return u.protocol.replace(':', '');
      case 'HOST': return u.hostname;
      case 'PORT': return u.port || (u.protocol === 'https:' ? '443' : '80');
      case 'PATH': return u.pathname;
      case 'QUERY': {
        const key = value(p, 'queryKey');
        return key ? u.searchParams.get(key) ?? undefined : u.search.replace(/^\?/, '');
      }
      case 'FRAGMENT': return u.hash.replace(/^#/, '');
      default: return UNKNOWN;
    }
  }

  private lookup(v: RawVariable, ctx: EventContext, depth: number, regex: boolean): Value {
    const p = v.parameter;
    const input = this.text(value(p, 'input') ?? '', ctx, depth + 1);
    if (input === UNKNOWN) return UNKNOWN;
    const text = asText(input);
    const flags = value(p, 'ignoreCase') === 'true' ? 'i' : '';
    for (const row of mapList(p, 'map')) {
      const key = row.key ?? '';
      let hit = false;
      if (regex) {
        try {
          const re = new RegExp(value(p, 'fullMatch') === 'true' ? `^(?:${key})$` : key, flags);
          hit = re.test(text);
        } catch { hit = false; }
      } else hit = key === text;
      if (hit) return this.text(row.value ?? '', ctx, depth + 1);
    }
    return value(p, 'setDefaultValue') === 'true' ? this.text(value(p, 'defaultValue') ?? '', ctx, depth + 1) : undefined;
  }

  /** A parameter string with {{references}}: a lone reference keeps its type, a mix becomes text. */
  text(s: string, ctx: EventContext, depth = 0): Value {
    const refs = refsIn(s);
    if (!refs.length) return s;
    if (refs.length === 1 && s.trim() === `{{${refs[0]}}}`) return this.variable(refs[0], ctx, depth);
    let out = s;
    for (const r of refs) {
      const v = this.variable(r, ctx, depth);
      if (v === UNKNOWN) return UNKNOWN;
      out = out.replace(`{{${r}}}`, asText(v));
    }
    return out;
  }
}

// ---------- conditions and triggers ----------

const OPS: Record<string, string> = {
  EQUALS: 'equals', CONTAINS: 'contains', STARTS_WITH: 'starts with', ENDS_WITH: 'ends with',
  MATCH_REGEX: 'matches regex', MATCH_REGEX_IGNORE_CASE: 'matches regex (ignore case)',
  LESS: '<', LESS_OR_EQUALS: '<=', GREATER: '>', GREATER_OR_EQUALS: '>=', CSS_SELECTOR: 'matches CSS selector',
};

export function evalCondition(cond: RawCondition, r: Resolver, ctx: EventContext): ConditionResult {
  const left = r.text(arg(cond, 'arg0'), ctx);
  const right = r.text(arg(cond, 'arg1'), ctx);
  const text = `${arg(cond, 'arg0')} ${negated(cond) ? 'does not ' : ''}${OPS[cond.type] ?? cond.type.toLowerCase()} "${arg(cond, 'arg1')}"`;
  const actual = left === UNKNOWN ? 'unknown here' : show(left);
  if (left === UNKNOWN || right === UNKNOWN || cond.type === 'CSS_SELECTOR') return { text, actual, result: 'unknown' };
  const a = asText(left), b = asText(right);
  let res: boolean;
  switch (cond.type) {
    case 'EQUALS': res = a === b; break;
    case 'CONTAINS': res = a.includes(b); break;
    case 'STARTS_WITH': res = a.startsWith(b); break;
    case 'ENDS_WITH': res = a.endsWith(b); break;
    case 'MATCH_REGEX': case 'MATCH_REGEX_IGNORE_CASE':
      try { res = new RegExp(b, ignoreCase(cond) ? 'i' : '').test(a); } catch { res = false; }
      break;
    case 'LESS': case 'LESS_OR_EQUALS': case 'GREATER': case 'GREATER_OR_EQUALS': {
      const x = Number(a), y = Number(b);
      if (Number.isNaN(x) || Number.isNaN(y)) { res = false; break; }
      res = cond.type === 'LESS' ? x < y : cond.type === 'LESS_OR_EQUALS' ? x <= y : cond.type === 'GREATER' ? x > y : x >= y;
      break;
    }
    default: return { text, actual, result: 'unknown' };
  }
  return { text, actual, result: negated(cond) ? !res : res };
}

export function evalTrigger(t: TriggerInfo, r: Resolver, ctx: EventContext): TriggerResult {
  if (t.type === 'TRIGGER_GROUP') {
    return { trigger: t, result: 'unknown', why: `"${t.name}" is a trigger group; groups are not simulated.`, conditions: [] };
  }
  if (t.type === 'CUSTOM_EVENT') {
    if (t.eventName !== undefined && t.eventName !== ctx.event) {
      return { trigger: t, result: false, why: `"${t.name}" waits for event "${t.eventName}", this was "${ctx.event}".`, conditions: [] };
    }
    if (t.eventRegex !== undefined) {
      let ok = false;
      try { ok = new RegExp(t.eventRegex, t.eventRegexIgnoreCase ? 'i' : '').test(ctx.event); } catch { ok = false; }
      if (!ok) return { trigger: t, result: false, why: `"${t.name}" waits for events matching /${t.eventRegex}/, this was "${ctx.event}".`, conditions: [] };
    }
  } else {
    const listens = EVENT_OF_TYPE[t.type];
    if (!listens) return { trigger: t, result: 'unknown', why: `"${t.name}" is a ${t.type} trigger, which is not simulated.`, conditions: [] };
    if (!listens.test(ctx.event)) return { trigger: t, result: false, why: `"${t.name}" listens to ${listens.source.replace(/\\/g, '').replace(/[\^$]/g, '')}, this was "${ctx.event}".`, conditions: [] };
  }
  const conditions = t.conditions.map((c) => evalCondition(c, r, ctx));
  const result = and(conditions.map((c) => c.result));
  const failed = conditions.find((c) => c.result === false);
  const unsure = conditions.find((c) => c.result === 'unknown');
  const why = result === true
    ? `"${t.name}" matched${conditions.length ? ` (${conditions.map((c) => c.text).join(' and ')})` : ''}.`
    : result === false
      ? `"${t.name}" did not match: ${failed!.text} was false (value: ${failed!.actual}).`
      : `"${t.name}" may match: ${unsure!.text} depends on ${unsure!.actual === 'unknown here' ? 'a value the recording cannot see' : 'the page'}.`;
  return { trigger: t, result, why, conditions };
}

// ---------- tags over a visit ----------

/** One entry of a recorded visit: a dataLayer push, or the start of a new page. */
export type VisitEntry =
  | { kind: 'page'; url: string; referrer?: string; stepIndex: number }
  | { kind: 'push'; entry: unknown; url: string; stepIndex: number };

export class Simulator {
  readonly tags: TagInfo[];
  readonly triggers: Map<string, TriggerInfo>;
  private resolver: Resolver;

  constructor(private c: Container) {
    this.tags = c.tags.map((t) => classify(t, c));
    this.triggers = new Map(c.triggers.map((t) => [t.triggerId, triggerInfo(t)]));
    for (const [id, b] of Object.entries(BUILTIN_TRIGGERS)) this.triggers.set(id, { id, name: b.name, type: b.type, conditions: [], builtin: true });
    this.resolver = new Resolver(c);
  }

  decide(tag: TagInfo, ctx: EventContext, firedThisPage: Set<string>): TagDecision {
    const evalAll = (ids: string[] | undefined) => (ids ?? []).map((id) => this.triggers.get(id)).filter((t): t is TriggerInfo => !!t).map((t) => evalTrigger(t, this.resolver, ctx));
    const firing = evalAll(tag.tag.firingTriggerId);
    const blocking = evalAll(tag.tag.blockingTriggerId);
    const base = { tag, firing, blocking, consentMissing: [] as string[] };
    if (tag.tag.paused) return { ...base, fires: false, reason: 'the tag is paused' };
    if (!firing.length) return { ...base, fires: false, reason: 'the tag has no firing trigger' };

    const fire = or(firing.map((f) => f.result));
    const block = or(blocking.map((b) => b.result));
    let fires = and([fire, not(block)]);
    let reason: string;
    if (fire === false) {
      reason = firing.map((f) => f.why).join(' ');
    } else if (block === true) {
      reason = `blocked by exception ${blocking.filter((b) => b.result === true).map((b) => `"${b.trigger.name}"`).join(', ')}`;
    } else {
      reason = fire === true ? firing.find((f) => f.result === true)!.why : firing.find((f) => f.result === 'unknown')!.why;
    }

    if (fires !== false && tag.tag.tagFiringOption === 'ONCE_PER_LOAD' && firedThisPage.has(tag.tag.tagId)) {
      return { ...base, fires: false, reason: 'the tag fires once per page and already fired on this page' };
    }
    // Additional consent checks: every listed type must be granted (a type never set counts as granted).
    if (fires !== false && tag.tag.consentSettings?.consentStatus === 'NEEDED') {
      const types = (tag.tag.consentSettings.consentType?.list ?? []).map((x) => x.value).filter((x): x is string => !!x);
      const missing = types.filter((t) => ctx.consent.get(t) === 'denied');
      if (missing.length) {
        fires = false;
        reason = `the tag requires ${missing.join(', ')}, which ${missing.length > 1 ? 'were' : 'was'} denied at this point`;
        return { ...base, fires, reason, consentMissing: missing };
      }
    }
    return { ...base, fires, reason };
  }

  /** Run a recorded visit through the container. */
  run(visit: VisitEntry[]): SimulatedEvent[] {
    const model = new DataModel();
    // Consent Mode keeps defaults and updates apart: an update wins over a default, whatever the order.
    const consent = new Map<ConsentType, 'granted' | 'denied'>();
    const defaults = new Map<ConsentType, 'granted' | 'denied'>();
    const updates = new Map<ConsentType, 'granted' | 'denied'>();
    let url = '';
    let referrer: string | undefined;
    let fired = new Set<string>();
    const out: SimulatedEvent[] = [];

    for (const e of visit) {
      if (e.kind === 'page') {
        model.reset();
        consent.clear();
        defaults.clear();
        updates.clear();
        fired = new Set();
        url = e.url;
        referrer = e.referrer;
        continue;
      }
      url = e.url || url;
      const entry = e.entry as Record<string, unknown> | null;
      if (!entry || typeof entry !== 'object') continue;
      // gtag() calls arrive as arguments objects; only consent commands matter to GTM triggers.
      if (Array.isArray(entry.__gtag)) {
        const [command, mode, state] = entry.__gtag as unknown[];
        if (command === 'consent' && (mode === 'default' || mode === 'update') && state && typeof state === 'object') {
          const into = mode === 'default' ? defaults : updates;
          for (const [k, v] of Object.entries(state as Record<string, unknown>)) {
            if (v === 'granted' || v === 'denied') into.set(k, v);
          }
          consent.clear();
          for (const [k, v] of defaults) consent.set(k, v);
          for (const [k, v] of updates) consent.set(k, v);
        }
        continue;
      }
      model.push(entry);
      const event = entry.event;
      if (typeof event !== 'string') continue;
      const ctx: EventContext = { event, model, url, referrer, consent };
      const decisions = this.tags.map((t) => this.decide(t, ctx, fired));
      // Tag sequencing: setup and cleanup tags run with the tag that uses them.
      const byName = new Map(decisions.map((d) => [d.tag.tag.name, d]));
      for (const d of decisions.filter((x) => x.fires !== false)) {
        for (const s of [...(d.tag.tag.setupTag ?? []), ...(d.tag.tag.teardownTag ?? [])]) {
          const other = byName.get(s.tagName);
          if (other && other.fires === false && !other.tag.tag.paused) {
            other.fires = d.fires;
            other.reason = `runs in the tag sequence of "${d.tag.tag.name}"`;
          }
        }
      }
      for (const d of decisions) if (d.fires === true) fired.add(d.tag.tag.tagId);
      out.push({ index: out.length, event, url, stepIndex: e.stepIndex, decisions, consent: Object.fromEntries(consent) });
    }
    return out;
  }
}
