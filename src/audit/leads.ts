/**
 * Ways a visitor becomes a lead: phone and chat links, contact forms, booking pages.
 *
 * On any site the audit only does what leaves nothing behind: it clicks phone and chat links without calling, and
 * presses the send button of an EMPTY form while the browser is cut off from the site. A form is filled in and
 * sent only when the site's owner asked for it (`testLead`), once, with data that says it is a test.
 */
import type { Frame, Page } from 'playwright';
import { pause } from '../browser.js';
import type { Session } from '../runner.js';
import type { Hit } from '../types.js';
import { findClickable, type PageFacts } from './dom.js';

// ---------- What counts as a lead event ----------

const STANDARD: Record<string, RegExp> = {
  ga4: /^(generate_lead|sign_up)$/,
  meta: /^(Lead|Contact|Schedule|SubmitApplication|CompleteRegistration)$/i,
  tiktok: /^(SubmitForm|Contact|Lead|Schedule|SubmitApplication|CompleteRegistration)$/i,
};
const CUSTOM = /lead|quote|enquir|inquir|appointment|booking|booked|contact|form|submit|call|phone|whatsapp|zalo|messenger|chat/i;
const NOT_LEAD = /start|view|open|load|impression|scroll|visib|error|abandon|engage|search|filter|platform|information|performance|format|cart|checkout|product/i;
/** Sent by the tools themselves on any click or visit: proof of nothing. */
const AUTOMATIC = /^(page_?view|user_engagement|scroll|session_start|first_visit|form_start|SubscribedButtonClick|Microdata|ClickButton|Metadata|EnrichAM|remarketing)$/i;

const NOT_A_LEAD_NAME = /^(page_?view|view_\w+|add_to_\w+|begin_checkout|purchase|search|scroll|gtag\.config)$/i;
const gadsEvent = (h: Hit): string => { try { return new URL(h.request.url).searchParams.get('en') ?? new URLSearchParams(h.request.body ?? '').get('en') ?? ''; } catch { return ''; } };

/** `standard`: a documented lead event or a Google Ads conversion. `custom`: a name that says so. */
export function leadEvent(h: Hit): 'standard' | 'custom' | null {
  if (h.destination === 'datalayer' || AUTOMATIC.test(h.event)) return null;
  // Google's shop apps report page views and purchases as "conversions" too, and say so in the event name.
  if (h.destination === 'gads') return NOT_A_LEAD_NAME.test(gadsEvent(h)) ? null : 'standard';
  if (STANDARD[h.destination]?.test(h.event)) return 'standard';
  return CUSTOM.test(h.event) && !NOT_LEAD.test(h.event) ? 'custom' : null;
}
/** Did a tool learn about this click at all, under whatever name? */
export const noticed = (h: Hit): boolean => h.destination !== 'datalayer' && !AUTOMATIC.test(h.event);

/** How often one action was counted: copies with one event id, or of one conversion to several Google servers, are one. */
export function timesCounted(hits: Hit[]): number {
  if (!hits.length) return 0;
  if (hits[0].destination === 'gads') {
    const per = new Map<string, Set<string>>();
    hits.forEach((h, i) => {
      const u = new URL(h.request.url);
      const k = u.hostname + u.pathname;
      per.set(k, (per.get(k) ?? new Set()).add(String(h.params.transaction_id ?? `#${i}`)));
    });
    return Math.max(...[...per.values()].map((s) => s.size));
  }
  if (hits[0].destination === 'ga4') return hits.length;
  return new Set(hits.map((h, i) => h.eventId ?? `#${i}`)).size;
}

// ---------- What a page offers ----------

export interface LeadForm {
  /** Position among the forms of its document. */
  index: number;
  kind: string | null;
  fields: number;
  required: number;
  /** Position of the send button inside the form, or -1. */
  submit: number;
  submitText: string;
  /** A puzzle that only a person may solve. */
  captcha: boolean;
  /** Selector of the iframe the form sits in. */
  frame?: string;
  score: number;
}

export interface PageLeads { forms: LeadForm[]; booking: string[]; callTracking: string | null }

