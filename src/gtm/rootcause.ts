/**
 * Root cause: replay each recorded run through the GTM container and compare what the container
 * should have sent with what was actually sent.
 *
 * - A `missing_event` gets a cause: no tag sends it, its trigger waited for another event name,
 *   a condition was false (with the value it saw), consent blocked it, the site pushed nothing at
 *   that step, or GTM fired it and the request never left the browser.
 * - A `duplicate_event` gets a cause: two tags fired, or one hit came from outside GTM.
 * - New findings: `gtm_tag_not_sent` (GTM should have fired a tag, no request was seen) and
 *   `hit_outside_gtm` (hits no tag in the container explains: hard-coded tags or another container).
 */
import type { Plan, PlanEventDef } from '../config.js';
import type { Hit, Issue, RunResult, VendorDestination } from '../types.js';
import { VENDOR_NAME } from '../vendors.js';
import type { TagInfo } from './classify.js';
import { value, type Container } from './container.js';
import { closest } from './lint.js';
import { Simulator, type SimulatedEvent, type TagDecision, type VisitEntry } from './simulate.js';

const CONSENT_TYPES = ['ad_storage', 'analytics_storage', 'ad_user_data', 'ad_personalization'];

/** The (vendor, event) pairs a tag puts on the wire when it fires. */
export function wireEvents(t: TagInfo): { dest: VendorDestination; event: string }[] {
  if (t.vendor === 'ua' || t.vendor === 'other') return [];
  if (t.kind === 'config') {
    if (t.vendor === 'ga4') {
      const noPageView = (t.tag.parameter ?? []).some((p) => p.key === 'configSettingsTable' &&
        (p.list ?? []).some((row) => row.map?.some((m) => m.value === 'send_page_view') && row.map?.some((m) => m.key === 'parameterValue' && m.value === 'false')));
      return noPageView || value(t.tag.parameter, 'sendPageView') === 'false' ? [] : [{ dest: 'ga4', event: 'page_view' }];
    }
    return t.events.map((event) => ({ dest: t.vendor as VendorDestination, event }));
  }
  if (t.kind === 'remarketing') return [{ dest: 'gads', event: 'remarketing' }];
  if (t.kind === 'event' || t.kind === 'conversion') return t.events.map((event) => ({ dest: t.vendor as VendorDestination, event }));
  return [];
}

/** Turn a recorded run into the visit GTM would have seen. */
export function visitOf(run: RunResult, opts: { consentRequired: boolean }): VisitEntry[] | null {
  if (!run.timeline?.length) return null;
  const byId = new Map(run.hits.map((h) => [h.id, h]));
  const dl = run.hits.filter((h) => h.destination === 'datalayer');
  // On a site that really runs GTM, gtm.js / gtm.dom / gtm.load are in the dataLayer already.
  const realGtm = dl.some((h) => h.event === 'gtm.js');
  // Without gtag consent commands on the page, the journey's banner choice stands in for Consent Mode.
  const synthConsent = opts.consentRequired && !dl.some((h) => h.event === 'gtag.consent');
  const out: VisitEntry[] = [];
  let lastConsent = '';
  let url = '';
  const consent = (state: string, mode: 'default' | 'update', stepIndex: number) => {
    const v = state === 'granted' ? 'granted' : 'denied';
    out.push({ kind: 'push', url, stepIndex, entry: { __gtag: ['consent', mode, Object.fromEntries(CONSENT_TYPES.map((t) => [t, v]))] } });
    lastConsent = state;
  };
  const gtm = (event: string, stepIndex: number) => out.push({ kind: 'push', url, stepIndex, entry: { event } });

  for (const e of run.timeline) {
    if (e.kind === 'page') {
      url = e.url;
      out.push({ kind: 'page', url, referrer: e.referrer, stepIndex: e.stepIndex });
      if (synthConsent) consent(e.consent, 'default', e.stepIndex);
      if (!realGtm) ['gtm.init_consent', 'gtm.init', 'gtm.js'].forEach((ev) => gtm(ev, e.stepIndex));
    } else if (e.kind === 'dom' || e.kind === 'load') {
      if (synthConsent && e.consent !== lastConsent) consent(e.consent, 'update', e.stepIndex);
      if (!realGtm) gtm(e.kind === 'dom' ? 'gtm.dom' : 'gtm.load', e.stepIndex);
    } else if (e.kind === 'push') {
      const hit = byId.get(e.hitId);
      if (!hit?.request.body) continue;
      if (synthConsent && e.consent !== lastConsent) consent(e.consent, 'update', e.stepIndex);
      let entry: unknown;
      try { entry = JSON.parse(hit.request.body); } catch { continue; }
      out.push({ kind: 'push', url: hit.pageUrl || url, stepIndex: e.stepIndex, entry });
    }
  }
  return out;
}

