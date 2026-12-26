/**
 * What a report shows of texts and addresses a site produced. A report is shared, so email addresses, phone
 * numbers and keys in addresses are masked. What is needed to repeat a step (product, page) stays.
 */
import { EMAIL_RE, mask, safeDecode } from './util.js';

const EMAIL_IN_URL = /[A-Z0-9._+-]+(?:%2B[A-Z0-9._+-]+)*(?:@|%40)[A-Z0-9.-]+\.[A-Z]{2,}/gi;
/** Begins with + or 0 and has nine digits or more. The account numbers of pixels begin otherwise and are needed. */
const PHONE = /(?<![\w.+-])(?:\+|0)\d[\d ()-]{6,}\d(?![\w-])/g;
const PRIVATE_NAME = /token|key|secret|pass|auth|session|\bsid\b|code|sig|hash|e?mail|phone|tel|name|address|user|customer|order|checkout|nonce|^(gclid|gbraid|wbraid|fbclid|ttclid|msclkid|_gl)$/i;
/** Looks made by a machine: long, with digits among letters. A slug of words has separators. */
const keyLike = (s: string) => s.length >= 20 && /^[\w=~.-]+$/.test(s) && /\d/.test(s) && /[a-z]/i.test(s) && !/^[a-z0-9]+(?:-[a-z0-9]{1,14})+$/.test(s);

export const hide = (text: string): string => text
  .replace(/https?:\/\/[^\s"'<>)]+/g, hideUrl)
  .replace(EMAIL_RE, mask)
  .replace(PHONE, (n) => (n.replace(/\D/g, '').length >= 9 ? mask(n.trim()) : n));

export function hideUrl(raw: string): string {
  let u: URL;
  try { u = new URL(raw); } catch { return raw.replace(EMAIL_IN_URL, (m) => mask(safeDecode(m))); }
  const path = u.pathname.split('/').map((p) => (keyLike(safeDecode(p)) ? '***' : p)).join('/');
  const query = u.search.slice(1).split('&').filter(Boolean).map((pair) => {
    const [name, ...rest] = pair.split('='), value = safeDecode(rest.join('='));
    return value && (PRIVATE_NAME.test(safeDecode(name)) || keyLike(value)) ? `${name}=***` : pair;
  }).join('&');
  return `${u.origin === 'null' ? u.protocol : u.origin}${path}${query ? `?${query}` : ''}`.replace(EMAIL_IN_URL, (m) => mask(safeDecode(m)));
}