const FRAME_KIND: [RegExp, string][] = [
  [/leadconnectorhq\.com|msgsndr\.com|gohighlevel\.com/, 'GoHighLevel'], [/hsforms\.(net|com)|hubspot/, 'HubSpot'], [/typeform\.com/, 'Typeform'],
  [/jotform\.com/, 'Jotform'], [/docs\.google\.com\/forms|forms\.gle/, 'Google Forms'], [/tally\.so/, 'Tally'], [/pardot\.com/, 'Pardot'],
];
const BOOKING: [RegExp, string][] = [
  [/calendly\.com\/[^/]+/, 'Calendly'], [/(^|[/.])cal\.com\/[^/]+/, 'Cal.com'], [/acuityscheduling\.com|\.as\.me/, 'Acuity'], [/meetings[\w-]*\.hubspot\.com/, 'HubSpot Meetings'],
  [/leadconnectorhq\.com\/widget\/(booking|group)/, 'GoHighLevel calendar'], [/setmore\.com/, 'Setmore'], [/simplybook\./, 'SimplyBook'], [/youcanbook\.me/, 'YouCanBookMe'],
  [/tidycal\.com/, 'TidyCal'], [/zocdoc\.com/, 'Zocdoc'], [/booksy\.com/, 'Booksy'], [/squareup\.com\/appointments|book\.squareup\.com/, 'Square Appointments'], [/(^|[/.])opentable\./, 'OpenTable'],
];
const CALL_TRACKING: [RegExp, string][] = [
  [/callrail\.com/, 'CallRail'], [/calltrackingmetrics\.com|tctm\.co/, 'CallTrackingMetrics'], [/whatconverts\.com/, 'WhatConverts'], [/invoca\.net/, 'Invoca'],
  [/ringba\.com/, 'Ringba'], [/infinity-tracking\.(net|com)/, 'Infinity'], [/marchex\.io/, 'Marchex'], [/delacon/, 'Delacon'],
];
const named = (list: [RegExp, string][], url: string) => list.find(([re]) => re.test(url))?.[1] ?? null;

/** Runs in the page. Forms that ask for a way to reach the person: not search, sign-in, cart or a bare newsletter box. */
function readForms(): LeadForm[] {
  const shown = (el: Element) => { const r = el.getBoundingClientRect(); return r.width > 1 && r.height > 1 && ((el as HTMLElement).checkVisibility?.({ checkVisibilityCSS: true } as CheckVisibilityOptions) ?? true); };
  const out: LeadForm[] = [];
  [...document.querySelectorAll('form')].forEach((f, index) => {
    const inputs = [...f.querySelectorAll<HTMLInputElement>('input, textarea, select')].filter((e) => shown(e) && !/^(hidden|submit|button|image|reset)$/.test(e.type));
    const says = (e: HTMLInputElement) => `${e.type} ${e.name} ${e.id} ${e.placeholder ?? ''} ${e.autocomplete ?? ''} ${e.getAttribute('aria-label') ?? ''} ${e.labels?.[0]?.textContent ?? ''}`;
    const typed = inputs.filter((e) => !/^(checkbox|radio)$/.test(e.type));
    if (inputs.some((e) => e.type === 'password' || e.type === 'search' || /^cc-/.test(e.autocomplete ?? '')) || f.getAttribute('role') === 'search') return;
    if (/cart|checkout|basket|login|search|comment/i.test(`${f.getAttribute('action') ?? ''} ${f.id} ${f.className}`)) return;
    const mail = typed.some((e) => e.type === 'email' || /e-?mail/i.test(says(e)));
    const phone = typed.some((e) => e.type === 'tel' || /phone|mobile|\btel\b|điện thoại|telefon|téléphone|teléfono/i.test(says(e)));
    if ((!mail && !phone) || typed.length < 2) return;
    const buttons = [...f.querySelectorAll('button:not([type]), button[type=submit], input[type=submit], input[type=image]')];
    const submit = buttons.findIndex(shown);
    const b = buttons[submit] as HTMLInputElement | undefined;
    const c = `${f.className} ${f.id} ${f.parentElement?.className ?? ''}`;
    const kind = /wpcf7/.test(c) ? 'Contact Form 7' : /wpforms/.test(c) ? 'WPForms' : /gform/.test(c) ? 'Gravity Forms' : /elementor-form/.test(c) ? 'Elementor' : /hs-form|hsForm/.test(c) ? 'HubSpot'
      : /fluentform|frm-fluent/.test(c) ? 'Fluent Forms' : /nf-form/.test(c) ? 'Ninja Forms' : /formidable|frm-show-form/.test(c) ? 'Formidable' : /w-form/.test(c) ? 'Webflow' : null;
    out.push({
      index, kind, fields: typed.length, submit, submitText: ((b?.innerText || b?.value) ?? '').replace(/\s+/g, ' ').trim().slice(0, 60),
      required: inputs.filter((e) => e.required || e.getAttribute('aria-required') === 'true').length,
      captcha: !!f.querySelector('.g-recaptcha:not([data-size=invisible]), .h-captcha, .cf-turnstile, iframe[src*="recaptcha/api2/anchor"]:not([src*="size=invisible"]), iframe[src*="hcaptcha.com"], iframe[src*="challenges.cloudflare.com"], [name*="captcha" i]:not([type=hidden]):not(textarea)'),
      score: typed.length + (mail ? 2 : 0) + (phone ? 2 : 0) + (f.querySelector('textarea') ? 3 : 0),
    });
  });
  return out.sort((a, b) => b.score - a.score);
}

