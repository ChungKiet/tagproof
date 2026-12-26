import type { Hit, Issue, RunResult, ScanReport, ServerHit } from '../types.js';
import { notDone } from '../scan.js';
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
  return shown.join(' · ');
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
  return shown.join(' · ');
}

function issueRow(i: Issue, runs: RunResult[]): string {
  const run = runs.find((r) => r.journey === i.journey && r.device === i.device);
  const step = i.stepIndex !== undefined && run ? run.steps[i.stepIndex] : undefined;
  const where = i.journey === '(all)' ? 'All journeys' : `${esc(i.journey)} <span class="muted">· ${esc(i.device)}</span>`;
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
      <div class="step-head"><span class="num">${s.index + 1}</span> <strong>${esc(s.label)}</strong>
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
      <strong>${esc(run.journey)}</strong> <span class="muted">· ${esc(run.device)} (${esc(run.browser)}) · ${run.hits.length} hits${run.serverHits ? ` + ${run.serverHits.length} server` : ''} · ${(run.durationMs / 1000).toFixed(1)}s</span>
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
  :root { --bg:#f7f7f5; --card:#fff; --ink:#1d1d1b; --muted:#6b6b66; --line:#e4e4df; --err:#c4372d; --err-bg:#fdecea; --warn:#965e00; --warn-bg:#fff4dc; --ok:#1f7a4d; --ok-bg:#e5f5ec; }
  @media (prefers-color-scheme: dark) { :root { --bg:#161615; --card:#1f1f1d; --ink:#ececea; --muted:#a3a39d; --line:#33332f; --err:#ff7b6e; --err-bg:#3a1f1c; --warn:#f0b54a; --warn-bg:#382c14; --ok:#5fd39a; --ok-bg:#163223; } }
  * { box-sizing: border-box; }
  body { margin:0; font:14px/1.5 system-ui,-apple-system,Segoe UI,Roboto,sans-serif; background:var(--bg); color:var(--ink); }
  main { max-width:1180px; margin:0 auto; padding:32px 20px 64px; }
  h1 { font-size:24px; margin:0 0 4px; } h2 { font-size:17px; margin:32px 0 12px; }
  .muted { color:var(--muted); } .small { font-size:12px; } .mono { font-family:ui-monospace,Consolas,monospace; }
  .verdict { display:inline-block; padding:4px 12px; border-radius:999px; font-weight:600; margin-top:12px; }
  .verdict.good { background:var(--ok-bg); color:var(--ok); } .verdict.bad { background:var(--err-bg); color:var(--err); } .verdict.part { background:var(--warn-bg); color:var(--warn); }
  .cards { display:grid; grid-template-columns:repeat(auto-fit,minmax(150px,1fr)); gap:12px; margin-top:20px; }
  .card { background:var(--card); border:1px solid var(--line); border-radius:10px; padding:14px 16px; }
  .card .n { font-size:26px; font-weight:650; } .card.err .n { color:var(--err); } .card.warn .n { color:var(--warn); }
  table { width:100%; border-collapse:collapse; background:var(--card); border:1px solid var(--line); border-radius:10px; overflow:hidden; }
  th, td { text-align:left; padding:10px 12px; border-bottom:1px solid var(--line); vertical-align:top; }
  th { font-size:12px; text-transform:uppercase; letter-spacing:.04em; color:var(--muted); font-weight:600; }
  tr:last-child td { border-bottom:0; }
  .cause { margin-top:6px; padding:6px 10px; border-left:3px solid var(--accent, #6366f1); background:color-mix(in srgb, var(--accent, #6366f1) 8%, transparent); border-radius:4px; font-size:13px; }
  .cause ul { margin:2px 0 0; padding-left:18px; } .cause-label { font-size:11px; font-weight:600; text-transform:uppercase; letter-spacing:.04em; color:var(--muted); }
  .pill { display:inline-block; font-size:11px; font-weight:600; padding:1px 8px; border-radius:999px; white-space:nowrap; }
  .pill.error { background:var(--err-bg); color:var(--err); } .pill.warning { background:var(--warn-bg); color:var(--warn); }
  .run { background:var(--card); border:1px solid var(--line); border-radius:10px; margin-bottom:10px; padding:12px 16px; }
  .run > summary { cursor:pointer; } .status { font-weight:700; margin-right:6px; } .status.good { color:var(--ok); } .status.bad { color:var(--err); }
  .steps { list-style:none; padding:0; margin:12px 0 0; }
  .step { border-left:2px solid var(--line); padding:6px 0 10px 16px; margin-left:10px; }
  .step.failed { border-left-color:var(--err); }
  .num { display:inline-flex; width:20px; height:20px; border-radius:50%; background:var(--line); align-items:center; justify-content:center; font-size:11px; font-weight:600; margin-left:-27px; margin-right:4px; }
  .hits { list-style:none; padding:0; margin:6px 0 0; }
  .hits li { padding:2px 0; } .hits li.flagged summary { background:var(--err-bg); border-radius:6px; }
  .hits summary { cursor:pointer; padding:2px 6px; }
  .dest { display:inline-block; min-width:72px; font-size:11px; font-weight:600; padding:1px 6px; border-radius:4px; text-align:center; background:var(--line); }
  .dest.ga4 { background:#e8f0fe; color:#1a56c4; } .dest.meta { background:#e9ecf9; color:#3b4fb5; } .dest.datalayer { background:#efefea; color:#55554f; }
  .dest.tiktok { background:#fde8ef; color:#a3214f; } .dest.gads { background:#e6f4ea; color:#1e6b3a; }
  @media (prefers-color-scheme: dark) { .dest.ga4 { background:#1c2a44; color:#8fb4ff; } .dest.meta { background:#22264a; color:#a9b4ff; } .dest.datalayer { background:#2c2c28; color:#c2c2bb; }
    .dest.tiktok { background:#3d1c28; color:#f49ab9; } .dest.gads { background:#16301f; color:#86d4a0; } }
  .dest.srv { background:var(--ink); color:var(--card); }
  .ev { font-weight:600; }
  pre { background:var(--bg); border:1px solid var(--line); border-radius:6px; padding:10px; overflow:auto; font-size:12px; max-height:360px; }
  .err { color:var(--err); font-size:13px; }
  @media (max-width: 720px) { main { overflow-wrap:anywhere; } table, tbody, tr, td { display:block; } thead { display:none; }
    tr { padding:8px 0; border-bottom:1px solid var(--line); } td, tr:last-child td { padding:3px 12px; border:0; } }
  footer { margin-top:40px; font-size:12px; color:var(--muted); }
</style></head>
<body><main>
  <h1>Tracking QA report</h1>
  <div class="muted">Plan <strong>${esc(report.plan)}</strong> · ${esc(report.baseUrl)} · ${esc(new Date(report.startedAt).toLocaleString('en-GB'))} · ${(report.durationMs / 1000).toFixed(1)}s</div>
  ${report.server ? `<div class="muted">Server-side events: <strong>${report.server.events}</strong> received on ${esc(report.server.sink)}${report.server.unknownRequests.length ? ` · <span class="pill warning">${report.server.unknownRequests.length} request(s) to unknown endpoints</span>` : ''}</div>` : ''}
  ${report.gtm ? `<div class="muted">Root cause from GTM container <strong>${esc(report.gtm.container)}</strong> version ${esc(report.gtm.version)} · ${report.gtm.simulatedRuns} run(s) replayed through it</div>` : ''}
  <div class="verdict ${summary.passed ? 'good' : summary.status === 'incomplete' ? 'part' : 'bad'}">${summary.passed ? 'PASSED: no tracking errors found' : summary.status === 'incomplete' ? `NOT FULLY CHECKED: ${esc(notDone(report))}. No tracking error in the rest` : `FAILED: ${summary.errors} error${summary.errors > 1 ? 's' : ''} found${notDone(report) ? `, and ${esc(notDone(report))}` : ''}`}</div>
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
