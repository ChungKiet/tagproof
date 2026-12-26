import { describe, expect, it } from 'vitest';
import { globToRegex, mask, parseMoney } from '../../src/util.js';

describe('parseMoney', () => {
  it.each([
    ['$54.00', 54],
    ['Total: 1,234.50', 1234.5],
    ['54,00 €', 54],
    ['1.250.000₫', 1250000],
    ['1,250,000 VND', 1250000],
    ['-$5.10', -5.1],
    ['29', 29],
  ])('%s -> %d', (text, n) => expect(parseMoney(text)).toBe(n));

  it('returns null when there is no number', () => expect(parseMoney('Free')).toBeNull());
});

describe('helpers', () => {
  it('matches globs', () => {
    expect(globToRegex('gtm.*').test('gtm.dom')).toBe(true);
    expect(globToRegex('gtm.*').test('purchase')).toBe(false);
  });
  it('masks personal data', () => {
    expect(mask('jane.doe@example.com')).toBe('j***@example.com');
    expect(mask('0912345678')).toBe('0***'); // two characters at each end say a lot about a short name or a password
  });
});