export async function readLeads(page: Page): Promise<PageLeads> {
  const forms: LeadForm[] = await page.evaluate(readForms).catch(() => []);
  const urls: string[] = await page.evaluate(() => [
    ...[...document.querySelectorAll('a[href], iframe[src], [data-url], [data-cal-link]')].map((e) => (e as HTMLAnchorElement).href || (e as HTMLIFrameElement).src || e.getAttribute('data-url') || (e.hasAttribute('data-cal-link') ? 'https://cal.com/x' : '')),
  ]).catch(() => []);
  const scripts: string[] = await page.evaluate(() => [...[...document.scripts].map((s) => s.src), ...('_googWcmGet' in window || '_googWcmImpl' in window ? ['google-forwarding'] : [])]).catch(() => []);
  for (const frame of page.frames()) {
    if (frame === page.mainFrame()) continue;
    const kind = named(FRAME_KIND, frame.url());
    if (!kind || named(BOOKING, frame.url())) continue;
    const el = await frame.frameElement().catch(() => null);
    if (!el || !(await el.isVisible().catch(() => false))) continue;
    const at = await el.evaluate((e) => [...document.querySelectorAll('iframe')].indexOf(e as HTMLIFrameElement)).catch(() => -1);
    if (at < 0) continue;
    const inside: LeadForm[] = await frame.evaluate(readForms).catch(() => []);
    // Typeform and Google Forms are pages of their own rather than one <form>: named, not used.
    if (!inside.length) forms.push({ index: -1, kind, fields: 0, required: 0, submit: -1, submitText: '', captcha: false, frame: `iframe >> nth=${at}`, score: 1 });
    else forms.push({ ...inside[0], kind, frame: `iframe >> nth=${at}` });
  }
  return {
    forms: forms.sort((a, b) => b.score - a.score),
    booking: [...new Set(urls.map((u) => named(BOOKING, u)).filter((x): x is string => !!x))],
    callTracking: scripts.includes('google-forwarding') ? 'a Google forwarding number' : scripts.map((s) => named(CALL_TRACKING, s)).find(Boolean) ?? null,
  };
}

