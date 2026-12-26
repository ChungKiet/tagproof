/**
 * What TagProof shows, writes and sends of texts, addresses and payloads a site produced. A report is handed on, so
 * email addresses, phone numbers, names, keys and what was typed into forms are masked. What is needed to find and
 * repeat a problem (page, product, event, amount, order number, account ids) stays.
 */
import { EMAIL_RE, mask, safeDecode } from './util.js';

const EMAIL_IN_URL = /[A-Z0-9._+-]{1,64}(?:%2B[A-Z0-9._+-]{1,64}){0,5}(?:@|%40)[A-Z0-9.-]{1,255}\.[A-Z]{2,24}/gi;
/** Begins with + or 0 and has nine digits or more. The account numbers of pixels begin otherwise and are needed. */
const PHONE = /(?<![\w.+-])(?:\+|0)\d[\d ()-]{6,}\d(?![\w-])/g;
const PRIVATE_NAME = /token|key|secret|pass|auth|session|\bsid\b|code|sig|hash|e?mail|phone|tel|name|address|user|customer|order|checkout|nonce|^(gclid|gbraid|wbraid|fbclid|ttclid|msclkid|_gl)$/i;
/** Names of values that give access or name a person. `?code=LAMP1` or `?name=lamp` can be what makes the page this page. */
const PRIVATE_IN_STEP = /token|secret|pass|auth|session|\bsid\b|sig|nonce|(?:^|[_-])key$|e?mail|phone|^(gclid|gbraid|wbraid|fbclid|ttclid|msclkid|_gl)$/i;
/** Keys that are recognised by their looks, wherever they stand. */
const KEYS = /\beyJ[\w-]{6,}\.[\w-]{6,}(?:\.[\w-]*)?|\bBearer\s+[\w.~+/=-]{8,}|\bshp(?:at|ca|pa|ss)_[\w]{16,}|\b[srp]k_(?:live|test)_\w{10,}|\bAIza[\w-]{30,}|\bEAA[A-Za-z0-9]{20,}|\bgh[pousr]_\w{20,}|\bxox[abeprs]-[\w-]{10,}|\bAKIA[0-9A-Z]{16}\b/g;
/** `password: hunter2` in a sentence or an error text. */
const NAMED_KEY = /\b((?:access|refresh|session|auth|api|csrf|id)[_-]?token|api[_-]?(?:key|secret)|client[_-]?secret|password|passwd|authorization)(["']?\s*[=:]\s*["']?)(?!\*\*\*)[^\s"'&,;<>]{4,}/gi;
/** Looks made by a machine: long, with digits among letters. A slug of words has separators. */
const keyLike = (s: string) => s.length >= 20 && /^[\w=~.-]+$/.test(s) && /\d/.test(s) && /[a-z]/i.test(s) && !/^[a-z0-9]+(?:-[a-z0-9]{1,14})+$/.test(s);

const hideQuery = (query: string, step: boolean): string => query.split('&').filter(Boolean).map((pair) => {
  const [name, ...rest] = pair.split('='), value = safeDecode(rest.join('='));
  return value && (step ? PRIVATE_IN_STEP.test(safeDecode(name)) : PRIVATE_NAME.test(safeDecode(name)) || keyLike(value)) ? `${name}=***` : pair;
}).join('&');
const maskEmails = (s: string) => (!/@|%40/.test(s) ? s : s.replace(EMAIL_IN_URL, (m) => mask(safeDecode(m))));
/** The private values in the query of an address, and parts of the path that look like keys. `step`: the page must still be found with it. */
function hidePath(raw: string, step = false): string {
  const [, p, query] = /^([^?#]*)(?:\?([^#]*))?/.exec(raw)!, hash = raw.slice(raw.indexOf('#') < 0 ? raw.length : raw.indexOf('#'));
  const shown = step ? p : p.split('/').map((x) => (keyLike(safeDecode(x)) ? '***' : x)).join('/');
  return maskEmails(`${shown}${query ? `?${hideQuery(query, step)}` : ''}${/=/.test(hash) || keyLike(hash.slice(1)) ? '' : hash}`);
}

const keysOnly = (text: string) => text.replace(KEYS, '***').replace(NAMED_KEY, '$1$2***');

const withAt = (s: string) => (s.includes('@') ? s.replace(EMAIL_RE, mask) : s);
export const hide = (text: string): string => withAt(keysOnly(text
  .replace(/https?:\/\/[^\s"'<>)]+/g, hideUrl)
  .replace(/(?<=^|[\s"'(=])\/[\w~%.@:+?-][^\s"'<>)]*/g, (p) => hidePath(p))))
  .replace(PHONE, (n) => (n.replace(/\D/g, '').length >= 9 ? mask(n.trim()) : n));

export function hideUrl(raw: string): string {
  let u: URL;
  try { u = new URL(raw); } catch { return maskEmails(raw); }
  const origin = u.origin === 'null' ? u.protocol : u.origin, shown = keysOnly(hidePath(u.pathname + u.search));
  // As it was written, when there is nothing to hide in it.
  return shown === u.pathname + u.search && !u.username && !u.password && !u.hash ? raw : origin + shown;
}

/** An address as a step to repeat: private values in the query are masked, the page stays findable. */
export const hideStep = (goto: string): string => {
  const at = /^(https?:\/\/)(?:[^/?#@]*@)?([^/?#]*)/i.exec(goto);
  return keysOnly(at ? at[1] + at[2] + hidePath(goto.slice(at[0].length), true) : hidePath(goto, true));
};

/** The names of the values that `hideStep` hides. */
export const hiddenNames = (goto: string): string[] => {
  const shown = new Set((hideStep(goto).split('?')[1] ?? '').split('&'));
  return (goto.split(/[?#]/)[1] ?? '').split('&').filter((p) => p && !shown.has(p)).map((p) => p.split('=')[0]);
};

// ---------- Payloads: here the name of a field says what is in it ----------

const PERSONAL = /^(?:e?mails?|(?:user|customer|contact)?emailaddress|(?:user|customer|contact)email|em|ph|(?:user|customer|contact|mobile)?phones?(?:number)?|tel|telephone|mobile(?:number)?|fn|ln|(?:first|last|full|middle|given|family|sur|user|customer|client|billing|shipping|contact|recipient)name|(?:street|billing|shipping|home|email)?address(?:line)?\d?|street\d?|zip(?:code)?|post(?:al)?code|dob|birth(?:day|date)|dateofbirth|ssn|passw(?:or)?d|pwd|pw|pass|passphrase|(?:api|access|private|secret)key|authorization|auth|(?:set)?cookies?|(?:client)?ip(?:address)?|sess(?:ion)?|user|customer|.*(?:token|secret|password))$/;
/** Everything under these belongs to one person. */
const PERSON = new Set(['user', 'userdata', 'customer', 'customerdata', 'ud', 'billing', 'shipping', 'address', 'billingaddress', 'shippingaddress', 'advancedmatching']);
const plainName = (s: string) => s.toLowerCase().replace(/[\s_-]/g, '');
/** `ep.first_name`, `ud[em]`, `context.user.email`: the last part names the value, the ones before may name a person. */
function isPersonal(name: string): boolean {
  const parts = safeDecode(name).split(/[.[\]]+/).filter(Boolean).map(plainName);
  return PERSONAL.test(parts.at(-1) ?? '') || parts.slice(0, -1).some((p) => PERSON.has(p));
}
const isPlain = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && [Object.prototype, null].includes(Object.getPrototypeOf(v));

/** What a page or a server sent to a tool: a `Hit` or a `ServerHit`. */
interface Sent { params: unknown; items?: unknown; userData?: unknown; request: { url: string; body?: string } }

export interface Hider {
  /** Texts and addresses, at any depth. */
  <T>(v: T): T;
  /** The same for data a site sent: fields are also judged by their name, and JSON and form bodies are opened. */
  payload<T>(v: T): T;
  /** The same for a whole tracking request. */
  hit<T extends Sent>(h: T): T;
  /** Values that must not be shown, however they are written. */
  add(values: Iterable<string>): void;
}

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
/** The ways a value is written in addresses, JSON and HTML. A phone number also without its country code. */
function forms(v: string): string[] {
  const once = encodeURIComponent(v), digits = v.replace(/\D/g, '');
  const phone = digits.length >= 9 && digits.length <= 15 && /^[+\d ().-]+$/.test(v) ? [digits, digits.slice(-9)] : [];
  return [v, once, encodeURIComponent(once), once.replace(/%20/g, '+'), JSON.stringify(v).slice(1, -1), v.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;'), ...phone];
}

/** `known`: what was typed into forms, session cookies and the like, to be masked wherever it turns up. */
export function hider(known: Iterable<string> = []): Hider {
  const all = new Set<string>();
  let re: RegExp | undefined;
  const add = (values: Iterable<string>) => {
    const before = all.size;
    for (const v of values) if (v.trim().length >= 4) for (const f of forms(v.trim())) all.add(f);
    if (all.size > before) re = new RegExp([...all].sort((a, b) => b.length - a.length).map(escape).join('|'), 'gi');
  };
  const masked = (s: string) => (re ? s.replace(re, (m) => (m.search(EMAIL_RE) === 0 ? mask(m) : '***')) : s);
  const text = (s: string) => masked(/^https?:\/\/\S+$/.test(s) ? hideUrl(s) : hide(masked(s)));

  const pairs = (q: string) => q.split('&').map((pair) => {
    const at = pair.indexOf('=');
    if (at < 0) return masked(pair);
    const name = pair.slice(0, at), value = safeDecode(pair.slice(at + 1));
    const shown = !value ? value : isPersonal(name) ? '***' : body(value);
    return shown === value ? pair : `${name}=${encodeURIComponent(shown)}`;
  }).join('&');
  const isForm = (s: string) => /^[^\s=&?/{]+=[^\s]*$/.test(s);
  const body = (s: string): string => {
    const t = s.trim();
    if (/^[[{]/.test(t)) {
      try { const old = JSON.parse(t), now = walk(old, body, true); return JSON.stringify(old) === JSON.stringify(now) ? s : JSON.stringify(now); } catch { /* not JSON after all */ }
    }
    return t && t.split('\n').every((l) => isForm(l.trim())) ? s.split('\n').map(pairs).join('\n') : text(s);
  };
  /** The address of a tracking request: its query is the payload. */
  const address = (s: string) => { const at = s.indexOf('?'); return at < 0 ? text(s) : `${text(s.slice(0, at))}?${pairs(s.slice(at + 1))}`; };

  function walk(v: unknown, say: (s: string) => string, named: boolean, person = false): unknown {
    if (typeof v === 'string') return person && v ? '***' : say(v);
    if (typeof v === 'number' && person) return '***';
    if (Array.isArray(v)) return v.map((x) => walk(x, say, named, person));
    if (!isPlain(v)) return v;
    return Object.fromEntries(Object.entries(v).map(([k, x]) => [masked(k),
      walk(x, say, named, person || (named && (typeof x === 'object' ? PERSON.has(plainName(k)) || PERSONAL.test(plainName(k)) : isPersonal(k))))]));
  }
  add(known);
  const plain = <T>(v: T) => walk(v, text, false) as T;
  const payload = <T>(v: T) => walk(v, body, true) as T;
  return Object.assign(plain, { add, payload, hit: <T extends Sent>(h: T): T => ({
    ...plain(h), params: payload(h.params), ...(h.items ? { items: payload(h.items) } : {}), ...(h.userData ? { userData: walk(h.userData, body, true, true) } : {}),
    request: { ...h.request, url: address(h.request.url), ...(h.request.body ? { body: body(h.request.body) } : {}) },
  }) });
}

/** The parts of an address that must not be shown, to recognise them elsewhere: its password and the private values of its query. */
export function privateIn(raw: string): string[] {
  let u: URL;
  try { u = new URL(raw); } catch { return []; }
  return [safeDecode(u.password), ...[...u.searchParams].filter(([k, v]) => v.length >= 8 && (PRIVATE_NAME.test(k) || keyLike(v))).map(([, v]) => v)].filter(Boolean);
}
/** A cookie value that stands for one visitor or one login, and not for a setting. */
export const isSecretCookie = (v: string): boolean => v.length >= 12 && /^[^\s{}"]+$/.test(v) && /\d/.test(v) && /[a-z]/i.test(v);
