import { VENDOR_SHORT } from '../vendors.js';
import type { TagInfo } from './classify.js';
import { BUILTIN_TRIGGERS } from './container.js';
import { GTM_RULE_LABELS, type GtmAnalysis, type GtmFinding, type GtmSeverity } from './lint.js';

export const esc = (v: unknown) =>
  String(v ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export function counts(a: GtmAnalysis): Record<GtmSeverity, number> {
  const out: Record<GtmSeverity, number> = { error: 0, warning: 0, info: 0 };
  for (const f of a.findings) out[f.severity]++;
  return out;
}

const vendorLabel = (v: string) => (VENDOR_SHORT as Record<string, string>)[v] ?? (v === 'ua' ? 'UA' : 'Other');

const KIND_LABEL: Record<string, string> = {
  config: 'base / config', event: 'event', conversion: 'conversion', remarketing: 'remarketing',
  linker: 'linker', consent: 'consent', unknown: '',
};

/** Stylesheet shared by the GTM and crawl reports (light and dark). */
export const REPORT_CSS = `
  :root { --bg:#f7f7f5; --card:#fff; --ink:#1d1d1b; --muted:#6b6b66; --line:#e4e4df; --err:#c4372d; --err-bg:#fdecea; --warn:#a86a00; --warn-bg:#fff4dc; --info:#3d5a99; --info-bg:#eaf0fb; --ok:#1f7a4d; --ok-bg:#e5f5ec; }
  @media (prefers-color-scheme: dark) { :root { --bg:#161615; --card:#1f1f1d; --ink:#ececea; --muted:#a3a39d; --line:#33332f; --err:#ff7b6e; --err-bg:#3a1f1c; --warn:#f0b54a; --warn-bg:#382c14; --info:#9db7ff; --info-bg:#1e2740; --ok:#5fd39a; --ok-bg:#163223; } }
  * { box-sizing:border-box; }
  body { margin:0; font:14px/1.5 system-ui,-apple-system,Segoe UI,Roboto,sans-serif; background:var(--bg); color:var(--ink); }
  main { max-width:1180px; margin:0 auto; padding:32px 20px 64px; }
  h1 { font-size:24px; margin:0 0 4px; } h2 { font-size:17px; margin:32px 0 12px; }
  .muted { color:var(--muted); } .small { font-size:12px; } .mono { font-family:ui-monospace,Consolas,monospace; }
  .verdict { display:inline-block; padding:4px 12px; border-radius:999px; font-weight:600; margin-top:12px; }
  .verdict.good { background:var(--ok-bg); color:var(--ok); } .verdict.bad { background:var(--err-bg); color:var(--err); }
  .cards { display:grid; grid-template-columns:repeat(auto-fit,minmax(150px,1fr)); gap:12px; margin-top:20px; }
  .card { background:var(--card); border:1px solid var(--line); border-radius:10px; padding:14px 16px; }
  .card .n { font-size:26px; font-weight:650; } .card.err .n { color:var(--err); } .card.warn .n { color:var(--warn); } .card.info .n { color:var(--info); }
  .small-card .n { font-size:20px; }
  table { width:100%; border-collapse:collapse; background:var(--card); border:1px solid var(--line); border-radius:10px; overflow:hidden; }
  th, td { text-align:left; padding:10px 12px; border-bottom:1px solid var(--line); vertical-align:top; }
  th { font-size:12px; text-transform:uppercase; letter-spacing:.04em; color:var(--muted); font-weight:600; }
  tr:last-child td { border-bottom:0; } tr.paused td { opacity:.6; }
  td.fix { color:var(--muted); width:28%; }
  .pill { display:inline-block; font-size:11px; font-weight:600; padding:1px 8px; border-radius:999px; white-space:nowrap; }
  .pill.error { background:var(--err-bg); color:var(--err); } .pill.warning { background:var(--warn-bg); color:var(--warn); } .pill.info { background:var(--info-bg); color:var(--info); }
  .refs { margin-top:6px; } .ref { display:inline-block; font-size:11px; padding:0 6px; margin:2px 4px 0 0; border:1px solid var(--line); border-radius:4px; }
  .ref.tag::before { content:'tag · '; color:var(--muted); } .ref.trigger::before { content:'trigger · '; color:var(--muted); } .ref.variable::before { content:'variable · '; color:var(--muted); }
  .dot { display:inline-block; width:8px; height:8px; border-radius:50%; margin-right:8px; background:transparent; }
  .dot.error { background:var(--err); } .dot.warning { background:var(--warn); } .dot.info { background:var(--info); }
  .dest { display:inline-block; min-width:64px; font-size:11px; font-weight:600; padding:1px 6px; border-radius:4px; text-align:center; background:var(--line); }
  .dest.ga4 { background:#e8f0fe; color:#1a56c4; } .dest.meta { background:#e9ecf9; color:#3b4fb5; } .dest.tiktok { background:#fde8ef; color:#a3214f; } .dest.gads { background:#e6f4ea; color:#1e6b3a; } .dest.ua { background:#f3e8d6; color:#7a4b00; }
  @media (prefers-color-scheme: dark) { .dest.ga4 { background:#1c2a44; color:#8fb4ff; } .dest.meta { background:#22264a; color:#a9b4ff; } .dest.tiktok { background:#3d1c28; color:#f49ab9; } .dest.gads { background:#16301f; color:#86d4a0; } .dest.ua { background:#3a2c14; color:#e8bf7a; } }
  footer { margin-top:40px; font-size:12px; color:var(--muted); }
`;

// ---------- Markdown (PR comments, tickets) ----------

export function renderGtmMarkdown(a: GtmAnalysis, maxFindings = 30): string {
  const n = counts(a);
  const lines = [
    `## GTM container audit: ${a.container.publicId}${a.container.versionId ? ` (version ${a.container.versionId})` : ''}`,
    '',
    n.error
      ? `**${n.error} error(s)**, ${n.warning} warning(s), ${n.info} note(s) in ${a.stats.activeTags} active tags.`
      : `No errors. ${n.warning} warning(s), ${n.info} note(s) in ${a.stats.activeTags} active tags.`,
    '',
  ];
  if (a.findings.length) {
    lines.push('| | Check | What is wrong | Fix |', '|---|---|---|---|');
    const cell = (s: string) => s.replace(/\|/g, '\\|').replace(/\n/g, ' ');
    for (const f of a.findings.slice(0, maxFindings)) {
      const icon = f.severity === 'error' ? '❌' : f.severity === 'warning' ? '⚠️' : 'ℹ️';
      lines.push(`| ${icon} | ${GTM_RULE_LABELS[f.rule] ?? f.rule} | ${cell(f.message)} | ${cell(f.fix)} |`);
    }
    if (a.findings.length > maxFindings) lines.push('', `…and ${a.findings.length - maxFindings} more.`);
  }
  return lines.join('\n') + '\n';
}

// ---------- HTML ----------

function triggerNames(t: TagInfo, names: Map<string, string>): string {
  const fire = (t.tag.firingTriggerId ?? []).map((id) => names.get(id) ?? BUILTIN_TRIGGERS[id]?.name ?? `#${id}`);
  const block = (t.tag.blockingTriggerId ?? []).map((id) => names.get(id) ?? BUILTIN_TRIGGERS[id]?.name ?? `#${id}`);
  return [fire.length ? esc(fire.join(', ')) : '<span class="muted">none</span>', block.length ? `<br><span class="muted small">except ${esc(block.join(', '))}</span>` : ''].join('');
}

function consentCell(t: TagInfo): string {
  const s = t.tag.consentSettings?.consentStatus;
  if (s === 'NEEDED') {
    const types = (t.tag.consentSettings?.consentType?.list ?? []).map((x) => x.value).filter(Boolean);
    return `required${types.length ? `: ${esc(types.join(', '))}` : ''}`;
  }
  if (t.vendor === 'ga4' || t.vendor === 'gads') return '<span class="muted">built-in</span>';
  return s === 'NOT_NEEDED' ? 'not needed' : '<span class="muted">not set</span>';
}

function findingRow(f: GtmFinding): string {
  const refs = f.refs.filter((r) => r.kind !== 'plan').map((r) => `<span class="ref ${r.kind}">${esc(r.name)}</span>`).join(' ');
  return `<tr id="${esc(f.fingerprint)}">
    <td><span class="pill ${f.severity}">${f.severity}</span></td>
    <td><strong>${esc(GTM_RULE_LABELS[f.rule] ?? f.rule)}</strong><br><span class="muted small mono">${esc(f.rule)}</span></td>
    <td>${esc(f.message)}${refs ? `<div class="refs">${refs}</div>` : ''}</td>
    <td class="fix">${esc(f.fix)}</td></tr>`;
}

export function renderGtmHtml(a: GtmAnalysis, generatedAt = new Date()): string {
  const n = counts(a);
  const flagged = new Map<string, GtmSeverity>();
  for (const f of a.findings) {
    for (const r of f.refs.filter((x) => x.kind === 'tag')) {
      const prev = flagged.get(r.name);
      if (!prev || (prev !== 'error' && f.severity === 'error') || (prev === 'info' && f.severity === 'warning')) flagged.set(r.name, f.severity);
    }
  }
  const names = new Map(Object.entries(a.triggerNames));

  const byRule = new Map<string, number>();
  for (const f of a.findings.filter((x) => x.severity !== 'info')) byRule.set(f.rule, (byRule.get(f.rule) ?? 0) + 1);
  const ruleCards = [...byRule].sort((x, y) => y[1] - x[1])
    .map(([rule, count]) => `<div class="card small-card"><div class="n">${count}</div><div class="muted">${esc(GTM_RULE_LABELS[rule] ?? rule)}</div></div>`).join('');

  const vendors = Object.entries(a.stats.byVendor).sort((x, y) => y[1] - x[1])
    .map(([v, c]) => `<span class="dest ${esc(v)}">${esc(vendorLabel(v))}</span> ${c}`).join(' &nbsp; ');

  const tagRows = [...a.tags].sort((x, y) => Number(!!x.tag.paused) - Number(!!y.tag.paused) || x.tag.name.localeCompare(y.tag.name)).map((t) => {
    const sev = flagged.get(t.tag.name);
    return `<tr class="${t.tag.paused ? 'paused' : ''}">
      <td>${sev ? `<span class="dot ${sev}" title="${sev}"></span>` : '<span class="dot"></span>'}${esc(t.tag.name)}${t.tag.paused ? ' <span class="muted small">(paused)</span>' : ''}</td>
      <td><span class="dest ${esc(t.vendor)}">${esc(vendorLabel(t.vendor))}</span> <span class="muted small">${esc(KIND_LABEL[t.kind])}</span></td>
      <td class="mono small">${esc(t.events.join(', '))}</td>
      <td class="small">${triggerNames(t, names)}</td>
      <td class="small">${consentCell(t)}</td>
      <td class="muted small">${esc(t.source === 'builtin' ? t.tag.type : t.source === 'html' ? 'Custom HTML' : t.source)}</td></tr>`;
  }).join('');

  return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>GTM audit · ${esc(a.container.publicId)}</title>
<style>
${REPORT_CSS}</style></head><body><main>
<h1>GTM container audit</h1>
<div class="muted">${esc(a.container.name || a.container.publicId)} · <span class="mono">${esc(a.container.publicId)}</span>${a.container.versionId ? ` · version ${esc(a.container.versionId)}` : ''} · ${esc(generatedAt.toLocaleString('en-GB'))}</div>
<div class="verdict ${n.error ? 'bad' : 'good'}">${n.error ? `${n.error} error(s) to fix before trusting this container` : 'No errors found'}</div>
<div class="cards">
  <div class="card err"><div class="n">${n.error}</div><div class="muted">errors</div></div>
  <div class="card warn"><div class="n">${n.warning}</div><div class="muted">warnings</div></div>
  <div class="card info"><div class="n">${n.info}</div><div class="muted">notes</div></div>
  <div class="card"><div class="n">${a.stats.activeTags}</div><div class="muted">active tags (${a.stats.pausedTags} paused)</div></div>
  <div class="card"><div class="n">${a.stats.triggers} / ${a.stats.variables}</div><div class="muted">triggers / variables</div></div>
</div>
<p class="small" style="margin-top:14px">${vendors} &nbsp;·&nbsp; Consent Mode: ${a.stats.usesConsentMode ? 'used' : 'not used'}</p>
${ruleCards ? `<h2>Problems by type</h2><div class="cards">${ruleCards}</div>` : ''}
<h2>Findings</h2>
${a.findings.length ? `<table><thead><tr><th>Severity</th><th>Check</th><th>What is wrong</th><th>How to fix</th></tr></thead><tbody>${a.findings.map(findingRow).join('')}</tbody></table>` : '<p>Nothing to report.</p>'}
<h2>Tag inventory</h2>
<table><thead><tr><th>Tag</th><th>Vendor</th><th>Events</th><th>Fires on</th><th>Consent</th><th>Type</th></tr></thead><tbody>${tagRows}</tbody></table>
<footer>Generated by TagProof. Static analysis of the container export: it shows what the configuration does, not what the site sends. Run journeys (<span class="mono">tagproof run</span>) to see the live hits.</footer>
</main></body></html>`;
}

// ---------- JSON (tools, diffs between container versions) ----------

export function gtmToJson(a: GtmAnalysis): unknown {
  return {
    tool: 'tagproof-gtm',
    container: a.container,
    stats: a.stats,
    summary: counts(a),
    findings: a.findings,
    tags: a.tags.map((t) => ({
      id: t.tag.tagId,
      name: t.tag.name,
      type: t.tag.type,
      vendor: t.vendor,
      kind: t.kind,
      source: t.source,
      paused: !!t.tag.paused,
      events: t.events,
      trackingIds: t.trackingIds,
      params: [...t.params].sort(),
      firesOn: (t.tag.firingTriggerId ?? []).map((id) => a.triggerNames[id] ?? id),
      blockedBy: (t.tag.blockingTriggerId ?? []).map((id) => a.triggerNames[id] ?? id),
      consent: t.tag.consentSettings?.consentStatus ?? 'NOT_SET',
    })),
  };
}
