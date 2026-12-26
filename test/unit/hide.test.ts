/** A report is handed over: what it repeats from a site must not carry personal data or keys, and must still say where to look. */
import { describe, expect, it } from 'vitest';
import { hide, hideUrl } from '../../src/hide.js';

describe('masked addresses and texts', () => {
  it('keeps what is needed to repeat a step', () => {
    for (const u of ['https://a.example/', 'https://a.example/products/blue-shirt-2024-long-sleeve-cotton?variant=41234567890123', 'https://a.example/product.html?id=p1', 'https://a.example/?p=123&utm_source=news']) expect(hideUrl(u)).toBe(u);
  });
  it('masks email addresses, private parameters and keys', () => {
    expect(hideUrl('https://a.example/thanks?email=jane.doe%40mail.example&id=7')).toBe('https://a.example/thanks?email=***&id=7');
    expect(hideUrl('https://a.example/u/jane.doe@mail.example/x')).not.toContain('jane.doe');
    expect(hideUrl('https://a.example/?q=jane%2Bshop%40mail.example')).not.toMatch(/jane/);
    expect(hideUrl('https://a.example/checkouts/cn/Z2NwLXVzLWVhc3QxOjAxSkFCQ0RFRkc5?_auth=abc')).toBe('https://a.example/checkouts/cn/***?_auth=***');
    expect(hideUrl('https://a.example/?ref=eyJhbGciOiJIUzI1NiJ9.e30')).toBe('https://a.example/?ref=***');
    expect(hideUrl('https://user:pw@a.example/#token=1')).toBe('https://a.example/');
  });
  it('masks inside sentences, and leaves account numbers and amounts', () => {
    const t = hide('Meta sent "Lead" to 1234567890123456 for jane.doe@mail.example, tel +84 912 345 678, value 19.90, see https://a.example/?token=abc');
    expect(t).toContain('1234567890123456');
    expect(t).toContain('19.90');
    expect(t).toContain('token=***');
    expect(t).not.toMatch(/jane\.doe|345 678/);
  });
});
