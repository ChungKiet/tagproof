/**
 * Browser ↔ server deduplication. When a site sends the same conversion from the pixel and from its
 * backend (Meta Conversions API, TikTok Events API, GA4 Measurement Protocol), the vendor counts it
 * once only if the two copies can be matched:
 *
 *   Meta, TikTok  same event name AND same event id (pixel `eid` / `event_id` ↔ server `event_id`)
 *   GA4           no event id at all; only purchases have a transaction_id, which Google uses to drop
 *                 repeats of the same user, so a copy with another client_id is not covered
 *
 * These rules pair every server event of a run with the browser hits of the same run, and check what
 * makes a pair dedupe, attribute and match: ids, names, values, timestamps, browser ids, hashing, consent.
 */
import type { PlanEventDef } from '../config.js';
import type { Hit, ServerHit } from '../types.js';
import { globToRegex, mask, safeDecode } from '../util.js';
import { VENDOR_NAME } from '../vendors.js';
import type { RuleContext } from './context.js';

const API: Record<ServerHit['destination'], string> = {
  ga4: 'GA4 Measurement Protocol',
  meta: 'Meta Conversions API',
  tiktok: 'TikTok Events API',
};

const SHA256 = /^[a-f0-9]{64}$/;
/** Meta user_data keys that must be SHA-256 hashed (fbp, fbc, IP, UA, lead_id must not be). */
const META_HASHED = ['em', 'ph', 'fn', 'ln', 'ge', 'db', 'ct', 'st', 'zp', 'country', 'external_id'];
const TIKTOK_HASHED = ['email', 'phone', 'phone_number', 'external_id'];

const DAY = 86_400;

/** A query or form value of the browser request (fbp, cid, ...). */
function wireValue(hit: Hit, key: string): string | undefined {
  try {
    const v = new URL(hit.request.url).searchParams.get(key);
    if (v) return v;
  } catch { /* not a URL */ }
  const body = hit.request.body ?? '';
  if (!body.trim().startsWith('{')) {
    for (const line of body.split('\n')) {
      const v = new URLSearchParams(line).get(key);
      if (v) return v;
    }
  }
  return undefined;
}

const num = (v: unknown): number | undefined => {
  const n = typeof v === 'string' ? Number(v) : v;
  return typeof n === 'number' && Number.isFinite(n) ? n : undefined;
};

function strings(v: unknown): string[] {
  if (typeof v === 'string') return [v];
  if (Array.isArray(v)) return v.filter((x): x is string => typeof x === 'string');
  return [];
}

function label(s: ServerHit): string {
  return `${API[s.destination]} "${s.event}"`;
}

export function checkServer(ctx: RuleContext): void {
  const server = ctx.run.serverHits;
  if (!server) return; // the scan ran without a sink: nothing to compare
  const { run, issues } = ctx;
  const paired = new Set<string>();

  for (const s of server) {
    checkPayload(ctx, s);
    if (s.destination === 'ga4') checkGa4(ctx, s);
    else checkPair(ctx, s, paired);
  }

  // Browser conversions planned with a server twin that never came.
  for (const hit of run.hits) {
    const def = ctx.planEventOf(hit);
    if (def?.server !== 'required' || paired.has(hit.id)) continue;
    issues.add(`server_event_missing|${def.id}`, {
      rule: 'server_event_missing', severity: 'error', stepIndex: hit.stepIndex, planEvent: def.id,
      message: `${VENDOR_NAME[hit.destination]} "${hit.event}" was sent by the browser, but the backend sent no ${API[hit.destination as 'meta' | 'tiktok']} event with the same name and id. Conversions blocked in the browser (ad blockers, ITP) are lost.`,
      details: { eventId: hit.eventId ?? null },
    }, hit.id);
  }
}

