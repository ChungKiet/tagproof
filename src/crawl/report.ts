import { esc } from '../gtm/report.js';
import { REPORT_CSS } from '../look.js';
import { VENDOR_SHORT } from '../vendors.js';
import type { Destination } from '../types.js';
import { CRAWL_RULE_LABELS, pathOf, redactUrl, type CrawlAudit, type CrawlFinding } from './audit.js';
import type { CrawlResult, PageVisit } from './crawler.js';

const plural = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

const cell = (s: string) => s.replace(/\|/g, '\\|').replace(/\n/g, ' ');

export function renderCrawlMarkdown(c: CrawlResult, a: CrawlAudit, max = 30): string {
  const s = a.summary;
  const lines = [
    `## Site tracking audit: ${c.origin}`,
    '',
    `${s.errors ? `**${s.errors} error(s)**` : 'No errors'}, ${s.warnings} warning(s) · ${s.pages} page(s) visited across ${s.templates} template(s)`,
    '',
  ];
  if (a.findings.length) {
    lines.push('| | Check | Finding |', '|---|---|---|');
    for (const f of a.findings.slice(0, max)) lines.push(`| ${f.severity === 'error' ? '❌' : '⚠️'} | ${CRAWL_RULE_LABELS[f.rule] ?? f.rule} | ${cell(f.message)} |`);
    if (a.findings.length > max) lines.push('', `…and ${a.findings.length - max} more.`);
  }
  return lines.join('\n') + '\n';
}

function findingRow(f: CrawlFinding): string {
  const shown = f.pages.slice(0, 5).map((u) => `<a class="mono small" href="${esc(redactUrl(u))}">${esc(pathOf(u))}</a>`).join('<br>');
  return `<tr><td><span class="pill ${f.severity}">${f.severity}</span></td>
    <td><strong>${esc(CRAWL_RULE_LABELS[f.rule] ?? f.rule)}</strong><br><span class="muted small mono">${esc(f.rule)}</span></td>
    <td>${esc(f.message)}</td>
    <td>${shown}${f.pages.length > 5 ? `<br><span class="muted small">+${f.pages.length - 5} more</span>` : ''}</td></tr>`;
}

const hitSummary = (p: PageVisit) => {
  const counts = new Map<string, number>();
  for (const h of p.hits.filter((x) => x.destination !== 'datalayer')) {
    const k = `${h.destination}|${h.event}`;
    counts.set(k, (counts.get(k) ?? 0) + 1);
  }
  return [...counts].map(([k, n]) => {
    const [d, e] = k.split('|');
    return `<span class="dest ${esc(d)}">${esc(VENDOR_SHORT[d as Destination] ?? d)}</span> ${esc(e)}${n > 1 ? ` ×${n}` : ''}`;
  }).join('<br>') || '<span class="muted">none</span>';
};

