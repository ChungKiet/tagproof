import type { Severity } from '../types.js';
import type { FunnelStage, ShopVendor } from './events.js';

export type Area = 'consent' | 'shop' | 'pages' | 'quality' | 'privacy';

export const AREAS: Record<Area, { name: string; question: string }> = {
  consent: { name: 'Cookie consent', question: 'Do tags wait for the visitor\'s choice?' },
  shop: { name: 'Shop events', question: 'Is each step to checkout tracked?' },
  pages: { name: 'Every page', question: 'Is the same tracking on all kinds of pages?' },
  quality: { name: 'Data quality', question: 'Are values right and counted once?' },
  privacy: { name: 'Personal data', question: 'Do tools receive email addresses?' },
};

export interface AuditFinding {
  /** Stable across audits of one site. */
  id: string;
  area: Area;
  severity: Severity;
  title: string;
  /** What was observed, in plain words. */
  what: string;
  /** Why it matters to the business. */
  impact: string;
  fix: string;
  /** Observations that prove it: which device, step and request. */
  evidence: string[];
}

export interface AreaResult { area: Area; status: 'pass' | 'warning' | 'fail' | 'skipped'; note: string }

export interface AuditTool { key: string; name: string; ids: string[]; hits: number }

export interface MatrixCell { vendor: ShopVendor; stage: FunnelStage; device: string; /** null: the step was not reached or proves nothing. */ count: number | null }

export interface VisitSummary {
  name: string;
  device: string;
  steps: { name: string; role: string; ok: boolean; error?: string; url: string; screenshot?: string; hits: { destination: string; event: string; consent?: string }[]; trackers: string[] }[];
  stopped?: string;
}

export interface AuditReport {
  tool: { name: string; version: string };
  url: string;
  origin: string;
  title: string;
  startedAt: string;
  durationMs: number;
  platform: string | null;
  isShop: boolean;
  banner: { found: boolean; cmp: string | null; accept: string | null; reject: string | null; acceptText: string | null; rejectText: string | null };
  tools: AuditTool[];
  findings: AuditFinding[];
  areas: AreaResult[];
  matrix: MatrixCell[];
  devices: string[];
  visits: VisitSummary[];
  pages: { visited: number; templates: number; skipped: number };
  /** What this audit could not or did not check, said openly. */
  limits: string[];
  summary: { errors: number; warnings: number; passed: boolean };
}
