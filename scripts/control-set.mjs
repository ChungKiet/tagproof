// Runs the control set (test/control/cases.mjs): pages whose right answer was written down first.
// For each page, a recorder that uses none of TagProof's code notes what leaves the browser, then TagProof runs and
// its report is compared with the written answer. Needs `npm run build` first.
//   node scripts/control-set.mjs [part of a case id] [--json file] [--part 1/2]
import { spawn } from 'node:child_process';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { chromium } from 'playwright';
import { stringify } from 'yaml';
import { cases } from '../test/control/cases.mjs';

const args = process.argv.slice(2);
const jsonAt = args.indexOf('--json');
const jsonFile = jsonAt < 0 ? undefined : args.splice(jsonAt, 2)[1];
// --part 1/2: every second case, starting with the first; the parts together are the whole set.
const partAt = args.indexOf('--part');
const [part, parts] = partAt < 0 ? [1, 1] : args.splice(partAt, 2)[1].split('/').map(Number);
if (!(part >= 1 && part <= parts)) throw new Error('--part takes a number like 1/2');
const wanted = cases.filter((c) => !args[0] || c.id.includes(args[0])).filter((_, i) => i % parts === part - 1);
const sorted = (a) => [...a].sort();
const same = (a, b) => JSON.stringify(sorted(a)) === JSON.stringify(sorted(b));

function serve(pages) {
  const server = createServer((req, res) => {
    const page = pages[new URL(req.url, 'http://x').pathname];
    const { status, body } = page === undefined ? { status: 404, body: '' } : typeof page === 'string' ? { status: 200, body: page } : page;
    res.writeHead(status, { 'content-type': 'text/html; charset=utf-8' }).end(`<!doctype html><meta charset="utf-8"><link rel="icon" href="data:,">${body}`);
  });
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve({ url: `http://127.0.0.1:${server.address().port}`, close: () => server.close() })));
}

const text = (...parts) => parts.filter((p) => p !== undefined && p !== null && p !== '').join(' ');
const pushText = (p) => text('datalayer', p.event, p.ecommerce?.value, `items=${p.ecommerce?.items?.length}`, `again=${p.again?.value}/${p.again?.items?.length}`);

/** Reads the three formats straight from the request, separately from src/parsers. */
function decode(request) {
  const url = new URL(request.url());
  const body = request.postData() ?? '';
  if (url.pathname.endsWith('/g/collect')) return body.split('\r\n').map((l) => new URLSearchParams(l)).map((q) => text('ga4', q.get('en'), q.get('epn.value') ?? q.get('ep.value'), q.get('ep.transaction_id')));
  if (url.host === 'www.facebook.com') return [text('meta', url.searchParams.get('ev'), url.searchParams.get('cd[value]'), url.searchParams.get('eid'))];
  if (url.host === 'analytics.tiktok.com') { const j = JSON.parse(body); return [text('tiktok', j.event, j.properties.value, j.event_id)]; }
  return [];
}

/** Plain Playwright: same clicks, long waits, no TagProof. dataLayer pushes are copied as JSON while they happen. */
async function record(browser, c, base) {
  const page = await browser.newPage();
  const sent = [];
  await page.route((u) => !u.href.startsWith(base) || u.pathname.endsWith('/g/collect'), (r) => r.fulfill({ status: 204, body: '' }));
  page.on('request', (r) => sent.push(...decode(r)));
  await page.exposeFunction('controlPush', (p) => { sent.push(pushText(JSON.parse(p))); });
  await page.addInitScript(() => {
    const dl = window.dataLayer = [];
    dl.push = function (...a) {
      for (const p of a) { const open = []; window.controlPush(JSON.stringify(p, function (k, v) { while (open.length && open.at(-1) !== this) open.pop(); if (open.includes(v)) return undefined; if (v && typeof v === 'object') open.push(v); return v; })); }
      return Array.prototype.push.apply(this, a);
    };
  });
  try {
    for (const s of c.steps) {
      if (s.goto) await page.goto(base + s.goto);
      else if (s.reload) await page.reload();
      else if (s.fill) await page.fill(s.fill.selector, s.fill.value, { timeout: 2000 });
      else await page.click(s.click, { timeout: 2000 });
      await page.waitForTimeout(400);
    }
    await page.waitForTimeout(c.recordMs ?? 4000);
  } catch { /* the page has no such button: what was sent so far is the answer */ }
  await page.close();
  return sent;
}

