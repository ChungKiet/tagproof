import type { ScanReport } from '../types.js';

const esc = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** JUnit XML so CI systems (GitHub Actions, GitLab, Jenkins) show tracking failures as failed tests. */
export function renderJunit(report: ScanReport): string {
  const suites = report.runs.map((run) => {
    const runIssues = report.issues.filter((i) => i.journey === run.journey && i.device === run.device && i.severity === 'error');
    const cases = run.steps.map((step) => {
      const failures = runIssues.filter((i) => i.stepIndex === step.index);
      const body = failures.map((f) => `<failure type="${esc(f.rule)}" message="${esc(f.message)}">${esc(f.message)}</failure>`).join('');
      return `<testcase classname="${esc(`${run.journey} [${run.device}]`)}" name="${esc(`${step.index + 1}. ${step.label}`)}" time="${(step.durationMs / 1000).toFixed(3)}">${body}</testcase>`;
    });
    const loose = runIssues.filter((i) => i.stepIndex === undefined);
    if (loose.length) {
      cases.push(`<testcase classname="${esc(`${run.journey} [${run.device}]`)}" name="run checks">${loose.map((f) => `<failure type="${esc(f.rule)}" message="${esc(f.message)}"/>`).join('')}</testcase>`);
    }
    const failed = cases.filter((c) => c.includes('<failure')).length;
    return `<testsuite name="${esc(`${run.journey} [${run.device}]`)}" tests="${cases.length}" failures="${failed}" time="${(run.durationMs / 1000).toFixed(3)}">${cases.join('')}</testsuite>`;
  });
  return `<?xml version="1.0" encoding="UTF-8"?>\n<testsuites name="tagproof: ${esc(report.plan)}">${suites.join('')}</testsuites>\n`;
}
