/** One finding as a ticket for the person who looks after the tags: complete without the report, and safe to pass on. */
import { EVENTS, STAGES, type FunnelStage, type ShopVendor } from './events.js';
import { AREAS, type AuditFinding, type AuditReport } from './types.js';
import { hide } from '../hide.js';
import { VENDOR_NAME } from '../vendors.js';

const LEAD = 'One event for each enquiry that the site has accepted, once per account.';
/** What a right site does, by the beginning of the rule. The first match counts. */
const EXPECTED: [RegExp, string][] = [
  [/^consent-before/, 'Before the visitor answers the cookie banner, no tool receives data and no tracking cookie is stored. Google tags may only send with consent denied (gcs=G100).'],
  [/^consent-after-reject/, 'After a refusal no tool receives data as if the visitor had agreed. Google tags may only send with consent denied (gcs=G100).'],
  [/^cookies-after-reject/, 'After a refusal no tracking cookie is left in the browser.'],
  [/^no-reject/, 'The first screen of the banner has a button to refuse, as easy to use as the one to accept.'],
  [/^consent-not-updated/, 'After accepting, Google tags report consent as granted (gcs=G111), also on the pages that follow.'],
  [/^banner-device/, 'The cookie banner appears on every device.'],
  [/^no-banner/, 'Visitors from places where consent comes first see a cookie banner, and nothing tracks them before they answer.'],
  [/^silent/, 'After consent the tool receives at least one page view for each page opened.'],
  [/^no-tracking/, 'If statistics are wanted: a page view for each page opened.'],
  [/^policy-blocks/, 'The browser lets the tool load and send its data, or the code of the tool is gone.'],
  [/^lead-on-open/, 'Opening a page sends no lead and no conversion.'],
  [/^lead-click/, 'A click on the phone number or the chat link sends one event to the tools in use.'],
  [/^lead-empty-form/, 'A form that was refused sends no lead.'],
  [/^lead-(missing|double)/, LEAD],
  [/^lead-again/, 'Opening the thank-you page again sends no new lead.'],
  [/^(lead-email|crawl-pii_leak)/, 'No request to a tool contains a readable email address.'],
  [/^crawl-pii_in_url/, 'No page address contains an email address.'],
  [/^false-add/, 'The event is sent once, at the moment a product is added to the cart, and not on the way to the checkout.'],
  [/^params-/, 'Each shop event names its product (with an id or a name) and carries a numeric value and a three-letter currency code.'],
  [/^tools-disagree/, 'For one step, every tool receives the same value and the same currency.'],
  [/^universal-analytics/, 'No request goes to Universal Analytics.'],
  [/^crawl-(no_tracking|container_missing)/, 'Every kind of page loads the same tags.'],
  [/^crawl-unexpected_container/, 'Only containers that are in use are loaded.'],
  [/^crawl-loaded_twice/, 'Each tag library is loaded once per page.'],
  [/^crawl-page_reloads/, 'Each page loads once.'],
  [/^crawl-ga4_id_drift/, 'All pages send to the GA4 property the reports are read from.'],
  [/^crawl-(no_page_view|duplicate_page_view)/, 'Opening a page sends one page view to each account.'],
  [/^crawl-consent_banner_missing/, 'The cookie banner appears on every page a visitor can land on.'],
  [/^crawl-http_error/, 'The page opens, or its old address leads to one that does.'],
];

/** What should have happened. Undefined for a rule nobody has described. */
export function expected(id: string): string | undefined {
  const shop = /^shop-(?:none|missing)-(ga4|meta|tiktok)(?:-(\w+))?/.exec(id);
  if (shop) {
    const vendor = shop[1] as ShopVendor, stage = STAGES.find((s) => s.stage === shop[2]);
    if (stage) return `${VENDOR_NAME[vendor]} receives ${EVENTS[vendor][stage.stage]} once when a visitor ${stage.action}, on every device.`;
    return `${VENDOR_NAME[vendor]} receives ${STAGES.filter((s) => s.stage !== 'page').map((s) => EVENTS[vendor][s.stage]).join(', ')}, each once at its step.`;
  }
  const twice = /^duplicate-(\w+?)-(page|product|add_to_cart|checkout)/.exec(id);
  if (twice) return `One action by the visitor sends the event "${STAGES.find((s) => s.stage === (twice[2] as FunnelStage))!.label.toLowerCase()}" once to each account.`;
  return EXPECTED.find(([re]) => re.test(id))?.[1];
}

const and = (xs: string[]) => (xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`);
const uniq = <T>(xs: T[]) => [...new Set(xs)];

/** The way to the first place where it was seen, step by step. */
export function repro(f: AuditFinding, r: AuditReport): string[] {
  const s = f.seen?.[0];
  if (!s) return [`Open ${r.url} in a private window.`];
  if (!s.n) return [`Open ${s.url} in a private window${s.device === 'computer' ? '' : ` on a ${s.device}`}.`];
  const steps = r.visits.find((v) => v.name === s.visit && v.device === s.device)?.steps.slice(0, s.n) ?? [];
  return [`Open ${r.url} in a private window on a ${s.device}.`, ...steps.slice(1).map((x) => `${x.name}${x.action?.goto ? ` (${x.url})` : ''}.`)];
}

/** Without the step nothing is closed: an audit that did not get there proves nothing. */
export function closeWhen(f: AuditFinding, r: AuditReport): string {
  const devices = uniq((f.seen ?? []).map((s) => s.device)), last = f.seen?.[0];
  const step = last && last.n && last.n > 1 ? `the audit got to "${last.step}"` : 'the audit opened the same page';
  return `A new audit of ${r.origin}${r.product && last?.n ? ` with the product ${r.product.path}` : ''} no longer lists the rule ${f.id}, and ${step}${devices.length ? ` on the ${and(devices)}` : ''}. If it did not get there, this stays open.`;
}

export function ticket(f: AuditFinding, r: AuditReport): string {
  const check = f.certainty === 'check', kind = f.severity === 'error' ? 'Fix' : check ? 'Check' : 'Improve';
  const where = uniq((f.seen ?? []).map((s) => `${s.step} (${s.visit.toLowerCase()}, ${s.device}; cookies: ${s.consent.toLowerCase()})`));
  return hide([
    `[${kind}] ${f.title}`, '',
    `Site: ${r.origin}`, `Area: ${AREAS[f.area].name}`, `Rule: ${f.id}`, `Seen: ${r.startedAt.slice(0, 16).replace('T', ' ')} UTC, TagProof ${r.tool.version}`,
    ...(check ? ['', 'NOT PROVEN. Check first:', f.verify] : []),
    '', 'Expected:', expected(f.id) ?? 'The opposite of what is described below.',
    '', 'Actual:', f.what, ...f.evidence.map((e) => `- ${e}`),
    ...(where.length ? ['', 'Where:', ...where.map((w) => `- ${w}`)] : []),
    '', 'Steps to repeat:', ...[...repro(f, r), ...(check ? [] : [f.verify])].map((s, i) => `${i + 1}. ${s}`),
    '', check ? 'If it is true:' : 'How to fix:', f.fix,
    '', 'Close when:', closeWhen(f, r),
  ].join('\n'));
}
