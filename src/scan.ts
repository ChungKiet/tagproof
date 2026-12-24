import { readFileSync } from 'node:fs';
import type { JourneyFile, Plan } from './config.js';
import { evaluate } from './rules/index.js';
import { BrowserPool, runJourney, type RunOptions } from './runner.js';
import type { RunResult, ScanReport } from './types.js';

export const VERSION: string = (() => {
  try {
    return JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version;
  } catch {
    return '0.0.0';
  }
})();

export interface ScanOptions extends RunOptions {
  /** Override the devices of every journey. */
  devices?: string[];
  /** Only run journeys whose name contains this text. */
  only?: string;
}

export async function scan(plan: Plan, journeys: JourneyFile, opts: ScanOptions = {}): Promise<ScanReport> {
  const started = Date.now();
  const pool = new BrowserPool(opts.headed);
  const runs: RunResult[] = [];
  try {
    for (const journey of journeys.journeys) {
      if (opts.only && !journey.name.toLowerCase().includes(opts.only.toLowerCase())) continue;
      for (const device of opts.devices ?? journey.devices ?? journeys.devices) {
        runs.push(await runJourney(journeys, journey, device, pool, opts));
      }
    }
  } finally {
    await pool.close();
  }
  const { issues, coverage } = evaluate(plan, journeys, runs);
  const errors = issues.filter((i) => i.severity === 'error').length;
  return {
    tool: { name: 'tagproof', version: VERSION },
    plan: plan.name,
    baseUrl: journeys.base_url,
    startedAt: new Date(started).toISOString(),
    durationMs: Date.now() - started,
    runs,
    issues,
    coverage,
    summary: {
      runs: runs.length,
      hits: runs.reduce((n, r) => n + r.hits.length, 0),
      errors,
      warnings: issues.length - errors,
      passed: errors === 0,
    },
  };
}
