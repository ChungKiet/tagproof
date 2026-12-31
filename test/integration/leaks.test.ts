/**
 * Made-up personal data and keys are put where shops leak them, then every command runs as a person runs it. Nothing of
 * them may be left in anything it writes or prints. Needs `npm run build` first.
 */
import { takePicture } from '../../src/picture.js';
import { hide } from '../../src/hide.js';
import { spawn } from 'node:child_process';
import { mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { chromium, type Browser } from 'playwright';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { leaksIn, SEED, seeded } from '../fixtures/seeded.mjs';

let site: Awaited<ReturnType<typeof seeded>>, dir = '', browser: Browser;
beforeAll(async () => { site = await seeded(); dir = await mkdtemp(path.join(os.tmpdir(), 'tp-leaks-')); browser = await chromium.launch(); }, 60_000);
afterAll(async () => { await browser?.close(); await site.close(); await rm(dir, { recursive: true, force: true }); });

/** Runs the command line tool. Not synchronously: the shop answers from this process. */
const cli = (...args: string[]) => new Promise<{ code: number | null; said: string }>((done) => {
  const p = spawn(process.execPath, ['dist/cli.js', ...args], { env: { ...process.env, NO_COLOR: '1' } });
  let said = '';
  p.stdout.on('data', (d) => { said += d; }); p.stderr.on('data', (d) => { said += d; });
  p.on('exit', (code) => done({ code, said }));
});

const filesOf = async (d: string) => (await readdir(d, { recursive: true, withFileTypes: true })).filter((f) => f.isFile()).map((f) => path.join(f.parentPath, f.name));
const isPicture = (f: string) => /\.(png|jpe?g)$/.test(f);
/** What each file still shows, by name. Files a person wrote themselves are not outputs. */
async function leaks(d: string, said: string): Promise<Record<string, string[]>> {
  const out: Record<string, string[]> = {};
  for (const f of await filesOf(d)) {
    if (isPicture(f) || f.endsWith('.pdf')) continue;
    const found = leaksIn(await readFile(f, 'utf8'));
    if (found.length) out[path.basename(f)] = found;
  }
  if (leaksIn(said).length) out['(printed)'] = leaksIn(said);
  return out;
}
/** Pixels in the colour in which the shop shows personal data. */
async function shown(picture: string): Promise<number> {
  const page = await browser.newPage();
  try {
    return await page.evaluate(async (src) => {
      const img = new Image(); img.src = src; await img.decode();
      const c = document.createElement('canvas'); c.width = img.width; c.height = img.height;
      const x = c.getContext('2d')!; x.drawImage(img, 0, 0);
      const { data } = x.getImageData(0, 0, c.width, c.height);
      let n = 0;
      for (let i = 0; i < data.length; i += 4) if (data[i] > 200 && data[i + 1] < 90 && data[i + 2] > 200) n++;
      return n;
    }, `data:image/${picture.endsWith('.png') ? 'png' : 'jpeg'};base64,${(await readFile(picture)).toString('base64')}`);
  } finally { await page.close(); }
}

const PLAN = `
name: seeded
consent: { required: false }
events:
  - { id: ga4.page_view, destination: ga4, event: page_view }
  - { id: ga4.lead, destination: ga4, event: generate_lead }
`;
const JOURNEYS = (base: string) => `
base_url: ${base}
settle_ms: 150
late_events_ms: 300
vendor_scripts: stub
screenshots: true
other_tools: true
journeys:
  - name: contact
    steps:
      - goto: /?token=${SEED.urlToken}
        expect: [ga4.page_view]
      - goto: /account/activate/${SEED.pathKey}
      - goto: /contact?email=${encodeURIComponent(SEED.email)}
      - fill: { selector: '#who', value: '${SEED.typedName}' }
      - fill: { selector: '#mail', value: '${SEED.email}' }
      - fill: { selector: '#tel', value: '${SEED.phone}' }
      - fill: { selector: '#pw', value: '${SEED.password}' }
      - click: '#send'
        expect: [ga4.lead]
      - click: '#cover'
`;

describe('seeded personal data and keys', () => {
  it('covers pixels from canvas, images and CSS, including open shadow roots', async () => {
    const p = await browser.newPage();
    try {
      await p.setContent('<canvas width="320" height="60"></canvas><div id="shadow"></div><div id="bg" style="width:320px;height:60px"></div>');
      await p.evaluate(async () => {
        const c = document.querySelector('canvas')!;
        const g = c.getContext('2d')!;
        g.font = 'bold 26px sans-serif';
        g.fillStyle = '#f0f';
        g.fillText('test@example.invalid', 10, 35);
        const img = new Image();
        img.src = c.toDataURL();
        document.querySelector('#shadow')!.attachShadow({ mode: 'open' }).append(img);
        await img.decode();
        document.getElementById('bg')!.style.backgroundImage = 'url(' + img.src + ')';
      });
      for (const ext of ['png', 'jpg']) {
        const file = path.join(dir, 'media.' + ext);
        await p.screenshot({ path: file });
        expect(await shown(file)).toBeGreaterThan(100);
        expect(await takePicture(p, p.context(), file, (t) => hide(t) !== t)).toBe(true);
        expect(await shown(file)).toBe(0);
      }
    } finally { await p.close(); }
  });

  it('stay out of everything a scan writes and prints', async () => {
    const [plan, journeys, out] = ['plan.yaml', 'journeys.yaml', 'run'].map((n) => path.join(dir, n));
    await writeFile(plan, PLAN);
    await writeFile(journeys, JOURNEYS(site.url.replace('//', `//shop:${SEED.basic}@`)));
    const { said, code } = await cli('run', '-p', plan, '-j', journeys, '-o', out, '--progress-json');
    expect(code, said).toBe(1);
    const report = JSON.parse(await readFile(path.join(out, 'report.json'), 'utf8'));
    expect(report.issues.map((i: { rule: string }) => i.rule)).toContain('pii_leak'); // it was there, and is still reported
    expect(report.runs[0].steps).toHaveLength(9); // up to the click that cannot work, whose error quotes the page
    const pictures = (await filesOf(out)).filter(isPicture);
    expect(pictures.length).toBeGreaterThan(5);
    expect(await leaks(out, said)).toEqual({});
    for (const p of pictures) expect(await shown(p), path.basename(p)).toBe(0);
  }, 120_000);

  it('stay out of an audit', async () => {
    const out = path.join(dir, 'audit');
    const { said } = await cli('audit', `${site.url}/?token=${SEED.urlToken}`, '-o', out, '--allow-private', '--stub-libraries', '--settle', '300', '--max-pages', '6', '--pdf');
    const files = await filesOf(out);
    expect(files.map((f) => path.basename(f)), said).toEqual(expect.arrayContaining(['audit.json', 'audit.html', 'audit.md', 'audit.pdf', 'journeys.yaml']));
    // The visits cannot be repeated without the key of the start address. The file says so on its first line.
    const { 'journeys.yaml': kept, ...rest } = await leaks(out, said);
    expect(rest).toEqual({});
    expect(kept).toEqual(['urlToken']);
    expect(await readFile(path.join(out, 'journeys.yaml'), 'utf8')).toMatch(/^# Keep this file to yourself: .*token/);
    for (const p of files.filter(isPicture)) expect(await shown(p), path.basename(p)).toBe(0);
  }, 180_000);

  it('omits screenshots from the public audit files, including the HTML used for PDF', async () => {
    const out = path.join(dir, 'public');
    const { said } = await cli('audit', site.url, '-o', out, '--allow-private', '--stub-libraries',
      '--settle', '300', '--max-pages', '2', '--pdf', '--no-screenshots');
    const files = await filesOf(out);
    expect(files.map((f) => path.basename(f)), said).toEqual(expect.arrayContaining(['audit.json', 'audit.html', 'audit.pdf']));
    expect(files.filter(isPicture)).toEqual([]);
    expect(await readFile(path.join(out, 'audit.json'), 'utf8')).not.toContain('"screenshot":');
    expect(await readFile(path.join(out, 'audit.html'), 'utf8')).not.toMatch(/data:image\/(png|jpeg);base64,/);
  }, 180_000);

  it('stay out of a crawl', async () => {
    const out = path.join(dir, 'crawl');
    const { said } = await cli('crawl', '-u', `${site.url}/?token=${SEED.urlToken}`, '-o', out, '--stub-libraries', '--settle', '300');
    expect(await leaks(out, said)).toEqual({});
  }, 120_000);

  it('stay out of the audit of a GTM container', async () => {
    const out = path.join(dir, 'gtm'), file = path.join(dir, 'container.json');
    const c = JSON.parse(await readFile('examples/demo-shop/gtm-container.json', 'utf8'));
    const v = c.containerVersion;
    v.variable.push({ variableId: '901', name: 'CAPI token', type: 'c', parameter: [{ type: 'TEMPLATE', key: 'value', value: SEED.accessToken }] });
    v.tag.push({ tagId: '902', name: `Pixel of ${SEED.email}`, type: 'html', parameter: [{ type: 'TEMPLATE', key: 'html', value: `<script>fetch('https://x.example/?access_token=${SEED.apiKey}&mail=${SEED.email}')</script>` }] });
    await writeFile(file, JSON.stringify(c));
    const { said } = await cli('gtm', '-c', file, '-o', out);
    expect(await leaks(out, said)).toEqual({});
  }, 60_000);
});
