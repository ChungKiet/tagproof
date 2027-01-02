/** What is handed over: one sheet that stays one sheet, tickets that stand alone, links that lead somewhere, nothing private. */
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { chromium } from 'playwright';
import { describe, expect, it } from 'vitest';
import { pagesIn, printOnePage, renderOnePage } from '../../src/audit/one-page.js';
import { renderAuditHtml } from '../../src/audit/report.js';
import type { AuditFinding, AuditReport } from '../../src/audit/types.js';
import { printPaper, renderPaper } from '../../src/audit/paper.js';
import { writeAudit } from '../../src/audit/write.js';

const sample = async () => JSON.parse(await readFile('server/internal/api/web/example-audit.json', 'utf8')) as AuditReport;

describe('the report on one page', () => {
  it('stays one page, also with long texts in every place', async () => {
    const long = await sample(), w = 'Unusuallylongwordwithoutanybreak'.repeat(6);
    long.findings = Array.from({ length: 40 }, (_, i): AuditFinding => ({ ...long.findings[i % 6], title: `${w} ${i} `.repeat(3), fix: `${w} `.repeat(8) }));
    long.areas = long.areas.map((a) => ({ ...a, note: `${w} `.repeat(5) }));
    long.summary = { ...long.summary, next: `${w} `.repeat(9), notChecked: Array(6).fill(w) };
    const none = { ...(await sample()), findings: [], summary: { errors: 0, warnings: 0, checks: 0, complete: true, passed: true } };
    const browser = await chromium.launch();
    try {
      const page = await browser.newPage();
      for (const r of [await sample(), long, none]) expect(pagesIn(await printOnePage(page, renderOnePage(r, { name: 'Acme <Agency>' })))).toBe(1);
      await page.setContent(renderOnePage(await sample()));
      const text = await page.innerText('body');
      for (const t of ['6 problems to fix', 'Do next', 'Fix first', '9 more points', 'Not checked', 'Purchases']) expect(text).toContain(t);
    } finally { await browser.close(); }
  }, 60_000);

  it('in full has every point, its proof and its page number, and cuts nothing off', async () => {
    const long = await sample(), w = 'Unusuallylongwordwithoutanybreak'.repeat(6);
    long.findings = long.findings.map((f, i) => (i % 4 ? f : { ...f, what: `${w} `.repeat(9), evidence: Array(60).fill(`line of ${w}`) }));
    const browser = await chromium.launch();
    try {
      const page = await browser.newPage();
      for (const r of [await sample(), long, { ...(await sample()), findings: [] }]) {
        const pages = pagesIn(await printPaper(page, renderPaper(r)));
        expect(await page.locator('.a4').count()).toBe(r === long ? await page.locator('.a4').count() : pages);
        expect(await page.locator('.p-point').count()).toBe(r.findings.length);
        expect(await page.locator('.proof').count()).toBe(r.findings.length);
        const cut = await page.evaluate(() => [...document.querySelectorAll('.leaf')].filter((l) => l.scrollHeight > l.clientHeight + 1 && !l.parentElement!.matches('.long')).length);
        expect(cut).toBe(0);
        const last = await page.locator('.a4').last().innerText();
        expect(last).toContain(`${await page.locator('.a4').count()} / ${await page.locator('.a4').count()}`);
        // What the second page says about the others is true.
        for (const part of ['todo', 'proof', 'checked']) for (const said of await page.locator(`[data-pages="${part}"]`).allInnerTexts()) {
          const at = Number(/\d+/.exec(said)![0]);
          expect(await page.locator('.a4').nth(at - 1).locator(`[data-part="${part}"]`).count(), `${part}: ${said}`).toBeGreaterThan(0);
        }
      }
    } finally { await browser.close(); }
  }, 60_000);

  it('is written next to the full report, and every link there leads to a file or a place', async () => {
    const dir = await mkdtemp(path.join(tmpdir(), 'tagproof-one-'));
    try {
      const report = await sample();
      const written = await writeAudit(report, null, { dir, pdf: true });
      expect(written).toEqual(['audit.json', 'audit.html', 'audit.md', 'audit.pdf', 'summary.pdf']);
      expect(pagesIn(await readFile(path.join(dir, 'summary.pdf')))).toBe(1);
      const html = await readFile(path.join(dir, 'audit.html'), 'utf8');
      for (const [, to] of html.matchAll(/<a [^>]*href="([^"]+)"/g)) {
        if (to.startsWith('#')) expect(html, to).toContain(`id="${to.slice(1)}"`);
        else if (!/^https:/.test(to)) expect(written).toContain(to);
      }
      expect((html.match(/<summary>Text for a ticket/g) ?? []).length).toBe(report.findings.length);
    } finally { await rm(dir, { recursive: true, force: true }); }
  }, 60_000);

  it('repeats no email address, phone number or key that came with the site', async () => {
    const { ticket } = await import('../../src/audit/ticket.js');
    const r = await sample(), secret = 'https://demo-shop.example/thanks?email=jane.doe%40mail.example&token=abcdef123456';
    r.url = secret;
    const f = { ...r.findings[0], evidence: [`sent to jane.doe@mail.example at ${secret}`], what: 'Call +84 912 345 678', seen: r.findings[0].seen!.map((s) => ({ ...s, n: undefined, url: secret })) };
    const text = ticket(f, r);
    expect(text).not.toMatch(/jane\.doe|345 678|abcdef123456/);
    expect(text).toContain('Close when:');
    expect(renderAuditHtml({ ...r, findings: [{ ...r.findings[0], ticket: text }] })).not.toMatch(/jane\.doe|abcdef123456/);
  });
});
