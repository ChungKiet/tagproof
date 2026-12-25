import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import type { AuditReport } from '../../src/audit/types.js';
import { writeAudit } from '../../src/audit/write.js';
import { lineDiff } from '../../src/util.js';

describe('lineDiff', () => {
  it('lists only what differs, in order', () => {
    expect(lineDiff('a\nb\nc\n', 'a\nx\nc\nd\n')).toEqual(['- b', '+ x', '+ d']);
    expect(lineDiff('a\r\nb\r\n', 'a\nb')).toEqual([]);
  });
});

describe('a second audit into the same directory', () => {
  let dir: string;
  beforeEach(async () => { dir = await mkdtemp(path.join(os.tmpdir(), 'tagproof-write-')); });
  afterEach(() => rm(dir, { recursive: true, force: true }));
  const read = (f: string) => readFile(path.join(dir, f), 'utf8');
  const write = async (plan: string) => {
    const { report } = JSON.parse(await readFile(new URL('../../server/internal/api/web/example-audit.json', import.meta.url), 'utf8').then((t) => `{"report":${t}}`)) as { report: AuditReport };
    const kept: string[][] = [];
    await writeAudit(report, { journeys: 'j: 1\n', plan }, { dir, onKept: (k) => kept.push([k.file, k.proposal, ...k.changes]) });
    return kept;
  };

  it('keeps an edited plan and shows what would change', async () => {
    expect(await write('name: shop\nevents: 3\n')).toEqual([]);
    expect(await write('name: shop\nevents: 3\n')).toEqual([]);
    await writeFile(path.join(dir, 'tracking-plan.yaml'), 'name: shop\nevents: 3\nmine: yes\n');
    expect(await write('name: shop\nevents: 4\n')).toEqual([['tracking-plan.yaml', 'tracking-plan.new.yaml', '- events: 3', '- mine: yes', '+ events: 4']]);
    expect(await read('tracking-plan.yaml')).toContain('mine: yes');
    expect(await read('tracking-plan.new.yaml')).toContain('events: 4');
  });
});
