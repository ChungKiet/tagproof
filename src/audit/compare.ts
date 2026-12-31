/**
 * What became of the findings of an earlier audit. Pure.
 *
 * Gone from the list is not repaired: a finding only counts as fixed when the new audit did the same step on the same
 * device, and the tool it is about still sends. Everything else is "cannot be compared", with the reason.
 */
import { hide } from '../hide.js';
import type { FunnelStage, ShopVendor } from './events.js';
import type { AuditFinding, AuditReport, Compared, ComparedFinding, VisitSummary } from './types.js';

const QUIET = 'the tool did not send the event at all this time';
const SHOP_ROLES = ['product', 'option', 'add_to_cart', 'cart', 'checkout'];
/** "Accepts cookies" and "Visits the site" are the same visit before and after a shop got its banner. */
const kind = (name: string) => (/enquiry/.test(name) ? 'lead' : /^(Refuses|Does not)/.test(name) ? 'refuse' : 'walk');
/** Proven or only likely, for one account or for all: still the same problem. */
const same = (id: string) => id.replace(/-check$/, '').replace(/^(duplicate-\w+?-(?:page|product|add_to_cart|checkout))-.+$/, '$1');
const brief = (f: AuditFinding): ComparedFinding => ({ id: f.id, title: f.title, severity: f.severity });
const uniq = <T>(xs: T[]) => [...new Set(xs)];

const visitOf = (r: AuditReport, name: string, device: string): VisitSummary | undefined => r.visits.find((v) => kind(v.name) === kind(name) && v.device === device);

/** Why the absence of `f` in `to` proves nothing, or null when `to` looked at the same places. `from` is the audit that has it. */
export function notComparable(f: AuditFinding, from: AuditReport, to: AuditReport): string | null {
  if (!f.seen?.length) return 'the earlier report does not say where it was seen';
  for (const s of f.seen) {
    if (!s.n) {
      if (!to.pages.opened) return 'the report does not list the pages that were opened';
      if (to.pages.gone?.includes(s.url)) { if (f.id === 'crawl-http_error') continue; return `the page ${pathOf(s.url)} no longer exists`; }
      if (!to.pages.opened.includes(s.url)) return `the page ${pathOf(s.url)} was not opened this time`;
      continue;
    }
    const role = visitOf(from, s.visit, s.device)?.steps[s.n - 1]?.role;
    const visit = visitOf(to, s.visit, s.device);
    if (kind(s.visit) === 'lead' && !visit) return 'no test enquiry was sent this time';
    if (!visit) return `there was no visit on the ${s.device} this time`;
    if (role && SHOP_ROLES.includes(role)) {
      const consentStep = (v?: VisitSummary) => v?.steps.find(step => step.ok && (step.role === 'accept' || step.role === 'reject'))?.role;
      if (consentStep(visitOf(from, s.visit, s.device)) !== consentStep(visit)) return 'the cookie choice differed between visits';
    }
    if (role && SHOP_ROLES.includes(role) && (from.product?.path ?? '') !== (to.product?.path ?? '')) return to.product ? `another product was used (${to.product.path})` : 'no product could be put in the cart this time';
    if (!visit.steps.some((x) => x.role === role && x.ok)) return `the step "${s.step}" was not reached on the ${s.device}${visit.stopped ? `: ${visit.stopped.replace(/^./, (c) => c.toLowerCase())}` : ''}`;
  }
  return silent(f, to);
}

/** A tool that sends nothing at all has no wrong events either. */
function silent(f: AuditFinding, to: AuditReport): string | null {
  const devices = uniq(f.seen!.map((s) => s.device));
  const cells = (vendor: string, stage?: string) => to.matrix.filter((c) => c.vendor === vendor && devices.includes(c.device) && (stage ? c.stage === stage : c.stage !== 'page'));
  const quiet = (vendor: ShopVendor, stage?: FunnelStage) => {
    const xs = cells(vendor, stage);
    // One stage: every device has to show it. Any shop event: one is enough.
    const ok = stage ? devices.every((d) => xs.some((c) => c.device === d && c.count)) : xs.some((c) => c.count);
    return ok ? null : QUIET;
  };
  const about = /^(?:shop-missing|duplicate|false-add|params|shop-none)-(ga4|meta|tiktok)(?:-(page|product|add_to_cart|checkout))?/.exec(f.id);
  if (about) return quiet(about[1] as ShopVendor, (about[2] as FunnelStage | undefined) ?? (f.id.startsWith('false-add') ? 'add_to_cart' : undefined));
  if (f.id === 'tools-disagree') return new Set(to.matrix.filter((c) => c.stage !== 'page' && c.count).map((c) => c.vendor)).size > 1 ? null : 'fewer than two tools sent shop events this time';
  const sends = (...keys: string[]) => to.tools.some((t) => (!keys.length || keys.includes(t.key)) && t.hits > 0);
  const lead = /^lead-on-open-(\w+?)(?:-check)?$/.exec(f.id);
  if (lead) return sends(lead[1]) ? null : 'the tool sent nothing at all this time';
  if (f.id === 'consent-not-updated') return sends('ga4', 'gads') ? null : 'Google tags sent nothing this time';
  if (/^crawl-(duplicate_page_view|ga4_id_drift)/.test(f.id)) return sends() ? null : 'no tool sent anything this time';
  return null;
}

