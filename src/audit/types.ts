import type { Severity } from '../types.js';
import type { StepDef } from '../config.js';
import type { FunnelStage, ShopVendor } from './events.js';

export type Area = 'consent' | 'shop' | 'leads' | 'pages' | 'quality' | 'privacy';

export const AREAS: Record<Area, { name: string; question: string }> = {
  consent: { name: 'Cookie consent', question: 'Do tags wait for the visitor\'s choice?' },
  shop: { name: 'Shop events', question: 'Is each step to checkout tracked?' },
  leads: { name: 'Leads', question: 'Are calls, chats and forms measured, and counted right?' },
  pages: { name: 'Every page', question: 'Is the same tracking on all kinds of pages?' },
  quality: { name: 'Data quality', question: 'Are values right and counted once?' },
  privacy: { name: 'Personal data', question: 'Do tools receive email addresses?' },
};

/** One place where a finding was seen. Addresses are masked. */
export interface Sighting {
  /** Name of the visit, as in `VisitSummary`. */
  visit: string;
  device: string;
  step: string;
  /** Place of the step in its visit, from 1. */
  n?: number;
  /** What the visitor had chosen in the cookie banner by then. */
  consent: string;
  url: string;
  /** When the step began (ISO). */
  at?: string;
}

export interface AuditFinding {
  /** The rule that found it. Stable across audits of one site. */
  id: string;
  area: Area;
  severity: Severity;
  title: string;
  /** What was observed, in plain words. */
  what: string;
  /** Why it matters to the business. */
  impact: string;
  fix: string;
  /** Where it was seen, or where the missing thing should have been sent. The first twelve places. */
  seen?: Sighting[];
  /** Observations that prove it: which device, step and request. */
  evidence: string[];
  /**
   * `confirmed`: the recorded requests prove it. `check`: the audit saw a sign of it, but something it cannot see from
   * a browser (data sent by your server, visitors in another country) could explain it. Never an error.
   */
  certainty: 'confirmed' | 'check';
  /** How the reader can see it with their own eyes. */
  verify: string;
  /** The finding as a text to hand over: expected, actual, steps, fix, and when to close it. */
  ticket?: string;
}

/** One way to get in touch, and whether a tool learns about it. */
export interface LeadChannel { kind: 'phone' | 'chat' | 'form' | 'booking'; name: string; result: 'measured' | 'not_measured' | 'not_tested'; note: string }

export interface AreaResult { area: Area; /** `skipped`: does not apply here. `partial`: it applies, but the site did not let the audit get that far. */ status: 'pass' | 'warning' | 'fail' | 'skipped' | 'partial'; note: string }

export interface AuditTool { key: string; name: string; ids: string[]; hits: number }

export interface MatrixCell { vendor: ShopVendor; stage: FunnelStage; device: string; /** null: the step was not reached or proves nothing. */ count: number | null }

export type StepAction = Pick<StepDef, 'goto' | 'click' | 'fill' | 'select' | 'consent'>;

export interface VisitSummary {
  name: string;
  device: string;
  /** `action`: what the step did, so that it can be repeated (see plan-draft.ts). */
  steps: { name: string; role: string; action?: StepAction; ok: boolean; error?: string; url: string; screenshot?: string; hits: { destination: string; event: string; consent?: string }[]; trackers: string[] }[];
  stopped?: string;
}

export interface RetestEvidence {
  previousVersion: string;
  observations: { device: string; step: string; consent: string; previous?: number | null; current?: number | null }[];
  fix: string;
}
export interface ComparedFinding { id: string; title: string; severity: Severity; why?: string; verification?: RetestEvidence }
/** This audit against an earlier one of the same site. */
export interface Compared {
  /** When the earlier audit ran. */
  at: string;
  url: string;
  fixed: ComparedFinding[];
  open: ComparedFinding[];
  /** Not in the earlier report. `why`: it may have been there all the same. */
  fresh: ComparedFinding[];
  /** Not seen now, which proves nothing. `why` says what was missing. */
  unsure: ComparedFinding[];
  notes: string[];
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
  /** Absent on older reports. A classification is an estimate based on the start page. */
  profile?: import('./actions.js').SiteProfile;
  /** Path of the product that was put in the cart, and whether a person picked it. */
  product?: { path: string; chosen: boolean } | null;
  banner: { found: boolean; cmp: string | null; accept: string | null; reject: string | null; acceptText: string | null; rejectText: string | null };
  tools: AuditTool[];
  findings: AuditFinding[];
  areas: AreaResult[];
  matrix: MatrixCell[];
  leads: LeadChannel[];
  devices: string[];
  visits: VisitSummary[];
  pages: { visited: number; templates: number; skipped: number; /** Addresses that opened, masked. */ opened?: string[]; /** Pages of the earlier audit that no longer exist, with no link to them left. */ gone?: string[] };
  compared?: Compared;
  /** What this audit could not or did not check, said openly. */
  limits: string[];
  summary: { errors: number; warnings: number; /** Of the warnings: how many need a look first. */ checks: number; /** Every check that applies to this site could be done. */ complete: boolean; /** Complete, and nothing to fix. */ passed: boolean; /** The one thing to do now. */ next?: string; /** The parts nobody should take for checked, in a few words. The reasons are in `limits`. */ notChecked?: string[] };
}
