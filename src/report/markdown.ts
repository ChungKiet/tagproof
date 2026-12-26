import type { ScanReport } from '../types.js';
import { notDone } from '../scan.js';
import { RULE_LABELS } from './html.js';

const cell = (s: string) => s.replace(/\|/g, '\\|').replace(/\r?\n/g, ' ');

/**
 * Short Markdown summary for CI: GitHub step summaries, PR comments, chat alerts.
 * Errors first; capped so a broken site does not produce a 60 KB comment.
 */
export function renderMarkdown(report: ScanReport, opts: { maxIssues?: number; reportUrl?: string } = {}): string {
  const max = opts.maxIssues ?? 25;
  const { summary } = report;
  const verdict = summary.passed ? '✅ **Tracking checks passed**' : summary.status === 'incomplete' ? `⚠️ **Not fully checked: ${notDone(report)}**` : `❌ **Tracking checks failed: ${summary.errors} error(s)**${notDone(report) ? `, and ${notDone(report)}` : ''}`;
  const lines = [
    `### TagProof · ${cell(report.plan)}`,
    '',
    `${verdict} · ${summary.warnings} warning(s) · ${summary.runs} run(s) · ${summary.hits} hits · ${report.baseUrl}`
      + (report.gtm ? ` · root cause from ${report.gtm.container} v${report.gtm.version}` : ''),
    '',
  ];

  lines.push('| Journey | Device | Hits | Errors |', '|---|---|---:|---:|');
  for (const run of report.runs) {
    const errs = report.issues.filter((i) => i.journey === run.journey && i.device === run.device && i.severity === 'error').length;
    lines.push(`| ${cell(run.journey)} | ${run.device} | ${run.hits.length} | ${errs ? `**${errs}**` : 0} |`);
  }

  const required = report.coverage.flatMap((c) => (c.devices ?? []).map((d) => ({ ...d, planEvent: c.planEvent }))).filter((d) => d.status !== 'sent');
  if (required.length) {
    lines.push('', '| Required event | Device | Result |', '|---|---|---|');
    for (const d of required) lines.push(`| ${cell(d.planEvent)} | ${d.device} | ${d.status === 'missing' ? 'not sent' : `not checked: ${cell(d.reason ?? '')}`} |`);
  }

  const sorted = [...report.issues].sort((a, b) => (a.severity === b.severity ? 0 : a.severity === 'error' ? -1 : 1));
  if (sorted.length) {
    lines.push('', '| | Check | Finding | Where |', '|---|---|---|---|');
    for (const i of sorted.slice(0, max)) {
      const where = i.journey === '(all)' ? 'all journeys' : `${i.journey} · ${i.device}${i.stepIndex !== undefined ? ` · step ${i.stepIndex + 1}` : ''}`;
      lines.push(`| ${i.severity === 'error' ? '🔴' : '🟡'} | ${RULE_LABELS[i.rule] ?? i.rule} | ${cell(i.message)} | ${cell(where)} |`);
    }
    if (sorted.length > max) lines.push('', `…and ${sorted.length - max} more in the full report.`);
  }
  if (opts.reportUrl) lines.push('', `[Full report](${opts.reportUrl})`);
  return lines.join('\n') + '\n';
}