export function renderCrawlHtml(c: CrawlResult, a: CrawlAudit): string {
  const s = a.summary;
  const byRule = new Map<string, number>();
  for (const f of a.findings) byRule.set(f.rule, (byRule.get(f.rule) ?? 0) + 1);
  const ruleCards = [...byRule].sort((x, y) => y[1] - x[1])
    .map(([rule, n]) => `<div class="card small-card"><div class="n">${n}</div><div class="muted">${esc(CRAWL_RULE_LABELS[rule] ?? rule)}</div></div>`).join('');
  const skippedTotal = Object.values(c.skipped).reduce((x, y) => x + y, 0);
  const list = (xs: string[]) => xs.length ? xs.map((x) => `<span class="mono small">${esc(x)}</span>`).join('<br>') : '<span class="muted">none</span>';

  const templateRows = a.templates.map((t) => `<tr>
    <td>${t.errors ? '<span class="dot error"></span>' : t.warnings ? '<span class="dot warning"></span>' : '<span class="dot"></span>'}<span class="mono">${esc(t.template)}</span><br><a class="muted small" href="${esc(redactUrl(t.example))}">example</a></td>
    <td>${t.visited}${t.skipped ? ` <span class="muted small">(+${t.skipped} not visited)</span>` : ''}</td>
    <td>${list(t.containers)}</td><td>${list(t.ga4Ids)}</td><td>${list(t.pixels)}</td>
    <td class="mono small">${t.pageViews.length ? esc([...new Set(t.pageViews)].join(' / ')) : '–'}</td>
    <td>${t.errors ? `<span class="pill error">${t.errors}</span> ` : ''}${t.warnings ? `<span class="pill warning">${t.warnings}</span>` : ''}${!t.errors && !t.warnings ? '<span class="muted">ok</span>' : ''}</td></tr>`).join('');

  const pageRows = c.pages.map((p) => `<tr>
    <td><a class="mono small" href="${esc(redactUrl(p.url))}">${esc(pathOf(p.url))}</a><br><span class="muted small">${esc(p.title)}</span></td>
    <td class="small">${p.error ? `<span class="pill error">failed</span>` : esc(p.status ?? '')}</td>
    <td class="small mono">${esc(p.template)}</td>
    <td class="small">${p.loaders.map((l) => esc(l.id || l.kind)).join('<br>') || '<span class="muted">none</span>'}</td>
    <td class="small">${hitSummary(p)}</td>
    <td class="small">${p.pageErrors.length ? `<span class="pill warning">${plural(p.pageErrors.length, 'JS error')}</span>` : ''}</td></tr>`).join('');

  return `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Site tracking audit · ${esc(c.origin)}</title>
<style>${REPORT_CSS}</style></head><body><header><div class="in">
<h1>Site tracking audit</h1>
<div class="verdict ${s.errors ? 'bad' : 'good'}">${s.errors ? `${plural(s.errors, 'site-wide tracking error')}` : 'No errors found'}</div>
<div class="muted"><span class="mono">${esc(c.origin)}</span>, ${esc(new Date(c.startedAt).toLocaleString('en-GB'))}, ${(c.durationMs / 1000).toFixed(1)}s, first-visit crawl on ${esc(c.options.device)}${c.options.consentClick ? `, then accepting cookies (${esc(c.options.consentClick)})` : ''}</div>
</div></header><main>
<div class="cards">
  <div class="card err"><div class="n">${s.errors}</div><div class="muted">errors</div></div>
  <div class="card warn"><div class="n">${s.warnings}</div><div class="muted">warnings</div></div>
  <div class="card"><div class="n">${s.pages}</div><div class="muted">pages visited${skippedTotal ? ` (+${skippedTotal} sampled out)` : ''}</div></div>
  <div class="card"><div class="n">${s.templates}</div><div class="muted">page templates</div></div>
  <div class="card"><div class="n">${c.sitemapUrls}</div><div class="muted">URLs in sitemap</div></div>
</div>
<p class="small" style="margin-top:14px">Site baseline (what most pages load): containers ${esc(a.baseline.containers.join(', ') || 'none')}; gtag.js ${esc(a.baseline.gtag.join(', ') || 'none')}; GA4 ${esc(a.baseline.ga4Ids.join(', ') || 'none')}; Meta ${esc(a.baseline.metaPixels.join(', ') || 'none')}; TikTok ${esc(a.baseline.tiktokPixels.join(', ') || 'none')}</p>
${ruleCards ? `<h2>Problems by type</h2><div class="cards">${ruleCards}</div>` : ''}
<h2>Findings</h2>
${a.findings.length ? `<table><thead><tr><th>Severity</th><th>Check</th><th>What is wrong</th><th>Pages</th></tr></thead><tbody>${a.findings.map(findingRow).join('')}</tbody></table>` : '<p>Nothing to report.</p>'}
<h2>Templates</h2>
<table><thead><tr><th>Template</th><th>Pages</th><th>Containers</th><th>GA4</th><th>Pixels</th><th>page_view / load</th><th>Findings</th></tr></thead><tbody>${templateRows}</tbody></table>
<h2>Pages</h2>
<table><thead><tr><th>Page</th><th>Status</th><th>Template</th><th>Libraries</th><th>Hits</th><th></th></tr></thead><tbody>${pageRows}</tbody></table>
<footer>Generated by TagProof. Each page is opened in a fresh browser (a first visit, no stored consent); tracking hits are answered locally unless --passthrough is used, so nothing reaches your analytics. Only crawl sites you own or are authorised to test.</footer>
</main></body></html>`;
}

export function crawlToJson(c: CrawlResult, a: CrawlAudit): unknown {
  return {
    tool: 'tagproof-crawl',
    origin: c.origin,
    startedAt: c.startedAt,
    durationMs: c.durationMs,
    options: c.options,
    summary: a.summary,
    baseline: a.baseline,
    findings: a.findings.map((f) => ({ ...f, pages: f.pages.map(redactUrl) })),
    templates: a.templates.map((t) => ({ ...t, example: redactUrl(t.example) })),
    skipped: c.skipped,
    pages: c.pages.map((p) => ({
      url: redactUrl(p.url), finalUrl: redactUrl(p.finalUrl), status: p.status, title: p.title, template: p.template, depth: p.depth, source: redactUrl(p.source),
      error: p.error, loaders: p.loaders, pageErrors: p.pageErrors, consentClicked: p.consentClicked,
      hits: p.hits.map((h) => ({ destination: h.destination, event: h.event, trackingId: h.trackingId, phase: h.stepIndex ? 'after_consent' : 'first_load', gcs: h.consentSignal?.raw })),
    })),
  };
}