const pathOf = (url: string) => { try { const u = new URL(url); return u.pathname + u.search; } catch { return url; } };

// Keep just the evidence for the ticket, never a copy of an old report or its URLs.
function verified(f: AuditFinding, before: AuditReport, now: AuditReport): ComparedFinding {
  const event = /^(?:shop-missing|duplicate)-(ga4|meta|tiktok)-(page|product|add_to_cart|checkout)(?:-|$)/.exec(f.id);
  const observations = (f.seen ?? []).map((s) => {
    const count = (r: AuditReport) => r.matrix.find((cell) =>
      cell.vendor === event?.[1] && cell.stage === event?.[2] && cell.device === s.device)?.count ?? null;
    return {
      device: hide(s.device), step: hide(s.step), consent: hide(s.consent),
      ...(event ? { previous: count(before), current: count(now) } : {}),
    };
  });
  return { ...brief(f), title: hide(f.title), verification: {
    previousVersion: hide(before.tool.version), observations, fix: hide(f.fix),
  } };
}

export function compare(before: AuditReport, now: AuditReport): Compared {
  const out: Compared = { at: before.startedAt, url: before.url, fixed: [], open: [], fresh: [], unsure: [], notes: [] };
  const original = new URL(before.origin);
  const retest = new URL(now.origin);
  // Local test shops bind a fresh ephemeral port on each run.
  const sameSite = original.origin === retest.origin || (original.hostname === retest.hostname &&
    original.protocol === retest.protocol && ['localhost', '127.0.0.1', '[::1]'].includes(original.hostname));
  const current = new Map(now.findings.map((f) => [same(f.id), f]));
  for (const f of before.findings) {
    const item = verified(f, before, now);
    const still = current.get(same(f.id));
    if (still) { out.open.push({ ...item, ...brief(still), title: hide(still.title) }); continue; }
    const why = notComparable(f, before, now);
    // Its step was done and the event is still not there: the finding has only changed its name.
    const stage = /^shop-missing-(\w+?)-(\w+)$/.exec(f.id);
    if (sameSite && why === QUIET && stage && f.seen?.length && f.seen.every((s) => now.matrix.some((c) => c.vendor === stage[1] && c.stage === stage[2] && c.device === s.device && c.count === 0))) { out.open.push(item); continue; }
    const checks = item.verification!.observations;
    const reason = why ?? (!sameSite ? 'the origin changed, so the repair needs a comparable run'
      : checks.some((s) => s.current !== undefined && (s.current === null || s.previous === null ||
        (!/^duplicate-\w+-page(?:-|$)/.test(f.id) && s.current !== 1))) ? 'the retest did not confirm one event per action'
      : undefined);
    if (reason) out.unsure.push({ ...item, why: hide(reason) }); else out.fixed.push(item);
  }
  const old = new Set(before.findings.map((f) => same(f.id)));
  for (const f of now.findings) {
    if (old.has(same(f.id))) continue;
    const why = notComparable(f, now, before);
    out.fresh.push({ ...brief(f), ...(why && !/did not send|sent nothing|sent anything/.test(why) ? { why: 'the earlier audit did not look at this place, so it may be older' } : {}) });
  }
  if (!sameSite) out.notes.push(`The earlier audit was of ${before.origin}.`);
  if (before.tool.version !== now.tool.version) out.notes.push(`The earlier audit was made by version ${before.tool.version}, this one by ${now.tool.version}: a rule may have changed.`);
  if (before.devices.join() !== now.devices.join()) out.notes.push(`The devices differ: ${before.devices.join(', ')} before, ${now.devices.join(', ')} now.`);
  return out;
}