interface Expected { decisions: TagDecision[]; maybe: TagDecision[] }

const label = (dest: string, event: string) => `${VENDOR_NAME[dest as VendorDestination] ?? dest} "${event}"`;
const names = (ds: TagDecision[]) => [...new Set(ds.map((d) => `"${d.tag.tag.name}"`))].join(', ');

/** Explain why a tag did not fire during one step. */
function whyNot(tag: TagInfo, events: SimulatedEvent[], sim: Simulator): string {
  const decisions = events.map((e) => ({ e, d: e.decisions.find((x) => x.tag === tag)! }));
  const fired = decisions.find((x) => x.d.fires === true);
  if (fired) return `GTM fired "${tag.tag.name}" on "${fired.e.event}" (${fired.d.reason}), but no request reached the vendor: the tag failed in the browser (script error, blocked request, vendor library not loaded).`;
  const maybe = decisions.find((x) => x.d.fires === 'unknown');
  if (maybe) return `"${tag.tag.name}" may have fired on "${maybe.e.event}": ${maybe.d.reason}`;
  const consent = decisions.find((x) => x.d.consentMissing.length);
  if (consent) return `"${tag.tag.name}" did not fire on "${consent.e.event}": ${consent.d.reason}.`;
  const custom = events.filter((e) => !e.event.startsWith('gtm.'));
  const waits = (tag.tag.firingTriggerId ?? []).map((id) => sim.triggers.get(id)?.eventName).filter((x): x is string => !!x);
  if (!custom.length) {
    return waits.length
      ? `No dataLayer event was pushed during this step, and "${tag.tag.name}" waits for ${waits.map((w) => `"${w}"`).join(' or ')}. The site did not push it (check the page code for this device / path).`
      : `"${tag.tag.name}" did not fire during this step: ${decisions[0]?.d.reason ?? 'no matching event'}.`;
  }
  // Prefer the event that looks most like what the trigger waits for (a naming mismatch).
  const near = waits.length ? closest(waits[0], custom.map((e) => e.event)) : undefined;
  const pick = decisions.find((x) => x.e.event === near) ?? decisions.find((x) => !x.e.event.startsWith('gtm.')) ?? decisions[0];
  return `"${tag.tag.name}" did not fire on "${pick.e.event}": ${pick.d.reason}`;
}

export interface RootCauseResult {
  /** Issues added by the simulation. */
  added: Issue[];
  /** Number of runs that could be simulated (needs a timeline). */
  simulated: number;
}

