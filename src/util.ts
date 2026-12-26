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

/** The lines that differ between two texts, in order: `- ` only in the old one, `+ ` only in the new one. */
export function lineDiff(before: string, after: string): string[] {
  const [a, b] = [before, after].map((t) => t.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n'));
  // Length of the longest common part from line i of a and line j of b on.
  const len = Array.from({ length: a.length + 1 }, () => new Uint32Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) len[i][j] = a[i] === b[j] ? len[i + 1][j + 1] + 1 : Math.max(len[i + 1][j], len[i][j + 1]);
  const out: string[] = [];
  for (let i = 0, j = 0; i < a.length || j < b.length;) {
    if (i < a.length && j < b.length && a[i] === b[j]) { i++; j++; }
    else if (j >= b.length || (i < a.length && len[i + 1][j] >= len[i][j + 1])) out.push(`- ${a[i++]}`);
    else out.push(`+ ${b[j++]}`);
  }
  return out;
}

export function safeDecode(s: string): string {
  try {
    return decodeURIComponent(s.replace(/\+/g, ' '));
  } catch {
    return s;
  }
}

/** Says what kind of value was leaked without repeating it: of an email address its domain, of anything else one character. */
export function mask(value: string): string {
  const at = value.indexOf('@');
  if (at > 0) return `${value[0]}***${value.slice(at)}`;
  return `${value[0] ?? ''}***`;
}

// The name before the @ has 64 characters at most. Without that limit, a long text (a picture in Base64 pushed to the
// dataLayer) is read again from each of its characters, and a few megabytes take hours.
export const EMAIL_RE = /[A-Z0-9._%+-]{1,64}@[A-Z0-9.-]{1,255}\.[A-Z]{2,24}/gi;
export const firstEmail = (s: string): string | undefined => (s.includes('@') ? s.match(EMAIL_RE)?.[0] : undefined);