async function tagproof(c, base) {
  const dir = await mkdtemp(path.join(os.tmpdir(), 'tagproof-control-'));
  try {
    await writeFile(path.join(dir, 'journeys.yaml'), stringify({ base_url: base, devices: ['desktop-chrome'], vendor_scripts: 'stub', journeys: [{ name: c.id, places_order: false, steps: c.steps }] }));
    await writeFile(path.join(dir, 'plan.yaml'), stringify({ name: c.id, events: c.events, ...(c.consent ? { consent: c.consent } : {}), ...(c.consistency ? { consistency: c.consistency } : {}) }));
    let log = '';
    await new Promise((resolve) => {
      const p = spawn(process.execPath, ['dist/cli.js', 'run', '-j', path.join(dir, 'journeys.yaml'), '-p', path.join(dir, 'plan.yaml'), '--out', dir]);
      p.stdout.on('data', (d) => (log += d)); p.stderr.on('data', (d) => (log += d));
      p.on('exit', resolve);
    });
    const report = await readFile(path.join(dir, 'report.json'), 'utf8').then(JSON.parse).catch(() => { throw new Error(log.trim() || 'no report'); });
    return {
      sent: report.runs.flatMap((r) => r.hits).map((h) => (h.destination === 'datalayer' ? pushText(JSON.parse(h.request.body)) : text(h.destination, h.event, h.params.value, h.params.transaction_id ?? h.eventId))),
      findings: report.issues.map((i) => text(i.rule, i.planEvent ?? (/^(pii_leak|consent_)/.test(i.rule) ? i.fingerprint.match(/\b(ga4|meta|tiktok|gads)\b/)?.[0] : undefined))),
      status: report.summary.status,
      words: report.issues.map((i) => i.message).join('\n'),
    };
  } finally { await rm(dir, { recursive: true, force: true }); }
}

const browser = await chromium.launch();
const results = [];
for (const c of wanted) {
  const site = await serve(c.pages);
  const problems = [];
  const r = { id: c.id, group: c.group, about: c.about, caught: 0, missed: [], falseAlarms: [], problems, ...(c.knownLimit ? { knownLimit: c.knownLimit } : {}) };
  try {
    const recorded = await record(browser, c, site.url);
    // The written answer itself is checked first: if the page does something else, the case is wrong, not TagProof.
    if (!same(recorded, c.answer.sent)) problems.push(`the recorder saw ${JSON.stringify(recorded)}, the answer says ${JSON.stringify(c.answer.sent)}`);
    const got = await tagproof(c, site.url);
    if (!same(got.sent, c.answer.sent)) problems.push(`TagProof saw ${JSON.stringify(got.sent)}, the answer says ${JSON.stringify(c.answer.sent)}`);
    const left = [...got.findings];
    for (const f of c.answer.findings) { const i = left.indexOf(f); if (i < 0) r.missed.push(f); else { left.splice(i, 1); r.caught++; } }
    r.falseAlarms = left;
    if (got.status !== c.answer.status) problems.push(`status ${got.status}, the answer says ${c.answer.status}`);
    if (c.answer.never?.test(got.words)) problems.push(`the report claims more than the browser can show: ${got.words.match(c.answer.never)[0]}`);
  } catch (e) { r.notRun = String(e.message ?? e); }
  site.close();
  results.push(r);
  const ok = !r.notRun && !problems.length && !r.missed.length && !r.falseAlarms.length;
  console.log(`${ok ? '✓' : '✗'} ${c.id.padEnd(26)} ${c.about}`);
  for (const line of [...problems, ...r.missed.map((m) => `missed: ${m}`), ...r.falseAlarms.map((f) => `false alarm: ${f}`), ...(r.notRun ? [`not run: ${r.notRun}`] : []), ...(c.knownLimit ? [ok ? 'marked as a known limit, but the answer is right now: remove the mark' : `known limit: ${c.knownLimit}`] : [])]) console.log(`    ${line}`);
}
await browser.close();

const row = (name, list) => {
  const right = list.filter((r) => !r.notRun && !r.problems.length && !r.missed.length && !r.falseAlarms.length).length;
  const sum = (f) => list.reduce((n, r) => n + f(r), 0);
  return [name, `${right}/${list.length}`, sum((r) => r.caught), sum((r) => r.missed.length), sum((r) => r.falseAlarms.length), list.filter((r) => r.notRun).length];
};
const groups = Object.entries(Object.groupBy?.(results, (r) => r.group) ?? results.reduce((o, r) => ({ ...o, [r.group]: [...(o[r.group] ?? []), r] }), {}));
const table = [['Group', 'Cases right', 'Problems found', 'Missed', 'False alarms', 'Not run'], ...groups.map(([g, l]) => row(g, l)), row('All', results)];
console.log('\n' + table.map((l) => l.map((x, i) => String(x).padEnd(i ? 15 : 18)).join('')).join('\n'));
if (jsonFile) await writeFile(jsonFile, JSON.stringify(results, null, 1));
const isRight = (r) => !r.notRun && !r.problems.length && !r.missed.length && !r.falseAlarms.length;
// A known limit that turned out right fails too, so the mark cannot outlive the limit.
const wrong = results.filter((r) => isRight(r) === Boolean(r.knownLimit)).length;
// The log of a run on GitHub needs a sign-in, its notes do not.
if (process.env.GITHUB_ACTIONS) for (const r of results) if (isRight(r) === Boolean(r.knownLimit)) console.log(`::error title=${r.id}::${JSON.stringify({ problems: r.problems, missed: r.missed, falseAlarms: r.falseAlarms, notRun: r.notRun }).slice(0, 1500)}`);
process.exit(wrong || !results.length ? 1 : 0);