/** Meta / TikTok: find the browser twin and check that the pair deduplicates. */
function checkPair(ctx: RuleContext, s: ServerHit, paired: Set<string>): void {
  const { run, issues } = ctx;
  const browser = run.hits.filter((h) => h.destination === s.destination && (!s.trackingId || !h.trackingId || h.trackingId === s.trackingId));
  const def = ctx.plan.events.find((e) => e.destination === s.destination && e.event === s.event);
  const tag = `${s.destination}|${s.event}`;

  // 1. Same id, other name: the vendor keeps both (dedup needs both to match).
  const withId = s.eventId ? browser.filter((h) => h.eventId === s.eventId) : [];
  const byId = withId.find((h) => !paired.has(h.id)) ?? withId[0];
  if (byId && byId.event !== s.event) {
    paired.add(byId.id);
    issues.add(`server_event_name_mismatch|${tag}`, {
      rule: 'server_event_name_mismatch', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `${label(s)} has the event id of browser "${byId.event}" but another name. ${VENDOR_NAME[s.destination]} deduplicates on name + id, so it takes the two for two conversions.`,
      details: { browserEvent: byId.event, serverEvent: s.event, eventId: s.eventId },
      hitIds: [byId.id],
    }, s.id);
    return;
  }

  // 2. Same name: the closest unpaired browser hit (same step first).
  let twin = byId;
  if (!twin) {
    const same = browser.filter((h) => h.event === s.event && !paired.has(h.id));
    twin = same.find((h) => h.stepIndex === s.stepIndex)
      ?? same.sort((a, b) => Math.abs(a.timestamp - s.receivedAt) - Math.abs(b.timestamp - s.receivedAt))[0];
  }
  if (!twin) return; // server-only event: fine, nothing to deduplicate against
  paired.add(twin.id);
  const pair = [twin.id];

  if (!twin.eventId || !s.eventId) {
    const side = !s.eventId && !twin.eventId ? 'neither side sends one' : !s.eventId ? 'the server event has none' : 'the browser pixel has none';
    issues.add(`server_dedup_missing_id|${tag}`, {
      rule: 'server_dedup_missing_id', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `${VENDOR_NAME[s.destination]} "${s.event}" is sent by the browser and the backend without a shared event id (${side}), so the tool has nothing to tell that they are one conversion, and can count it twice.`,
      details: { browserEventId: twin.eventId ?? null, serverEventId: s.eventId ?? null },
      hitIds: pair,
    }, s.id);
  } else if (twin.eventId !== s.eventId) {
    issues.add(`server_dedup_id_mismatch|${tag}`, {
      rule: 'server_dedup_id_mismatch', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `${VENDOR_NAME[s.destination]} "${s.event}": the browser sends event id "${twin.eventId}" and the backend "${s.eventId}". The ids must be the same value (create it once, pass it to both), otherwise the tool takes the two for two conversions.`,
      details: { browserEventId: twin.eventId, serverEventId: s.eventId },
      hitIds: pair,
    }, s.id);
  }

  // Same conversion must report the same money.
  for (const field of ['value', 'currency']) {
    const b = twin.params[field];
    const v = s.params[field];
    if (b === undefined || v === undefined) continue;
    const bn = num(b);
    const vn = num(v);
    const differs = bn !== undefined && vn !== undefined ? Math.abs(bn - vn) > 0.01 : String(b).toUpperCase() !== String(v).toUpperCase();
    if (!differs) continue;
    issues.add(`server_value_mismatch|${tag}|${field}`, {
      rule: 'server_value_mismatch', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `${VENDOR_NAME[s.destination]} "${s.event}" ${field}: browser ${JSON.stringify(b)}, server ${JSON.stringify(v)}. The tool keeps one of the two copies, so the value it reports depends on which one that is.`,
      details: { field, browser: b, server: v },
      hitIds: pair,
    }, s.id);
  }

  // Browser ids forwarded for matching.
  if (s.destination === 'meta') {
    const fbp = wireValue(twin, 'fbp');
    if (fbp && s.fbp && fbp !== s.fbp) {
      issues.add(`server_identity_mismatch|${tag}|fbp`, {
        rule: 'server_identity_mismatch', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
        message: `${label(s)} sends user_data.fbp "${s.fbp}" but the browser's _fbp is "${fbp}". The backend reads the wrong browser id, so matching and deduplication by fbp fail.`,
        details: { browser: fbp, server: s.fbp },
        hitIds: pair,
      }, s.id);
    } else if (fbp && !s.fbp) {
      issues.add(`server_match_keys|${tag}|fbp`, {
        rule: 'server_match_keys', severity: 'warning', stepIndex: s.stepIndex, planEvent: def?.id,
        message: `${label(s)} does not forward the browser id fbp (the browser has "${fbp}"). Without it Meta matches fewer server events to people and to the pixel event.`,
      }, s.id);
    }
  }
}

