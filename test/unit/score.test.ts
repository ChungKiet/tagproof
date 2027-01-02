import { describe, expect, it } from 'vitest';
import { renderOnePage } from '../../src/audit/one-page.js';
import { renderAuditHtml, renderAuditMarkdown, verdict } from '../../src/audit/report.js';
import { halftone, health, MOTION_CSS } from '../../src/audit/score.js';
import type { AreaResult, AuditFinding, AuditReport } from '../../src/audit/types.js';

const finding = (id: string, severity: 'error' | 'warning', certainty: 'confirmed' | 'check' = 'confirmed'): AuditFinding =>
  ({ id, area: 'pages', severity, certainty, title: `About <${id}>`, what: 'What', impact: 'Impact', fix: 'Fix', verify: 'Verify', evidence: ['proof'] });
const areas = (...status: AreaResult['status'][]): AreaResult[] => (['consent', 'shop', 'leads', 'pages', 'quality', 'privacy'] as const).map((area, i) => ({ area, status: status[i], note: `note ${i}` }));
const report = (over: Partial<AuditReport> = {}): AuditReport => ({
  tool: { name: 'tagproof', version: '0' }, url: 'https://shop.example/', origin: 'https://shop.example', title: '', startedAt: '2027-01-02T08:00:00Z', durationMs: 1, platform: null, isShop: false,
  banner: { found: false, cmp: null, accept: null, reject: null, acceptText: null, rejectText: null }, tools: [], findings: [], areas: areas('pass', 'pass', 'skipped', 'warning', 'fail', 'partial'), matrix: [], leads: [],
  devices: ['computer'], visits: [], pages: { visited: 1, templates: 1, skipped: 0 }, limits: [], summary: { errors: 0, warnings: 0, checks: 0, complete: true, passed: true }, ...over,
});
const buttons = [{ kind: 'demo', label: 'Book a demo', device: 'computer', suggested: 'demo_click', status: 'unseen', detail: 'x' }, { kind: 'demo', label: 'Book a demo', device: 'phone', suggested: 'demo_click', status: 'unseen', detail: 'x' }];
const nothing = () => report({ findings: [{ ...finding('no-tracking', 'warning', 'check'), title: 'No analytics or ad tracking was found' }], summary: { errors: 0, warnings: 1, checks: 1, complete: true, passed: true }, profile: { type: 'Service business', reason: '', buttons } as never });

describe('the score of a report', () => {
  it('is the average of the parts that were checked', () => {
    expect(health(report())).toEqual({ points: 63, checked: 4, total: 6 });
    expect(health(report({ areas: areas('partial', 'skipped', 'skipped', 'skipped', 'skipped', 'skipped') })).points).toBeNull();
  });
  it('draws one dot for each point', () => {
    for (const n of [0, 7, 63, 100]) expect((halftone(n).split('class="off"')[1].match(/h0/g) ?? []).length - 100).toBe(n);
  });
  it('is not given where no tool could be told anything', () => {
    const r = nothing();
    expect(health(r).points).toBeNull();
    expect(verdict(r).title).toBe('No analytics or ad tracking was found');
    for (const text of [renderAuditHtml(r), renderOnePage(r), renderAuditMarkdown(r)]) expect(text).not.toContain('No proven problem');
    for (const html of [renderAuditHtml(r), renderOnePage(r)]) {
      expect(html).toContain('No score');
      // One line for each button and what to call it, not the same result for each device.
      expect(html).toContain('What to measure first'); expect(html.match(/Book a demo/g)).toHaveLength(1); expect(html).not.toContain('No matching click event');
    }
  });
  it('a proven fault comes before the remark that there is no tool', () => {
    const r = nothing(); r.findings.unshift(finding('broken', 'error')); r.summary.errors = 1;
    expect(verdict(r).title).toBe('1 problem to fix');
  });
});

describe('the first page of a report', () => {
  const r = report({ findings: [finding('a', 'error'), finding('b', 'error'), finding('c', 'warning'), finding('d', 'warning')], summary: { errors: 2, warnings: 2, checks: 0, complete: true, passed: false } });
  it('names three things to do and links to the rest', () => {
    const top = renderAuditHtml(r).split('class="tops"')[1].split('</ol>')[0];
    expect(top.match(/<li>/g)).toHaveLength(3);
    expect(top).toContain('About &lt;a&gt;'); expect(renderAuditHtml(r)).toContain('1 more, in order');
  });
  it('says who needs which part, with links that lead somewhere', () => {
    const html = renderAuditHtml(r);
    for (const m of html.matchAll(/href="#([^"]+)"/g)) expect(html).toContain(`id="${m[1]}"`);
  });
  it('moves only for who has not asked for less, and never on paper', () => {
    expect(MOTION_CSS.trim()).toMatch(/^@media screen and \(prefers-reduced-motion:no-preference\)/);
    expect(renderOnePage(r)).not.toContain('animation:');
  });
});
