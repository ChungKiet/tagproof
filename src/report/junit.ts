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
    // A step that never ran must not disappear from the CI's list of tests.
    const skipped = Number(runIssues.find((i) => i.rule === 'step_failed')?.details?.stepsSkipped ?? 0);
    for (let i = 0; i < skipped; i++) {
      cases.push(`<testcase classname="${esc(`${run.journey} [${run.device}]`)}" name="${run.steps.length + i + 1}. (not run)"><skipped message="An earlier step failed"/></testcase>`);
    }
    const loose = runIssues.filter((i) => i.stepIndex === undefined);
    if (loose.length) {
      cases.push(`<testcase classname="${esc(`${run.journey} [${run.device}]`)}" name="run checks">${loose.map((f) => `<failure type="${esc(f.rule)}" message="${esc(f.message)}"/>`).join('')}</testcase>`);
    }
    const failed = cases.filter((c) => c.includes('<failure')).length;
    return `<testsuite name="${esc(`${run.journey} [${run.device}]`)}" tests="${cases.length}" failures="${failed}" skipped="${skipped}" time="${(run.durationMs / 1000).toFixed(3)}">${cases.join('')}</testsuite>`;
  });
  // What was required and has no step above to stand for it is a skipped test, not a silent gap.
  const open = report.issues.filter((x) => x.rule === 'requirement_not_checked').map((x) => `<testcase classname="requirements" name="${esc(`${x.planEvent ?? x.journey} [${x.device}]`)}"><skipped message="${esc(x.message)}"/></testcase>`);
  if (open.length) suites.push(`<testsuite name="requirements not checked" tests="${open.length}" failures="0" skipped="${open.length}">${open.join('')}</testsuite>`);
  return `<?xml version="1.0" encoding="UTF-8"?>\n<testsuites name="tagproof: ${esc(report.plan)}">${suites.join('')}</testsuites>\n`;
}