const CONTACT = /contact|(get|request|free)-?(a-)?(free-)?(quote|estimate)|quote|estimate|book(ing)?s?\b|appointment|schedule|consultation|enquir|inquir|request-a|kontakt|contacto|contato|contatti|rendez-vous|devis|termin|lien-?he|dat-?lich|bao-?gia/i;
const CONTACT_TEXT = /^(contact|get in touch|(get|request) (a |your |an )?(free )?(quote|estimate|appointment|consultation|demo)|book\b|schedule\b|liên hệ|đặt lịch|báo giá|kontakt|contacto|contato|contatti|nous contacter|termin)/i;
/** The page most likely to have the form. */
export function contactPath(links: PageFacts['links'], home: string): string | undefined {
  const ranked = links.map((l) => {
    const u = new URL(l.href);
    const p = u.pathname + u.search;
    const last = u.pathname.replace(/\/$/, '').split('/').pop() ?? '';
    let score = 0;
    if (CONTACT_TEXT.test(l.text)) score += 3;
    if (CONTACT.test(last)) score += 3;
    if (/contact|kontakt|contacto|contato|contatti|lien-?he/i.test(last)) score += 2;
    if (/\/(blogs?|news|products?|collections?|category|tags?|careers?|jobs?)\//i.test(u.pathname) || /\.(pdf|docx?|jpe?g|png)$/i.test(u.pathname)) score -= 6;
    return { p, score, depth: u.pathname.split('/').length };
  }).filter((x) => x.score >= 3 && x.p !== home);
  return ranked.sort((a, b) => b.score - a.score || a.depth - b.depth)[0]?.p;
}

// ---------- Clicks ----------

const PHONE = ['a[href^="tel:"]'];
const CHAT = ['a[href*="wa.me/"]', 'a[href*="api.whatsapp.com/send"]', 'a[href*="zalo.me/"]', 'a[href*="m.me/"]'];

export async function findContactLink(page: Page, what: 'phone' | 'chat'): Promise<string | null> {
  const c = await page.evaluate(findClickable, { known: what === 'phone' ? PHONE : CHAT }).catch(() => null);
  return c?.selector ?? null;
}

/** Let the tags on the page see the click, then stop it from dialling or opening the chat. */
export const holdContactLinks = (page: Page): Promise<void> => page.evaluate(() => {
  window.addEventListener('click', (e) => {
    const a = (e.composedPath().find((x) => x instanceof HTMLAnchorElement)) as HTMLAnchorElement | undefined;
    if (a && /^(tel:|https?:\/\/(wa\.me|api\.whatsapp\.com|zalo\.me|m\.me)\/)/.test(a.href)) e.preventDefault();
  });
}).catch(() => undefined);

// ---------- Forms ----------

const inFrame = (f: LeadForm) => (f.frame ? `${f.frame} >> internal:control=enter-frame >> ` : '');
export const formSelector = (f: LeadForm) => `${inFrame(f)}form >> nth=${f.index}`;
export const submitSelector = (f: LeadForm) => `${formSelector(f)} >> :is(button:not([type]), button[type=submit], input[type=submit], input[type=image]) >> nth=${f.submit}`;

export const TEST_LEAD = {
  first: 'TagProof', last: 'Test', name: 'TagProof Test', email: 'tagproof-test@example.com', phone: '2025550147', company: 'TagProof Test',
  message: 'This is a test enquiry sent by TagProof to check the tracking of this form. Please ignore it.',
};

interface Field { n: number; tag: string; type: string; says: string; required: boolean; options: string[]; checked: boolean; group: string; value: string }

/** What a person would type into each field, from its type and what is written next to it. */
export function answerFor(f: Pick<Field, 'tag' | 'type' | 'says' | 'required' | 'options'>): string | null {
  const s = f.says.toLowerCase();
  if (f.tag === 'select') return f.options[0] ?? null;
  if (f.type === 'email' || /e-?mail/.test(s)) return TEST_LEAD.email;
  if (f.type === 'tel' || /phone|mobile|\btel\b|điện thoại|telefon|téléphone|teléfono|sđt/.test(s)) return TEST_LEAD.phone;
  if (f.tag === 'textarea' || /message|comment|how can we|nội dung|lời nhắn|nachricht/.test(s)) return TEST_LEAD.message;
  if (/first.?name|given.?name|vorname|prénom/.test(s)) return TEST_LEAD.first;
  if (/last.?name|sur.?name|family.?name|nachname/.test(s)) return TEST_LEAD.last;
  if (/company|organi[sz]ation|business|công ty|firma/.test(s)) return TEST_LEAD.company;
  if (/name|họ tên|họ và tên/.test(s)) return TEST_LEAD.name;
  if (!f.required) return null;
  if (f.type === 'number' || f.type === 'range') return '1';
  if (f.type === 'date') return new Date(Date.now() + 7 * 86_400_000).toISOString().slice(0, 10);
  if (f.type === 'time') return '10:00';
  if (f.type === 'url') return 'https://example.com';
  if (/zip|postal|postcode/.test(s)) return '10001';
  return /^(file|color|month|week|datetime-local)$/.test(f.type) ? null : 'Test';
}

/** Fill in the form as a test. Returns why it cannot be sent, or null when it is ready. */
export async function fillForm(s: Session, f: LeadForm): Promise<string | null> {
  if (f.index < 0 || f.submit < 0) return 'the form has no send button TagProof can use';
  if (f.captcha) return 'the form asks to prove that a person is using it, and TagProof does not get around that';
  const form = s.page.locator(formSelector(f)).first();
  const all = 'input, textarea, select';
  const fields: Field[] = await form.evaluate((el, q) => [...el.querySelectorAll<HTMLInputElement>(q)].map((e, n) => {
    const r = e.getBoundingClientRect();
    // A styled checkbox is often hidden behind its label.
    const box = /^(checkbox|radio)$/.test(e.type);
    const seen = (r.width > 1 && r.height > 1) || (box && !!e.labels?.[0] && e.labels[0].getBoundingClientRect().width > 1);
    return {
      n, tag: e.tagName.toLowerCase(), type: seen && !e.disabled && !e.readOnly ? e.type : 'hidden', required: e.required || e.getAttribute('aria-required') === 'true', checked: e.checked, group: e.name, value: e.value,
      says: `${e.name} ${e.id} ${e.placeholder ?? ''} ${e.autocomplete ?? ''} ${e.getAttribute('aria-label') ?? ''} ${e.labels?.[0]?.textContent ?? ''}`.slice(0, 300),
      options: e instanceof HTMLSelectElement ? [...(e as unknown as HTMLSelectElement).options].filter((o) => o.value && !o.disabled).map((o) => o.value) : [],
    };
  }), all).catch(() => []);
  const groups = new Set<string>();
  for (const x of fields) {
    if (/^(hidden|submit|button|image|reset)$/.test(x.type)) continue;
    const at = form.locator(`:is(${all})`).nth(x.n);
    if (x.type === 'checkbox' || x.type === 'radio') {
      const taken = groups.has(x.group) || fields.some((y) => y.group === x.group && y.checked && y.type === x.type);
      if (!x.required || taken) continue;
      groups.add(x.group);
      await at.check({ timeout: 2000, force: true }).catch(() => undefined);
      continue;
    }
    const v = answerFor(x);
    if (v === null) { if (x.required && !x.value) return `the form needs something TagProof cannot give (${x.type})`; continue; }
    if (x.tag === 'select') { if (x.required || !x.value) await at.selectOption(v, { timeout: 2000 }).catch(() => undefined); } else await at.fill(v, { timeout: 3000 }).catch(() => undefined);
  }
  s.sensitiveValues.push(TEST_LEAD.email);
  return null;
}

const THANKS = 'thank you|thanks|has been (sent|received|submitted)|was sent|successfully|we( will|\'ll|’ll) (be in touch|contact|get back|reply|call)|message sent|received your|cảm ơn|thành công|danke|vielen dank|merci|gracias|obrigad|grazie|bedankt|dziękuj|tack för';

export type Sent = 'yes' | 'unclear';
/** Remembers the page before sending, and says afterwards whether the site confirmed the message. */
export async function watchForThanks(s: Session, f: LeadForm): Promise<() => Promise<{ sent: Sent; moved: boolean }>> {
  const frames = () => [s.page.mainFrame() as Frame, ...s.page.frames().filter((x) => x !== s.page.mainFrame())];
  const count = async () => {
    let n = 0;
    for (const fr of frames()) n += await fr.evaluate((re) => ((document.body?.innerText ?? '').match(new RegExp(re, 'giu')) ?? []).length, THANKS).catch(() => 0);
    return n;
  };
  const path = () => { const u = new URL(s.page.url()); return u.origin + u.pathname; };
  const before = { n: await count(), url: path() };
  return async () => {
    const moved = path() !== before.url;
    for (let i = 0; i < 6; i++) {
      if ((await count()) > before.n) return { sent: 'yes', moved };
      // A new address without the form on it is a thank-you page in a language TagProof does not read.
      if (moved && !f.frame && !(await s.page.evaluate(readForms).catch(() => [f])).length) return { sent: 'yes', moved };
      await pause(700);
    }
    return { sent: 'unclear', moved };
  };
}
