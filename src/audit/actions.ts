import type { Page } from 'playwright';
import type { Session } from '../runner.js';
import type { Hit } from '../types.js';
import { VENDOR_NAME } from '../vendors.js';
import type { LeadChannel } from './types.js';

// Keep a small vocabulary. Page text, target URLs and arbitrary event parameters
// must never become part of the report just because they appeared on a button.
const choices = [
  ['demo', 'Try interactive demo', 'demo_click', /^(?:(?:try|view|open|explore|watch)(?: a| the| our)? (?:interactive )?demo|interactive demo|thu demo|xem demo)$/],
  ['request', 'Request a demo', 'live_demo_open', /^(?:(?:request|book|schedule|get)(?: a| your)? (?:live |free |product )?demo|dat lich demo|yeu cau demo)$/],
  ['signup', 'Sign up', 'signup_click', /^(?:sign up(?: for free)?|start free|create (?:an |your )?account|register|dang ky(?: mien phi)?)$/],
  ['trial', 'Start a trial', 'trial_click', /^(?:(?:start|try)(?: a| your)? (?:free )?trial|try (?:it )?for free|dung thu(?: mien phi)?)$/],
  ['contact', 'Contact the team', 'contact_click', /^(?:contact us|contact sales|talk to (?:us|sales)|get in touch|lien he(?: ngay)?)$/],
  ['quote', 'Get a quote', 'quote_click', /^(?:(?:get|request)(?: a| your)? (?:free )?(?:quote|estimate)|nhan bao gia|yeu cau bao gia)$/],
  ['book', 'Book an appointment', 'booking_click', /^(?:(?:book|schedule)(?: an?| your)? (?:appointment|call|consultation)|book now|dat lich(?: hen)?)$/],
  ['start', 'Get started', 'get_started_click', /^(?:get started|bat dau)$/],
] as const;
type Kind = typeof choices[number][0];
export interface Button {
  kind: Kind;
  label: string;
  suggested: string;
  device: string;
  status: 'seen' | 'review' | 'unseen' | 'untested';
  detail: string;
}
export interface SiteProfile { type: string; reason: string; buttons: Button[] }

export function siteProfile(shop: boolean, buttons: Button[], leads: LeadChannel[]): SiteProfile {
  const has = (...kinds: Kind[]) => buttons.some(b => kinds.includes(b.kind));
  if (shop) return { type: 'Online shop', reason: 'Product or cart controls were detected.', buttons };
  if (has('demo', 'request') && has('signup', 'trial') || has('trial') && has('signup'))
    return { type: 'Software / SaaS', reason: 'The page offers a product demo or trial alongside account access.', buttons };
  if (has('quote', 'book') || leads.some(l => l.kind === 'booking' || l.kind === 'form' || l.kind === 'phone'))
    return { type: 'Service business', reason: 'Visitors can enquire, call or arrange a booking.', buttons };
  if (buttons.length) return { type: 'Landing page', reason: 'The page invites visitors to take a specific action.', buttons };
  return { type: 'General website', reason: 'There was too little evidence for a more specific type.', buttons };
}

const selector = 'a[href],button[type="button"]';
async function candidates(page: Page) {
  const controls = await page.locator(selector).evaluateAll(nodes => nodes.slice(0, 300).flatMap((node, index) => {
    if (!(node instanceof HTMLElement) || node.closest('form,[hidden],[inert],[aria-hidden="true"],[aria-disabled="true"]') ||
        node.matches(':disabled,[download],[form],[ping]') || !node.checkVisibility({ visibilityProperty: true, opacityProperty: true }) ||
        !node.getClientRects().length) return [];
    if (node instanceof HTMLAnchorElement && !/^https?:$/.test(node.protocol)) return [];
    const text = (node.innerText.trim() || node.getAttribute('aria-label') || '').slice(0, 80);
    return [{ index, text }];
  })).catch(() => []);
  const result = new Map<Kind, { index: number; label: string; suggested: string }>();
  for (const { index, text } of controls) {
    const normalized = text.toLowerCase().normalize('NFD').replace(/\p{M}/gu, '').replace(/đ/g, 'd')
      .replace(/[→↗›»!]+$/u, '').trim().replace(/\s+/g, ' ');
    const match = choices.find(c => c[3].test(normalized));
    if (match && !result.has(match[0])) result.set(match[0], { index, label: text.trim(), suggested: match[2] });
  }
  return result;
}