/** GA4 MP: no event id exists, so a browser copy can be counted again; client_id must be the browser's. */
function checkGa4(ctx: RuleContext, s: ServerHit): void {
  const { run, issues } = ctx;
  const browser = run.hits.filter((h) => h.destination === 'ga4' && (!s.trackingId || !h.trackingId || h.trackingId === s.trackingId));
  const def = ctx.plan.events.find((e) => e.destination === 'ga4' && e.event === s.event);

  const copy = browser.find((h) => h.event === s.event && sameTransaction(h, s));
  if (copy) {
    const tx = s.params.transaction_id;
    const sameUser = !!s.clientId && wireValue(copy, 'cid') === s.clientId;
    issues.add(`server_double_count|ga4|${s.event}`, {
      rule: 'server_double_count', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `GA4 "${s.event}" is sent by gtag in the browser and again by the Measurement Protocol${tx !== undefined ? ` (transaction_id ${JSON.stringify(tx)})` : ''}. ${sameUser && tx !== undefined ? 'GA4 can only recognise the repeat by its transaction_id' : tx !== undefined ? 'The two carry different client ids, and GA4 drops repeated transaction ids only within one user, so the order can be counted twice' : 'MP has no event id to deduplicate with, so GA4 counts it twice'}. Send it from one side only.`,
      hitIds: [copy.id],
    }, s.id);
  }

  const cids = [...new Set(browser.map((h) => wireValue(h, 'cid')).filter((c): c is string => !!c))];
  if (s.clientId && cids.length && !cids.includes(s.clientId)) {
    issues.add(`server_identity_mismatch|ga4|client_id`, {
      rule: 'server_identity_mismatch', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `GA4 MP "${s.event}" uses client_id "${s.clientId}" but the browser's is "${cids[0]}". GA4 sees a new user without a session, so the event loses its source / medium and campaign. Read client_id from the _ga cookie (or pass it from the page).`,
      details: { browser: cids, server: s.clientId },
    }, s.id);
  }
}

/** A browser hit and an MP event are the same event when nothing says otherwise (transaction ids, if both have one, agree). */
function sameTransaction(h: Hit, s: ServerHit): boolean {
  const a = h.params.transaction_id;
  const b = s.params.transaction_id;
  return a === undefined || b === undefined || String(a) === String(b);
}

