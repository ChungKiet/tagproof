import { describe, expect, it } from 'vitest';
import { renderMarkdown } from '../../src/report/markdown.js';
import type { Issue, ScanReport } from '../../src/types.js';

const issue = (n: number, severity: Issue['severity'], message = `problem ${n}`): Issue => ({
  fingerprint: `f${n}`, rule: severity === 'error' ? 'missing_event' : 'unplanned_event', severity, message, journey: 'buy', device: 'iphone', stepIndex: 1,
});

function report(issues: Issue[]): ScanReport {
  const errors = issues.filter((i) => i.severity === 'error').length;
  return {
    tool: { name: 'tagproof', version: '0' }, plan: 'Shop | EU', baseUrl: 'https://shop.test', startedAt: '', durationMs: 0,
    runs: [{ journey: 'buy', device: 'iphone', browser: 'webkit', steps: [], hits: [], sensitiveValues: [], startedAt: '', durationMs: 0 }],
    issues, coverage: [],
    summary: { runs: 1, hits: 0, errors, warnings: issues.length - errors, passed: errors === 0 },
  };
}

describe('markdown report', () => {
  it('summarises a passing scan without a findings table', () => {
    const md = renderMarkdown(report([]));
    expect(md).toContain('✅ **Tracking checks passed**');
    expect(md).not.toContain('| Check |');
    expect(md).toContain('Shop \\| EU'); // pipes escaped so the table does not break
  });

  it('lists errors before warnings, escapes table cells and caps the list', () => {
    const issues = [issue(1, 'warning'), issue(2, 'error', 'a | b\nc'), ...Array.from({ length: 30 }, (_, i) => issue(i + 3, 'error'))];
    const md = renderMarkdown(report(issues), { maxIssues: 5, reportUrl: 'https://ci.test/r' });
    expect(md).toContain('❌ **Tracking checks failed: 31 error(s)**');
    const rows = md.split('\n').filter((l) => l.startsWith('| 🔴') || l.startsWith('| 🟡'));
    expect(rows).toHaveLength(5);
    expect(rows.every((r) => r.startsWith('| 🔴'))).toBe(true);
    expect(md).toContain('a \\| b c');
    expect(md).toContain('…and 27 more');
    expect(md).toContain('[Full report](https://ci.test/r)');
    expect(md).toContain('step 2');
  });
});
