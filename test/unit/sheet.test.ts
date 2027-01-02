import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { compare } from '../../src/audit/compare.js';
import type { AuditReport } from '../../src/audit/types.js';
import { renderAuditHtml } from '../../src/audit/report.js';
import { auditSheet, repair, sheetHtml, type Sheet } from '../../src/sheet.js';
import { SHEET_CSS } from '../../src/sheet-css.js';

const demo = (): AuditReport => JSON.parse(readFileSync(new URL('../../server/internal/api/web/example-audit.json', import.meta.url), 'utf8'));
const drawn = (m: Sheet | null) => (m ? [m.cols.map((c) => c.name).join(' | '), ...m.rows.map((r) => `${r.name}: ${r.cells.map((p) => [p.cls, ...p.inks.map((k) => k.key + (k.state && `-${k.state}`)), ...(p.bad ? ['!'] : [])].join(' ')).join(' | ')}`)].join('\n') : 'nothing');
const esc = (v: unknown) => String(v);

describe('the sheet', () => {
  // server/internal/api/sheet_test.go expects the same of the pages of the service.
  it('draws the report of the demo shop as the service does', () => {
    expect(drawn(auditSheet(demo()))).toBe(`Before the cookie answer | After a refusal | Any page | Product page | Add to cart | Checkout | Purchase
On a computer: early y c ! | early y c ! | twice y-dbl c ! | ok y c | ok y c | ok y c | off
On a phone: early y c ! | off | ok y c | ok y c | none y-miss c-miss ! | ok y c | off`);
  });

  it('never shows a place where nobody looked as a pass', () => {
    const r = demo();
    r.findings = [];
    r.matrix = r.matrix.map((c) => ({ ...c, count: c.device === 'phone' || c.vendor === 'meta' ? null : c.count }));
    r.visits = [];
    expect(drawn(auditSheet(r))).toBe(`Any page | Product page | Add to cart | Checkout | Purchase
On a computer: part y | part y | part y | part y | off
On a phone: off | off | off | off | off`);
    r.matrix = r.matrix.map((c) => ({ ...c, count: null }));
    expect(auditSheet(r)).toBeNull();
  });

  it('puts a ring only where a finding proves it', () => {
    const r = demo();
    r.findings = r.findings.filter((f) => !f.id.startsWith('shop-missing'));
    const cart = auditSheet(r)!.rows[1]!.cells[4]!;
    expect(cart).toMatchObject({ cls: 'none', bad: false, word: 'Nobody was told' });
  });

  it('leads from a square to its finding and shows what the repair changes', () => {
    const r = demo(), html = renderAuditHtml(r), m = auditSheet(r)!;
    for (const [, id] of html.matchAll(/<a href="#(finding-\d+)">/g)) expect(html).toContain(`id="${id}"`);
    expect(html).toMatch(/<a href="#finding-1"><span class="ptw"/);
    expect(repair(m, 'consent-before')!.goal).toContain('has to be empty');
    expect(repair(m, 'nothing-like-it')).toBeNull();
    expect(sheetHtml(m, esc)).not.toContain('<a ');
  });

  it('marks what was repaired since the audit before, on the device where it was wrong', () => {
    const old = demo(), now = demo();
    now.findings = now.findings.filter((f) => !f.id.startsWith('shop-missing'));
    for (const c of now.matrix) if (c.count === 0) c.count = 1;
    now.compared = compare(old, now);
    const m = auditSheet(now)!;
    expect(m.rows.map((r) => r.cells.map((p) => !!p.fixed))).toEqual([Array(7).fill(false), [false, false, false, false, true, false, false]]);
    expect(renderAuditHtml(now)).toContain('fixed, every tool was told');
  });

  it('has the look of the service', () => {
    expect(SHEET_CSS).toBe(readFileSync(new URL('../../server/internal/api/web/static/sheet.css', import.meta.url), 'utf8').replace(/\r\n/g, '\n'));
  });
});
