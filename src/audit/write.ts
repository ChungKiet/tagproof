/** Write everything an audit produces to a directory. */
import { readFile, stat, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { chromium } from 'playwright';
import { renderAuditHtml, renderAuditMarkdown, type Branding } from './report.js';
import { printOnePage, renderOnePage } from './one-page.js';
import { renderVerification } from './verification.js';
import type { AuditReport } from './types.js';
import { lineDiff } from '../util.js';

const MIME: Record<string, string> = { '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.svg': 'image/svg+xml', '.webp': 'image/webp', '.gif': 'image/gif' };

export async function imageUri(file: string): Promise<string> {
  const type = MIME[path.extname(file).toLowerCase()];
  if (!type) throw new Error(`${file}: the logo must be a PNG, JPEG, SVG, WebP or GIF file`);
  if ((await stat(file)).size > 1024 * 1024) throw new Error(`${file}: the logo must be smaller than 1 MB`);
  return `data:${type};base64,${(await readFile(file)).toString('base64')}`;
}

export interface WriteOptions { dir: string; brandName?: string; brandLogo?: string; pdf?: boolean;
  /**
   * The plan and the journeys may have been edited since the last audit into this directory. With this set, such a file
   * stays, the new one is written next to it (`tracking-plan.new.yaml`), and the lines that differ are handed over.
   */
  onKept?: (kept: { file: string; proposal: string; changes: string[] }) => void;
}

export async function writeAudit(report: AuditReport, files: { journeys: string; plan: string } | null, o: WriteOptions): Promise<string[]> {
  const written: string[] = [];
  const put = async (name: string, data: string) => { await writeFile(path.join(o.dir, name), data); written.push(name); };
  const screenshots = new Map<string, string>();
  for (const s of report.visits.flatMap((v) => v.steps)) {
    if (s.screenshot) await imageUri(path.join(o.dir, s.screenshot)).then((uri) => screenshots.set(s.screenshot!, uri), () => undefined);
  }
  const branding: Branding = { name: o.brandName, logo: o.brandLogo ? await imageUri(o.brandLogo) : undefined, screenshots, pdf: o.pdf };
  const html = renderAuditHtml(report, branding);
  await put('audit.json', JSON.stringify(report, null, 2));
  await put('audit.html', html);
  if (report.compared) await put('verification.html', renderVerification(report));
  await put('audit.md', renderAuditMarkdown(report));
  if (files) {
    for (const [name, data] of [['journeys', files.journeys], ['tracking-plan', files.plan]]) {
      const old = o.onKept ? await readFile(path.join(o.dir, `${name}.yaml`), 'utf8').catch(() => null) : null;
      const changes = old === null ? [] : lineDiff(old, data);
      if (!changes.length) { await put(`${name}.yaml`, data); continue; }
      await put(`${name}.new.yaml`, data);
      o.onKept!({ file: `${name}.yaml`, proposal: `${name}.new.yaml`, changes });
    }
  }
  if (o.pdf) {
    const browser = await chromium.launch();
    try {
      // The report brings everything it needs. Nothing in it, however it got there, reaches the network from here.
      const page = await browser.newPage({ offline: true });
      await page.setContent(html, { waitUntil: 'load' });
      // Paper cannot be clicked: show the evidence, leave out the step-by-step pictures.
      await page.evaluate(() => { document.querySelectorAll('.finding details').forEach((d) => { (d as HTMLDetailsElement).open = true; }); document.querySelectorAll('.visits, .ticket').forEach((d) => d.remove()); });
      await page.pdf({ path: path.join(o.dir, 'audit.pdf'), format: 'A4', printBackground: true, preferCSSPageSize: true });
      written.push('audit.pdf');
      await writeFile(path.join(o.dir, 'summary.pdf'), await printOnePage(page, renderOnePage(report, branding)));
      written.push('summary.pdf');
    } finally { await browser.close(); }
  }
  return written;
}
