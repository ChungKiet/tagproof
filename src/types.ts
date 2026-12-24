/**
 * Where a captured hit was sent. `gads` = Google Ads conversion tags,
 * `datalayer` = pushes to window.dataLayer (GTM / gtag).
 */
export type Destination = 'ga4' | 'meta' | 'tiktok' | 'gads' | 'datalayer';

/** Destinations that are network requests to a vendor (everything but the dataLayer). */
export type VendorDestination = Exclude<Destination, 'datalayer'>;

export type ConsentState = 'unknown' | 'granted' | 'denied';

export type ParamValue = string | number | boolean | null | unknown[] | Record<string, unknown>;

export interface TrackedItem {
  [field: string]: string | number | undefined;
}

/** One analytics event, normalised across vendors. */
export interface Hit {
  id: string;
  destination: Destination;
  /** GA4 `en`, Meta `ev`, TikTok `event`, Google Ads conversion label, dataLayer `event`. */
  event: string;
  params: Record<string, ParamValue>;
  items?: TrackedItem[];
  /** GA4 measurement id (G-...), Meta / TikTok pixel id, or Google Ads conversion id (AW-...). */
  trackingId?: string;
  /** Meta `eid` / TikTok `event_id` (needed to deduplicate browser and server-side events). */
  eventId?: string;
  /** Google Consent Mode signal (`gcs`) on GA4 and Google Ads hits, decoded. */
  consentSignal?: { raw: string; adStorage: SignalState; analyticsStorage: SignalState };
  request: { url: string; method: string; body?: string };
  pageUrl: string;
  timestamp: number;
  /** Index of the journey step that was running when the hit was captured. */
  stepIndex: number;
  /** What the user had chosen on the consent banner when the hit was sent. */
  userConsent: ConsentState;
}

export type SignalState = 'granted' | 'denied' | 'unset';

export type Severity = 'error' | 'warning';

export interface Issue {
  /**
   * Stable id of the problem (journey, device, rule and what it is about, never values or counts).
   * The same bug gets the same fingerprint in every scan, so scans can be diffed.
   */
  fingerprint: string;
  rule: string;
  severity: Severity;
  message: string;
  journey: string;
  device: string;
  stepIndex?: number;
  hitIds?: string[];
  planEvent?: string;
  details?: Record<string, unknown>;
}

export interface StepResult {
  index: number;
  label: string;
  ok: boolean;
  error?: string;
  url: string;
  durationMs: number;
  /** Numbers read from the page for `expect_value` checks. */
  domValues?: Record<string, number | null>;
  screenshot?: string;
}

/**
 * Order of what happened on the page, for GTM simulation: page starts, DOM ready, load,
 * and dataLayer pushes (by hit id), each with the step and the user's consent choice at the time.
 */
export type TimelineEntry =
  | { kind: 'page' | 'dom' | 'load'; url: string; referrer?: string; stepIndex: number; consent: ConsentState }
  | { kind: 'push'; hitId: string; stepIndex: number; consent: ConsentState };

/** Result of running one journey on one device. */
export interface RunResult {
  journey: string;
  device: string;
  browser: string;
  steps: StepResult[];
  hits: Hit[];
  /** Values the journey typed into forms; used to detect PII leaking into hits. */
  sensitiveValues: string[];
  /** Page lifecycle and dataLayer pushes in order (main frame only). */
  timeline?: TimelineEntry[];
  startedAt: string;
  durationMs: number;
}

export interface ScanReport {
  tool: { name: string; version: string };
  plan: string;
  baseUrl: string;
  startedAt: string;
  durationMs: number;
  runs: RunResult[];
  issues: Issue[];
  coverage: { planEvent: string; observed: number }[];
  /** Present when the scan was replayed through a GTM container (`--gtm`). */
  gtm?: { container: string; version: string; simulatedRuns: number };
  summary: { runs: number; hits: number; errors: number; warnings: number; passed: boolean };
}
