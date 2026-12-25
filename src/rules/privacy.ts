import { cookieOwner, trackerName } from '../audit/trackers.js';
import type { Hit } from '../types.js';
import { EMAIL_RE, mask, safeDecode } from '../util.js';
import { CONSENT_MODE_VENDORS, VENDOR_NAME } from '../vendors.js';
import type { RuleContext } from './context.js';

/** Every leaf of a JSON value as [dotted.path, string]. */
function flattenJson(value: unknown, prefix: string, out: [string, string][]): void {
  if (value === null || value === undefined) return;
  if (Array.isArray(value)) {
    value.forEach((v, i) => flattenJson(v, `${prefix}[${i}]`, out));
  } else if (typeof value === 'object') {
    for (const [k, v] of Object.entries(value)) flattenJson(v, prefix ? `${prefix}.${k}` : k, out);
  } else {
    out.push([prefix, String(value)]);
  }
}

/** All key/value pairs a vendor hit carries (URL, url-encoded body lines, or a JSON body). */
export function hitFields(hit: Hit): [string, string][] {
  const out: [string, string][] = [];
  try {
    new URL(hit.request.url).searchParams.forEach((v, k) => out.push([k, v]));
  } catch { /* ignore */ }
  const body = (hit.request.body ?? '').trim();
  if (body.startsWith('{') || body.startsWith('[')) {
    try { flattenJson(JSON.parse(body), '', out); } catch { /* not JSON after all */ }
  } else {
    for (const line of body.split('\n')) {
      if (line.includes('=')) new URLSearchParams(line).forEach((v, k) => out.push([k, v]));
    }
  }
  // pmd[...] is Meta's copy of the page's own public title and description.
  // Meta sends hashed user data in ud[...]; hashes are fine. (TikTok's context.user.* is checked:
  // a SHA-256 hash never matches, a plain email does.)
  return out.filter(([k]) => !/^(ud|pmd)\[/.test(k));
}

/** Personal data typed into forms (or any email address) must never reach analytics vendors. */
export function checkPii(ctx: RuleContext): void {
  const typed = ctx.run.sensitiveValues.map((v) => v.toLowerCase());
  for (const hit of ctx.run.hits) {
    if (hit.destination === 'datalayer') continue;
    for (const [key, raw] of hitFields(hit)) {
      const value = safeDecode(raw);
      const lower = value.toLowerCase();
      const leaked = typed.find((t) => lower.includes(t)) ?? value.match(EMAIL_RE)?.[0];
      if (!leaked) continue;
      const hint = /(^|\.)user\.(email|phone_number)$/.test(key)
        ? ' TikTok advanced matching expects a SHA-256 hash here, not the raw value.'
        : '';
      ctx.issues.add(`pii_leak|${hit.destination}|${key}`, {
        rule: 'pii_leak', severity: 'error', stepIndex: hit.stepIndex,
        message: `${VENDOR_NAME[hit.destination]} received personal data (${mask(leaked)}) in "${key}" on event "${hit.event}". Sending PII breaks the vendor's terms and GDPR.${hint}`,
        details: { field: key, event: hit.event },
      }, hit.id);
    }
  }
}

/** Tags must respect the cookie banner. */
export function checkConsent(ctx: RuleContext): void {
  const policy = ctx.plan.consent;
  if (!policy.required) return;
  for (const hit of ctx.run.hits) {
    if (hit.destination === 'datalayer') continue;
    const vendor = VENDOR_NAME[hit.destination];
    const before = hit.userConsent === 'unknown' ? 'before the user answered the cookie banner' : 'after the user rejected cookies';

    if (hit.userConsent !== 'granted') {
      if (!CONSENT_MODE_VENDORS.has(hit.destination)) {
        // Ad pixels without a consent signal must not fire at all until the user agrees.
        ctx.issues.add(`consent_violation|${hit.destination}|${hit.userConsent}|${hit.event}`, {
          rule: 'consent_violation', severity: 'error', stepIndex: hit.stepIndex,
          message: `${vendor} sent "${hit.event}" ${before}.`,
          details: { userConsent: hit.userConsent, event: hit.event },
        }, hit.id);
        continue;
      }
      const signal = hit.consentSignal;
      let problem: string | null = null;
      if (!policy.allow_ga4_cookieless_pings) problem = `${vendor} sent "${hit.event}" ${before}.`;
      else if (!signal) problem = `${vendor} sent "${hit.event}" ${before} without Consent Mode (no gcs signal), so it is tracked as if the user had agreed.`;
      else if (signal.analyticsStorage === 'granted' || signal.adStorage === 'granted') {
        problem = `${vendor} sent "${hit.event}" ${before}, but Consent Mode says storage is granted (gcs=${signal.raw}).`;
      }
      if (problem) {
        ctx.issues.add(`consent_violation|${hit.destination}|${hit.userConsent}|${signal ? 'granted' : 'nosignal'}|${hit.event}`, {
          rule: 'consent_violation', severity: 'error', stepIndex: hit.stepIndex, message: problem,
          details: { userConsent: hit.userConsent, gcs: signal?.raw ?? null },
        }, hit.id);
      }
    } else if (hit.destination === 'ga4' && hit.consentSignal?.analyticsStorage === 'denied') {
      ctx.issues.add('consent_not_updated|ga4', {
        rule: 'consent_not_updated', severity: 'warning', stepIndex: hit.stepIndex,
        message: `The user accepted cookies, but GA4 still reports analytics storage as denied (gcs=${hit.consentSignal.raw}). The consent update is not reaching GA4, so data is modelled instead of measured.`,
      }, hit.id);
    } else if (hit.destination === 'gads' && hit.consentSignal?.adStorage === 'denied') {
      ctx.issues.add('consent_not_updated|gads', {
        rule: 'consent_not_updated', severity: 'warning', stepIndex: hit.stepIndex,
        message: `The user accepted cookies, but Google Ads still reports ad storage as denied (gcs=${hit.consentSignal.raw}). Conversions are modelled instead of measured.`,
      }, hit.id);
    }
  }
  checkOtherTools(ctx);
}

/** The same for tools TagProof recognises without reading their events, and for tracking cookies (journeys with `other_tools`). */
function checkOtherTools({ run, journey, issues }: RuleContext): void {
  const refusedAt = journey.steps.findIndex((s) => s.consent === 'denied');
  const chosenAt = journey.steps.findIndex((s) => s.consent);
  for (const t of run.trackers ?? []) {
    // A request already on its way when "reject" was clicked is not a violation.
    if (t.userConsent === 'granted' || t.stepIndex === refusedAt) continue;
    issues.add(`consent_violation|${t.key}|${t.userConsent}`, {
      rule: 'consent_violation', severity: 'error', stepIndex: t.stepIndex,
      message: `${trackerName(t.key)} received data ${t.userConsent === 'unknown' ? 'before the user answered the cookie banner' : 'after the user rejected cookies'}.`,
      details: { userConsent: t.userConsent, tool: t.key },
    });
  }
  const cookies = (at: number) => (run.steps[at]?.trackingCookies ?? []).map((n) => `${n} (${cookieOwner(n)})`);
  const report = (stepIndex: number, when: string, state: string, severity: 'error' | 'warning') => {
    const names = cookies(stepIndex);
    if (names.length) issues.add(`consent_violation|cookies|${state}`, { rule: 'consent_violation', severity, stepIndex, message: `Tracking cookies are stored ${when}: ${names.join(', ')}.`, details: { userConsent: state, cookies: names.length } });
  };
  // The last step before the choice shows everything stored without one. Without a choice in the journey, that is the last step.
  report((chosenAt < 0 ? run.steps.length : chosenAt) - 1, 'before the user answered the cookie banner', 'unknown', 'error');
  if (refusedAt >= 0 && run.steps.length - 1 > refusedAt) report(run.steps.length - 1, 'after the user rejected cookies', 'denied', 'warning');
}