export async function detectButtons(page: Page, device: string): Promise<Button[]> {
  return [...await candidates(page)].slice(0, 4).map(([kind, { label, suggested }]) => ({
    kind, label, device, suggested, status: 'untested', detail: 'The button was visible, but a click could not be verified.',
  }));
}

export function signal(button: Button, hits: Hit[]): Pick<Button, 'status' | 'detail'> {
  const vendor = hits.filter(h => h.destination !== 'datalayer');
  const success = vendor.find(h => /^(sign_up|generate_lead|Lead|CompleteRegistration|purchase|Purchase)$/i.test(h.event));
  if (success) return { status: 'review', detail: 'A conversion event appeared during the click. Check that it waits for a successful submission.' };
  const direct = vendor.filter(h => [button.suggested, button.kind + '_click'].includes(h.event.toLowerCase()));
  if (direct.length) {
    const names = [...new Set(direct.map(h => VENDOR_NAME[h.destination] + ' · ' + h.event))];
    return { status: 'seen', detail: names.join(', ') };
  }
  if (hits.some(h => h.destination === 'datalayer' && /click|demo|trial|signup|contact|booking|quote/i.test(h.event)))
    return { status: 'review', detail: 'A local data layer event appeared. Check whether a tag sends it to analytics.' };
  if (vendor.some(h => !/^(page_view|PageView|user_engagement|scroll|session_start)$/i.test(h.event)))
    return { status: 'review', detail: 'Other events appeared. Check which one belongs to this button.' };
  return { status: 'unseen', detail: 'No matching browser event appeared. Check the tag and any server tracking.' };
}

// Only in a throwaway context. Keep it sealed until close, including delayed callbacks.
// Re-read the controls before each click and never follow a link or submit a form.
export async function probeButtons(s: Session, buttons: Button[], path: string, accept: string | undefined, wait: number): Promise<Hit[]> {
  const observed: Hit[] = [];
  try {
    const page = s.page;
    await page.context().routeWebSocket('**/*', ws => ws.close());
    if (!(await s.perform({ goto: path, expect: [], expect_none: [] })).ok) return observed;
    if (accept && !(await s.perform({ click: accept, consent: 'granted', expect: [], expect_none: [] })).ok) return observed;
    await s.seal();
    await page.context().setOffline(true);
    await page.evaluate(() => {
      window.addEventListener('click', e => e.preventDefault(), true);
      window.addEventListener('submit', e => e.preventDefault(), true);
    });
    const url = page.url();
    for (const button of buttons) {
      if (page.url() !== url || s.runaway) break;
      const match = (await candidates(page)).get(button.kind);
      if (!match || match.label !== button.label) continue;
      const target = page.locator(selector).nth(match.index);
      // Skip a control if the page has replaced or relabelled it since discovery.
      const element = await target.elementHandle({ timeout: 800 }).catch(() => null);
      if (!element || !(await element.evaluate((e, label) =>
        e instanceof HTMLElement && (e.innerText.trim() || e.getAttribute('aria-label')?.trim()) === label &&
        !e.closest('form,[inert],[hidden]') && !e.matches('[download],[form],[ping]'), match.label))) continue;
      const start = s.hits.length;
      try {
        await element.click({ timeout: 1500, noWaitAfter: true });
        await page.waitForTimeout(wait);
        const hits = s.hits.slice(start);
        observed.push(...hits);
        Object.assign(button, signal(button, hits));
      } catch { /* An overlay or navigation blocked this test. Keep it untested. */ }
    }
  } catch { /* Optional observations cannot invalidate the main visit. */ }
  finally { await s.close(); }
  return observed;
}
