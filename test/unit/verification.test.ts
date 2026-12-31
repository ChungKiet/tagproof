import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { compare } from '../../src/audit/compare.js';
import { renderVerification } from '../../src/audit/verification.js';
import type { AuditReport } from '../../src/audit/types.js';

function pair() {
  const before = JSON.parse(readFileSync('server/internal/api/web/example-audit.json', 'utf8')) as AuditReport;
  before.findings = before.findings.filter(f => f.id === 'shop-missing-ga4-add_to_cart');
  const after = structuredClone(before);
  after.findings = [];
  for (const cell of after.matrix) cell.count = 1;
  return { before, after };
}

describe('one ticket per fix', () => {
  it('records both counts, escapes recommendations and offers a decision for a comparable fix', () => {
    const { before, after } = pair();
    before.findings[0].fix = '<script>alert(42)</script>';
    after.compared = compare(before, after);
    expect(after.compared.fixed[0]?.verification?.observations[0]).toMatchObject({ previous: 0, current: 1, device: 'phone' });
    const sheet = renderVerification(after);
    expect(sheet).toContain('Accept this fix');
    expect(sheet).toContain('Print / Save PDF');
    expect(sheet).not.toContain('<script>alert(42)');
  });
  it.each(['duplicate','no step','other site','cookie choice','another product','absent','still open','new'])('never offers acceptance for %s', (mode) => {
    const { before, after } = pair();
    if (mode === 'duplicate') after.matrix.forEach(cell => { cell.count = 2; });
    if (mode === 'no step') after.visits = [];
    if (mode === 'cookie choice') after.visits.forEach(v => v.steps.forEach(s => { if (s.role === 'accept') s.ok = false; }));
    if (mode === 'other site') after.origin = 'https://a-different-shop.example';
    if (mode === 'another product') after.product!.path = '/other-product';
    if (mode === 'absent') after.matrix = [];
    if (mode === 'still open') after.findings = before.findings;
    if (mode === 'new') { after.findings = before.findings; before.findings = []; }
    after.compared = compare(before, after);
    expect(after.compared.fixed).toHaveLength(0);
    expect(renderVerification(after)).not.toContain('Accept this fix');
  });
});