export function explainWithGtm(plan: Plan, runs: RunResult[], issues: Issue[], c: Container): RootCauseResult {
  const sim = new Simulator(c);
  const byId = new Map(plan.events.map((e) => [e.id, e]));
  const added: Issue[] = [];
  let simulated = 0;

  for (const run of runs) {
    const visit = visitOf(run, { consentRequired: plan.consent.required });
    if (!visit) continue;
    simulated++;
    const events = sim.run(visit);
    const stepEvents = (s: number) => events.filter((e) => e.stepIndex === s);

    // What the container should have sent, per step / vendor / event.
    const expected = new Map<string, Expected>();
    for (const e of events) {
      for (const d of e.decisions) {
        if (d.fires === false) continue;
        for (const w of wireEvents(d.tag)) {
          const key = `${e.stepIndex}|${w.dest}|${w.event}`;
          const x = expected.get(key) ?? { decisions: [], maybe: [] };
          (d.fires === true ? x.decisions : x.maybe).push(d);
          expected.set(key, x);
        }
      }
    }
    const observed = new Map<string, Hit[]>();
    for (const h of run.hits.filter((x) => x.destination !== 'datalayer')) {
      const key = `${h.stepIndex}|${h.destination}|${h.event}`;
      observed.set(key, [...(observed.get(key) ?? []), h]);
    }

    const runIssues = issues.filter((i) => i.journey === run.journey && i.device === run.device);
    const explained = new Set<string>();
    const attach = (issue: Issue, cause: string) => {
      const d = issue.details ?? (issue.details = {});
      const causes = (d.causes as string[] | undefined) ?? [];
      if (causes.includes(cause)) return;
      causes.push(cause);
      d.causes = causes;
      if (causes.length === 1) issue.message += ` Cause: ${cause}`;
    };

    // ---- missing events ----
    for (const issue of runIssues.filter((i) => i.rule === 'missing_event' && i.planEvent && i.stepIndex !== undefined)) {
      const def = byId.get(issue.planEvent!) as PlanEventDef;
      const step = issue.stepIndex!;
      if (def.destination === 'datalayer') {
        attach(issue, `the site did not push "${def.event}" to the dataLayer at this step, so no GTM tag waiting for it can fire.`);
        continue;
      }
      const tags = sim.tags.filter((t) => wireEvents(t).some((w) => w.dest === def.destination && w.event === def.event));
      if (!tags.length) {
        attach(issue, `no tag in ${c.publicId} sends ${label(def.destination, def.event)}.`);
        continue;
      }
      for (const t of tags) attach(issue, whyNot(t, stepEvents(step), sim));
      explained.add(`${step}|${def.destination}|${def.event}`);
    }

    // ---- duplicates ----
    for (const issue of runIssues.filter((i) => i.rule === 'duplicate_event' && i.planEvent && i.stepIndex !== undefined)) {
      const def = byId.get(issue.planEvent!) as PlanEventDef;
      const key = `${issue.stepIndex}|${def.destination}|${def.event}`;
      const exp = expected.get(key);
      const seen = observed.get(key)?.length ?? 0;
      const fired = exp?.decisions ?? [];
      if (fired.length >= 2) attach(issue, `${fired.length} GTM tags fire for it: ${names(fired)}.`);
      else if (seen > fired.length + (exp?.maybe.length ?? 0)) {
        attach(issue, `${fired.length ? `GTM sends it once (${names(fired)}); ` : 'no GTM tag sends it; '}the other ${seen - fired.length} hit(s) come from code outside this container (a hard-coded tag or another container).`);
      }
      explained.add(key);
    }

    // Which tags sent the hits of one step, and on which event.
    const senders = (step: number, dest: string, event: string) => {
      const out: { e: SimulatedEvent; d: TagDecision }[] = [];
      for (const e of stepEvents(step)) {
        for (const d of e.decisions) {
          if (d.fires === true && wireEvents(d.tag).some((w) => w.dest === dest && w.event === event)) out.push({ e, d });
        }
      }
      return out;
    };
    const firedOn = (x: { e: SimulatedEvent; d: TagDecision }) => `"${x.d.tag.tag.name}" fired on "${x.e.event}" (${x.d.reason.replace(/\.$/, '')})`;

    // Why a tag that sent a hit was not held back by consent.
    const consentNote = (x: { e: SimulatedEvent; d: TagDecision }) => {
      const state = Object.entries(x.e.consent);
      const shown = state.map(([k, v]) => `${k}=${v}`).join(', ');
      if (x.d.tag.vendor === 'ga4' || x.d.tag.vendor === 'gads') {
        return state.length
          ? ` while consent was: ${shown}`
          : ' before any Consent Mode default was set (set the defaults on Consent Initialization, before every Google tag)';
      }
      const s = x.d.tag.tag.consentSettings;
      if (s?.consentStatus !== 'NEEDED') return ' and has no consent requirement (Consent Settings → Require additional consent)';
      const types = (s.consentType?.list ?? []).map((t) => t.value).filter((t): t is string => !!t);
      const unset = types.filter((t) => !x.e.consent[t]);
      return unset.length
        ? `: it requires ${types.join(', ')}, but no Consent Mode default was set yet, so GTM treated ${unset.join(', ')} as granted (the defaults tag runs too late)`
        : ` while consent was: ${shown}`;
    };

    // ---- events sent where they should not be ----
    for (const issue of runIssues.filter((i) => i.rule === 'unexpected_event' && i.planEvent && i.stepIndex !== undefined)) {
      const def = byId.get(issue.planEvent!) as PlanEventDef;
      const who = senders(issue.stepIndex!, def.destination, def.event);
      const hit = run.hits.find((h) => h.id === issue.hitIds?.[0]);
      const denied = hit?.userConsent === 'denied' && def.destination !== 'ga4';
      attach(issue, who.length
        ? `${who.map((x) => firedOn(x) + (denied ? consentNote(x) : '')).join('; ')}.`
        : `no tag in ${c.publicId} sends it at this step; it comes from code outside the container.`);
      explained.add(`${issue.stepIndex}|${def.destination}|${def.event}`);
    }

    // ---- hits sent before / against consent ----
    for (const issue of runIssues.filter((i) => i.rule === 'consent_violation' && i.stepIndex !== undefined && i.hitIds?.length)) {
      const hit = run.hits.find((h) => h.id === issue.hitIds![0]);
      if (!hit || hit.destination === 'datalayer') continue;
      const who = senders(issue.stepIndex!, hit.destination, hit.event);
      attach(issue, who.length
        ? `${who.map((x) => firedOn(x) + consentNote(x)).join('; ')}.`
        : `no tag in ${c.publicId} sends it at this step; it comes from code outside the container, which no consent setting in GTM can stop.`);
    }

    // ---- tags GTM fired whose request never showed up ----
    for (const [key, exp] of expected) {
      if (explained.has(key) || !exp.decisions.length) continue;
      const [step, dest, event] = key.split('|');
      const seen = observed.get(key)?.length ?? 0;
      if (seen >= exp.decisions.length) continue;
      added.push({
        fingerprint: `${run.journey}|${run.device}|gtm_tag_not_sent|${dest}|${event}|${step}`,
        rule: 'gtm_tag_not_sent', severity: 'warning', journey: run.journey, device: run.device, stepIndex: Number(step),
        message: `By the container, ${names(exp.decisions)} should send ${label(dest, event)} at this step (${exp.decisions[0].reason}), but ${seen ? `only ${seen} of ${exp.decisions.length} request(s) were` : 'no request was'} seen. The tag is failing in the browser, or the container on the site is not the version audited.`,
        details: { tags: exp.decisions.map((d) => d.tag.tag.name), expected: exp.decisions.length, seen },
      });
    }

    // ---- hits the container does not explain ----
    const outside = new Map<string, { hits: Hit[]; steps: Set<number> }>();
    for (const [key, hits] of observed) {
      if (explained.has(key)) continue;
      const exp = expected.get(key);
      const extra = hits.length - (exp?.decisions.length ?? 0) - (exp?.maybe.length ?? 0);
      if (extra <= 0) continue;
      const [step, dest, event] = key.split('|');
      const k = `${dest}|${event}`;
      const o = outside.get(k) ?? { hits: [], steps: new Set<number>() };
      o.hits.push(...hits.slice(hits.length - extra));
      o.steps.add(Number(step));
      outside.set(k, o);
    }
    for (const [k, o] of outside) {
      const [dest, event] = k.split('|');
      const any = sim.tags.some((t) => wireEvents(t).some((w) => w.dest === dest && w.event === event));
      added.push({
        fingerprint: `${run.journey}|${run.device}|hit_outside_gtm|${dest}|${event}`,
        rule: 'hit_outside_gtm', severity: 'warning', journey: run.journey, device: run.device, stepIndex: Math.min(...o.steps),
        hitIds: o.hits.map((h) => h.id),
        message: `${o.hits.length} ${label(dest, event)} hit(s) are not explained by ${c.publicId}: ${any ? 'no tag that sends it fired at that moment' : 'no tag in the container sends it'}. They come from code outside this container (hard-coded gtag / pixel, a plugin, or another container), which is a common source of double counting.`,
        details: { steps: [...o.steps].sort((a, b) => a - b), occurrences: o.hits.length },
      });
    }
  }
  return { added, simulated };
}
