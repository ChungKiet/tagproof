/**
 * Read a price shown on a page: "$54.00", "54,00 €", "1.250.000₫", "Total: 1,234.50".
 * A 3-digit group after the last separator is treated as thousands, anything else as decimals.
 */
export function parseMoney(text: string): number | null {
  const negative = /-\s*[^\d\s]{0,3}\d/.test(text);
  const s = text.replace(/[^\d.,]/g, '');
  if (!/\d/.test(s)) return null;
  const dec = Math.max(s.lastIndexOf('.'), s.lastIndexOf(','));
  let normalised: string;
  if (dec >= 0 && s.length - dec - 1 !== 3) {
    normalised = s.slice(0, dec).replace(/[.,]/g, '') + '.' + s.slice(dec + 1);
  } else {
    normalised = s.replace(/[.,]/g, '');
  }
  const n = Number(normalised);
  if (Number.isNaN(n)) return null;
  return negative ? -n : n;
}

export function globToRegex(glob: string): RegExp {
  const escaped = glob.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.');
  return new RegExp(`^${escaped}$`);
}

export function safeDecode(s: string): string {
  try {
    return decodeURIComponent(s.replace(/\+/g, ' '));
  } catch {
    return s;
  }
}

/** Show enough of a leaked value to recognise it, without repeating it in full in the report. */
export function mask(value: string): string {
  const at = value.indexOf('@');
  if (at > 0) return `${value[0]}***${value.slice(at)}`;
  if (value.length <= 4) return '****';
  return `${value.slice(0, 2)}***${value.slice(-2)}`;
}

export const EMAIL_RE = /[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}/gi;