/** Fields each API needs, timestamps, hashing, personal data, consent. */
function checkPayload(ctx: RuleContext, s: ServerHit): void {
  const { issues, plan } = ctx;
  const def: PlanEventDef | undefined = plan.events.find((e) => e.destination === s.destination && e.event === s.event);
  const tag = `${s.destination}|${s.event}`;
  const missing = (field: string, why: string) =>
    issues.add(`server_missing_required|${tag}|${field}`, {
      rule: 'server_missing_required', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `${label(s)} has no ${field}. ${why}`,
      details: { field },
    }, s.id);

  if (!def && plan.report_unplanned && !plan.ignore_events.some((g) => globToRegex(g).test(s.event))) {
    issues.add(`unplanned_event|server|${tag}`, {
      rule: 'unplanned_event', severity: 'warning', stepIndex: s.stepIndex,
      message: `${label(s)} (server-side) is not in the tracking plan.`,
    }, s.id);
  }

  // Required fields.
  if (s.destination === 'meta') {
    if (s.eventTime === undefined) missing('event_time', 'The Conversions API rejects events without it.');
    if (!s.actionSource) missing('action_source', 'The Conversions API rejects events without it.');
    if (s.actionSource === 'website') {
      if (!s.userData.client_user_agent) missing('user_data.client_user_agent', 'It is required for website events.');
      if (!s.sourceUrl) missing('event_source_url', 'It is required for website events.');
    }
    const keys = ['em', 'ph', 'external_id', 'fbp', 'fbc', 'client_ip_address'].filter((k) => s.userData[k]);
    if (!keys.length) missing('match key in user_data', 'Meta cannot attribute an event without at least one of em, ph, external_id, fbp, fbc or client_ip_address.');
    if (s.testCode) {
      issues.add(`server_missing_required|${tag}|test_event_code`, {
        rule: 'server_missing_required', severity: 'warning', stepIndex: s.stepIndex, planEvent: def?.id,
        message: `${label(s)} carries test_event_code "${s.testCode}". Test events only show in Events Manager → Test events; remove the code outside testing.`,
      }, s.id);
    }
  } else if (s.destination === 'tiktok') {
    if (s.eventTime === undefined) missing('event_time', 'The Events API needs the time the event happened.');
  } else if (!s.clientId) {
    missing('client_id', 'Measurement Protocol events need the client_id of the browser that did the action.');
  }

  // Timestamps.
  if (s.eventTime !== undefined) {
    const now = s.receivedAt / 1000;
    if (s.timeUnit === 'seconds') {
      const unit = s.eventTime > 1e11 ? 'milliseconds' : undefined;
      const t = unit ? s.eventTime / 1000 : s.eventTime;
      if (unit) badTime(ctx, s, `event_time ${s.eventTime} is in milliseconds; the API expects unix seconds, so the event is dated far in the future and rejected.`);
      else if (now - t > 7 * DAY) badTime(ctx, s, `event_time is ${Math.round((now - t) / DAY)} days old; events older than 7 days are rejected.`);
      else if (t - now > 60) badTime(ctx, s, `event_time is ${Math.round(t - now)} s in the future.`);
    } else {
      const t = s.eventTime / 1e6;
      if (s.eventTime < 1e14) badTime(ctx, s, `timestamp_micros ${s.eventTime} is not in microseconds (it looks like ${s.eventTime < 1e11 ? 'seconds' : 'milliseconds'}).`);
      else if (now - t > 3 * DAY) badTime(ctx, s, `timestamp_micros is ${Math.round((now - t) / 3600)} h old; Measurement Protocol accepts at most 72 hours back.`);
      else if (t - now > 60) badTime(ctx, s, `timestamp_micros is ${Math.round(t - now)} s in the future.`);
    }
  }

  // Hashing of match keys.
  const hashed = s.destination === 'meta' ? META_HASHED : s.destination === 'tiktok' ? TIKTOK_HASHED : Object.keys(s.userData).filter((k) => k.startsWith('sha256_'));
  for (const key of hashed) {
    for (const value of strings(s.userData[key])) {
      if (SHA256.test(value)) continue;
      issues.add(`server_unhashed_pii|${tag}|${key}`, {
        rule: 'server_unhashed_pii', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
        message: `${label(s)} sends user data "${key}" as ${mask(value)}. It must be normalised (trim, lowercase) and SHA-256 hashed; raw values break the vendor's terms and do not match.`,
        details: { field: key },
      }, s.id);
    }
  }
  // Personal data typed in the journey anywhere else (custom data, params).
  const typed = ctx.run.sensitiveValues.map((v) => v.toLowerCase());
  const raw = safeDecode(JSON.stringify(s.params)).toLowerCase();
  const leaked = typed.find((t) => raw.includes(t));
  if (leaked) {
    issues.add(`server_unhashed_pii|${tag}|params`, {
      rule: 'server_unhashed_pii', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
      message: `${label(s)} carries personal data typed by the user (${mask(leaked)}) in its event parameters.`,
    }, s.id);
  }

  // Consent: a backend must follow the choice the user made in the browser.
  if (plan.consent.required && s.userConsent !== 'granted') {
    const forwarded = s.destination === 'ga4' && s.consent && /^denied$/i.test(s.consent.adUserData ?? '');
    if (!forwarded) {
      issues.add(`server_consent_violation|${tag}`, {
        rule: 'server_consent_violation', severity: 'error', stepIndex: s.stepIndex, planEvent: def?.id,
        message: `${label(s)} was sent while the user's consent was "${s.userConsent}". Server-side events are subject to the same consent as the pixel${s.destination === 'ga4' ? ' (or must carry consent.ad_user_data: DENIED)' : ''}.`,
        details: { consent: s.userConsent },
      }, s.id);
    }
  }
}

function badTime(ctx: RuleContext, s: ServerHit, why: string): void {
  ctx.issues.add(`server_bad_timestamp|${s.destination}|${s.event}`, {
    rule: 'server_bad_timestamp', severity: 'error', stepIndex: s.stepIndex,
    message: `${label(s)}: ${why}`,
    details: { eventTime: s.eventTime, unit: s.timeUnit },
  }, s.id);
}
