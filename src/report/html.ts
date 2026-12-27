import type { Hit, Issue, RunResult, ScanReport, ServerHit } from '../types.js';
import { notDone } from '../scan.js';
import { MONO, REPORT_CSS } from '../look.js';
import { VENDOR_SHORT } from '../vendors.js';

const esc = (v: unknown) =>
  String(v ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export const RULE_LABELS: Record<string, string> = {
  step_failed: 'Journey step failed',
  missing_event: 'Event not sent',
  duplicate_event: 'Event sent twice',
  unexpected_event: 'Event sent when it should not',
  duplicate_transaction: 'Order sent more than once',
  value_mismatch: 'Value differs from the page',
  value_with_shipping: 'Value includes shipping or tax',
  value_unreadable: 'Page value unreadable',
  cross_tool_mismatch: 'Tools disagree',
  missing_param: 'Missing parameter',
  wrong_type: 'Wrong parameter type',
  invalid_value: 'Invalid parameter value',
  missing_items: 'Missing items',
  item_missing_field: 'Item field missing',
  item_wrong_type: 'Item field wrong type',
  missing_event_id: 'No deduplication id',
  pii_leak: 'Personal data leaked',
  consent_violation: 'Ignores cookie consent',
  consent_not_updated: 'Consent not passed on',
  unplanned_event: 'Not in tracking plan',
  never_observed: 'Never observed', requirement_not_checked: 'Required, but not checked',
  gtm_tag_not_sent: 'GTM tag fired, no request',
  hit_outside_gtm: 'Sent outside GTM',
  server_event_missing: 'No server-side twin',
  server_dedup_missing_id: 'Server copy has no shared id',
  server_dedup_id_mismatch: 'Browser and server ids differ',
  server_event_name_mismatch: 'Browser and server names differ',
  server_double_count: 'Counted by browser and server',
  server_identity_mismatch: 'Server uses another user id',
  server_value_mismatch: 'Server value differs',
  server_bad_timestamp: 'Bad server timestamp',
  server_unhashed_pii: 'Unhashed personal data (server)',
  server_missing_required: 'Server event incomplete',
  server_consent_violation: 'Server ignores consent',
  server_match_keys: 'Weak server matching',
};

const API_SHORT: Record<string, string> = { ga4: 'GA4 MP', meta: 'Meta CAPI', tiktok: 'TikTok API' };

function serverParams(s: ServerHit): string {
  const shown = Object.entries(s.params).slice(0, 5).map(([k, v]) => `${k}=${typeof v === 'object' ? JSON.stringify(v) : v}`);
  if (s.eventId) shown.push(`event_id=${s.eventId}`);
  if (s.clientId) shown.push(`client_id=${s.clientId}`);
  if (s.fbp) shown.push(`fbp=${s.fbp}`);
  return shown.join(', ');
}

const DEST_LABEL: Record<string, string> = VENDOR_SHORT;

function keyParams(hit: Hit): string {
  const shown = Object.entries(hit.params)
    .filter(([k]) => !k.startsWith('__') && !['page_location', 'page_title', 'page_referrer'].includes(k))
    .slice(0, 6)
    .map(([k, v]) => `${k}=${typeof v === 'object' ? JSON.stringify(v) : v}`);
  if (hit.items?.length) shown.push(`items=${hit.items.length}`);
  if (hit.eventId) shown.push(`eventID=${hit.eventId}`);
  if (hit.consentSignal) shown.push(`gcs=${hit.consentSignal.raw}`);
  return shown.join(', ');
}

function issueRow(i: Issue, runs: RunResult[]): string {
  const run = runs.find((r) => r.journey === i.journey && r.device === i.device);
  const step = i.stepIndex !== undefined && run ? run.steps[i.stepIndex] : undefined;
  const where = i.journey === '(all)' ? 'All journeys' : `${esc(i.journey)} <span class="muted">on ${esc(i.device)}</span>`;
  const count = Number(i.details?.occurrences ?? 1);
  const causes = Array.isArray(i.details?.causes) ? (i.details!.causes as string[]) : [];
  const cut = causes.length ? i.message.indexOf(' Cause: ') : -1;
  return `<tr class="sev-${i.severity}">
    <td><span class="pill ${i.severity}">${i.severity}</span></td>
    <td><strong>${esc(RULE_LABELS[i.rule] ?? i.rule)}</strong><div class="muted mono">${esc(i.rule)}</div></td>
    <td>${esc(cut > 0 ? i.message.slice(0, cut) : i.message)}${count > 1 ? ` <span class="muted">(${count} hits)</span>` : ''}${causes.length
      ? `<div class="cause"><span class="cause-label">GTM root cause</span><ul>${causes.map((c) => `<li>${esc(c)}</li>`).join('')}</ul></div>` : ''}</td>
    <td>${where}${step ? `<div class="muted">step ${step.index + 1}: ${esc(step.label)}</div>` : ''}</td>
  </tr>`;
}

function runSection(run: RunResult, issues: Issue[]): string {
  const runIssues = issues.filter((i) => i.journey === run.journey && i.device === run.device);
  const errors = runIssues.filter((i) => i.severity === 'error').length;
  const warnings = runIssues.length - errors;
  const steps = run.steps.map((s) => {
    const hits = run.hits.filter((h) => h.stepIndex === s.index);
    const server = (run.serverHits ?? []).filter((h) => h.stepIndex === s.index);
    const stepIssues = runIssues.filter((i) => i.stepIndex === s.index);
    const flagged = new Set(stepIssues.flatMap((i) => i.hitIds ?? []));
    return `<li class="step ${s.ok ? '' : 'failed'}">
      <div class="step-head"><span class="num" aria-hidden="true"></span><strong>${s.index + 1}. ${esc(s.label)}</strong>
        <span class="muted mono">${esc(new URL(s.url || 'about:blank').pathname)}</span>
        ${[...new Map(stepIssues.map((i) => [i.rule, i])).values()].map((i) => {
          const n = stepIssues.filter((x) => x.rule === i.rule).length;
          return `<span class="pill ${i.severity}" title="${esc(stepIssues.filter((x) => x.rule === i.rule).map((x) => x.message).join('\n'))}">${esc(RULE_LABELS[i.rule] ?? i.rule)}${n > 1 ? ` ×${n}` : ''}</span>`;
        }).join(' ')}
      </div>
      ${s.error ? `<div class="err">${esc(s.error)}</div>` : ''}
      ${s.screenshot ? `<a class="muted" href="${esc(s.screenshot)}">screenshot</a>` : ''}
      <ul class="hits">${hits.map((h) => `<li class="${flagged.has(h.id) ? 'flagged' : ''}">
        <details><summary><span class="dest ${h.destination}">${DEST_LABEL[h.destination]}</span>
          <span class="mono ev">${esc(h.event)}</span> <span class="muted mono small">${esc(keyParams(h))}</span></summary>
          <pre tabindex="0">${esc(JSON.stringify({ params: h.params, items: h.items, trackingId: h.trackingId, userConsent: h.userConsent, request: h.request }, null, 2))}</pre>
        </details></li>`).join('') || '<li class="muted small">no hits</li>'}${server.map((h) => `<li class="srv ${flagged.has(h.id) ? 'flagged' : ''}">
        <details><summary><span class="dest srv">${API_SHORT[h.destination]}</span>
          <span class="mono ev">${esc(h.event)}</span> <span class="muted mono small">${esc(serverParams(h))}</span></summary>
          <pre tabindex="0">${esc(JSON.stringify({ params: h.params, userData: h.userData, eventTime: h.eventTime, actionSource: h.actionSource, userConsent: h.userConsent, request: h.request }, null, 2))}</pre>
        </details></li>`).join('')}</ul>
    </li>`;
  }).join('');
  return `<details class="run" ${errors ? 'open' : ''}>
    <summary><span class="status ${errors ? 'bad' : 'good'}">${errors ? '✗' : '✓'}</span>
      <strong>${esc(run.journey)}</strong> <span class="muted">on ${esc(run.device)} (${esc(run.browser)}), ${run.hits.length} hits${run.serverHits ? ` + ${run.serverHits.length} server` : ''}, ${(run.durationMs / 1000).toFixed(1)}s</span>
      ${errors ? `<span class="pill error">${errors} error${errors > 1 ? 's' : ''}</span>` : ''}
      ${warnings ? `<span class="pill warning">${warnings} warning${warnings > 1 ? 's' : ''}</span>` : ''}
    </summary>
    <ol class="steps">${steps}</ol>
  </details>`;
}

export function renderHtml(report: ScanReport): string {
  const sorted = [...report.issues].sort((a, b) => (a.severity === b.severity ? 0 : a.severity === 'error' ? -1 : 1));
  const byRule = new Map<string, number>();
  for (const i of report.issues.filter((x) => x.severity === 'error')) byRule.set(i.rule, (byRule.get(i.rule) ?? 0) + 1);
  const { summary } = report;
  return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Tracking QA report · ${esc(report.plan)}</title>
<style>
  ${REPORT_CSS}
  .cause { margin-top:6px; padding:8px 12px; background:var(--soft); } .cause ul { margin:2px 0 0; padding-left:18px; } .cause-label { font-weight:700; }
  .run { border-top:1px solid var(--line); padding:12px 0; } .run > summary { cursor:pointer; } .status { font-weight:700; margin-right:6px; } .status.good { color:var(--good); } .status.bad { color:var(--bad); }
  .steps { list-style:none; padding:0 0 0 4px; margin:16px 0 4px; } .step { position:relative; padding:0 0 18px 34px; } .step::before { content:""; position:absolute; left:7px; top:12px; bottom:-12px; width:8px; background:var(--route); } .step:last-child::before { content:none; }
  .step-head { display:flex; flex-wrap:wrap; align-items:baseline; gap:0 14px; }
  .num { position:absolute; z-index:1; left:0; top:1px; width:22px; height:22px; border-radius:50%; border:5px solid var(--route); background:var(--bg); } .step.failed .num { border-color:var(--bad); }
  .hits { list-style:none; padding:0; margin:6px 0 0; } .hits li { padding:2px 0; } .hits summary { cursor:pointer; padding:2px 0; } .hits li.flagged summary { background:var(--bad-bg); box-shadow:-6px 0 var(--bad-bg),6px 0 var(--bad-bg); }
  .ev { font-weight:600; } pre { background:var(--soft); padding:12px; overflow:auto; font:13px/1.5 ${MONO}; max-height:360px; } .err { color:var(--bad); }
  @media (max-width: 720px) { table, tbody, tr, td { display:block; } thead { display:none; } tr { padding:8px 0; border-bottom:1px solid var(--line); } td { padding:3px 0; border:0; } }
</style></head>
<body><header><div class="in">
  <h1>Tracking QA report</h1>
  <div class="verdict ${summary.passed ? 'good' : summary.status === 'incomplete' ? 'part' : 'bad'}">${summary.passed ? 'PASSED: no tracking errors found' : summary.status === 'incomplete' ? `NOT FULLY CHECKED: ${esc(notDone(report))}. No tracking error in the rest` : `FAILED: ${summary.errors} error${summary.errors > 1 ? 's' : ''} found${notDone(report) ? `, and ${esc(notDone(report))}` : ''}`}</div>
  <div class="muted">Plan <strong>${esc(report.plan)}</strong>, ${esc(report.baseUrl)}, ${esc(new Date(report.startedAt).toLocaleString('en-GB'))}, ${(report.durationMs / 1000).toFixed(1)}s</div>
  ${report.server ? `<div class="muted">Server-side events: <strong>${report.server.events}</strong> received on ${esc(report.server.sink)}${report.server.unknownRequests.length ? `, ${report.server.unknownRequests.length} ${report.server.unknownRequests.length === 1 ? 'request' : 'requests'} to unknown endpoints` : ''}</div>` : ''}
  ${report.gtm ? `<div class="muted">Root cause from GTM container <strong>${esc(report.gtm.container)}</strong> version ${esc(report.gtm.version)}, ${report.gtm.simulatedRuns} ${report.gtm.simulatedRuns === 1 ? 'run' : 'runs'} replayed through it</div>` : ''}
  </div></header><main>
  <div class="cards">
    <div class="card err"><div class="n">${summary.errors}</div><div class="muted">errors</div></div>
    <div class="card warn"><div class="n">${summary.warnings}</div><div class="muted">warnings</div></div>
    <div class="card"><div class="n">${summary.runs}</div><div class="muted">journey × device runs</div></div>
    <div class="card"><div class="n">${summary.hits}</div><div class="muted">hits captured</div></div>
    <div class="card"><div class="n">${report.coverage.filter((c) => c.observed > 0).length}/${report.coverage.length}</div><div class="muted">plan events observed</div></div>
  </div>
  ${byRule.size ? `<h2>Errors by type</h2><div class="cards">${[...byRule.entries()].sort((a, b) => b[1] - a[1]).map(([r, n]) => `<div class="card"><div class="n">${n}</div><div class="muted">${esc(RULE_LABELS[r] ?? r)}</div></div>`).join('')}</div>` : ''}
  <h2>Findings</h2>
  ${sorted.length ? `<table><thead><tr><th>Severity</th><th>Check</th><th>What happened</th><th>Where</th></tr></thead><tbody>${sorted.map((i) => issueRow(i, report.runs)).join('')}</tbody></table>` : '<p class="muted">Nothing to report.</p>'}
  <h2>Journeys</h2>
  ${report.runs.map((r) => runSection(r, report.issues)).join('')}
  <h2>Plan coverage</h2>
  <table><thead><tr><th>Plan event</th><th>Hits observed</th><th>Required on</th></tr></thead><tbody>
  ${report.coverage.map((c) => `<tr><td class="mono">${esc(c.planEvent)}</td><td>${c.observed || (c.notChecked ? '<span class="pill warning">not checked</span>' : '<span class="pill warning">0</span>')}</td><td>${(c.devices ?? []).map((d) => `<div>${esc(d.device)}: ${d.status === 'sent' ? 'sent' : d.status === 'missing' ? '<span class="pill error">not sent</span>' : `<span class="pill warning">not checked</span> <span class="muted small">${esc(d.reason ?? '')}</span>`}</div>`).join('') || '<span class="muted">for reference only</span>'}</td></tr>`).join('')}
  </tbody></table>
  <footer>Generated by ${esc(report.tool.name)} ${esc(report.tool.version)}.</footer>
</main></body></html>`;
}
