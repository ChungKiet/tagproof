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
  /** GA4 only: sent by an event call or event tag (true), or by the Google tag on its own (false). */
  explicit?: boolean;
  request: { url: string; method: string; body?: string };
  pageUrl: string;
  timestamp: number;
  /** Index of the journey step that was running when the hit was captured. */
  stepIndex: number;
  /** What the user had chosen on the consent banner when the hit was sent. */
  userConsent: ConsentState;
  /** Which document of the visit sent it: a page that reloads itself sends its page view once per document. */
  doc?: number;
}

export type SignalState = 'granted' | 'denied' | 'unset';

/** Vendors with a server-to-server API the sink understands. */
export type ServerDestination = 'ga4' | 'meta' | 'tiktok';

/**
 * One event a backend sent to a vendor's server API (GA4 Measurement Protocol, Meta Conversions API,
 * TikTok Events API), received by the TagProof sink during a journey run.
 */
export interface ServerHit {
  id: string;
  destination: ServerDestination;
  event: string;
  params: Record<string, ParamValue>;
  items?: TrackedItem[];
  /** GA4 measurement id, Meta pixel id, TikTok pixel code. */
  trackingId?: string;
  /** Meta / TikTok `event_id`, paired with the browser pixel's id to deduplicate. GA4 MP has none. */
  eventId?: string;
  /** GA4 MP `client_id` (must equal the browser `cid` of the same user). */
  clientId?: string;
  userId?: string;
  /** Meta `user_data.fbp` / TikTok `user.ttp`: browser ids the server forwards for matching. */
  fbp?: string;
  ttp?: string;
  /** As sent: unix seconds (Meta, TikTok) or microseconds (GA4 `timestamp_micros`). */
  eventTime?: number;
  timeUnit: 'seconds' | 'micros';
  actionSource?: string;
  sourceUrl?: string;
  /** Meta `user_data`, TikTok `user`, GA4 `user_data`: match keys, checked for unhashed PII. */
  userData: Record<string, unknown>;
  /** GA4 MP `consent` block. */
  consent?: { adUserData?: string; adPersonalization?: string };
  testCode?: string;
  request: { url: string; method: string; body?: string };
  /** When the sink received it (epoch ms). */
  receivedAt: number;
  /** Journey step running when it was received (-1: after the last step). */
  stepIndex: number;
  /** What the user had chosen on the consent banner at that step. */
  userConsent: ConsentState;
}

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
  /** Every step it was seen in, when there is more than one. */
  steps?: number[];
  hitIds?: string[];
  planEvent?: string;
  /** Where in the journey it was seen. The address is masked. */
  where?: { step: string; n: number; of: number; consent: string; url: string; at?: string };
  details?: Record<string, unknown>;
}

export interface StepResult {
  /** Tools that got a request while the page closed whose content could not be read: a missing event proves nothing. */
  unread?: Destination[];
  index: number;
  label: string;
  ok: boolean;
  error?: string;
  url: string;
  durationMs: number;
  /** When the step started (epoch ms); places server events received later on a step. */
  at?: number;
  /** Numbers read from the page for `expect_value` checks. */
  domValues?: Record<string, number | null>;
  screenshot?: string;
  /** Names of known tracking cookies present after the step (recorded by audits, and by journeys with `other_tools`). */
  trackingCookies?: string[];
}

/** A request to a marketing tool TagProof recognises but does not parse (Clarity, Pinterest, LinkedIn, ...). */
export interface TrackerHit {
  key: string;
  url: string;
  stepIndex: number;
  userConsent: ConsentState;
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
  /** Values of cookies that stand for this visitor or login. Like the above, never part of a finished report. */
  secrets?: string[];
  /** Page lifecycle and dataLayer pushes in order (main frame only). */
  timeline?: TimelineEntry[];
  /** Hits of other marketing tools (audits only). */
  trackers?: TrackerHit[];
  /** Events the site's backend sent to vendor server APIs during this run (`--server-sink`). */
  serverHits?: ServerHit[];
  startedAt: string;
  durationMs: number;
}

/** A required event on one device. `missing`: its step ran and the event did not come. */
export interface RequirementResult {
  device: string;
  status: 'sent' | 'missing' | 'not_checked';
  /** Why it was not checked. */
  reason?: string;
}

/** One part of a check that a person can follow while it runs, and see afterwards where it stopped. */
export interface Part {
  id: string;
  name: string;
  /** skipped: not part of this check after all. */
  state: 'waiting' | 'running' | 'done' | 'stopped' | 'skipped';
  /** What it is doing, how far it got, or why it stopped. */
  note?: string;
}

export interface ScanReport {
  tool: { name: string; version: string };
  plan: string;
  baseUrl: string;
  startedAt: string;
  durationMs: number;
  runs: RunResult[];
  issues: Issue[];
  /** `notChecked`: not seen, but a journey stopped early. `devices`: where the event is required, and what came of it. */
  coverage: { planEvent: string; observed: number; notChecked?: boolean; devices?: RequirementResult[] }[];
  /** Journeys left out because they place an order and this run was not allowed to. */
  ordersNotPlaced?: { journey: string; device: string; reason: string }[];
  /** Present when the scan was replayed through a GTM container (`--gtm`). */
  gtm?: { container: string; version: string; simulatedRuns: number };
  /** Present when server-side events were collected (`--server-sink`). */
  server?: { sink: string; events: number; unknownRequests: { method: string; url: string }[] };
  summary: {
    runs: number; hits: number; errors: number; warnings: number;
    /** True only when every step ran, every requirement was checked and nothing was wrong. */
    passed: boolean;
    /** `incomplete`: no tracking error, but a step could not run or a required event could not be checked. */
    status: 'passed' | 'failed' | 'incomplete';
    /** Steps that failed or came after a failed one. */
    stepsNotRun: number;
    /** Required events that could not be checked, counted once per device. */
    requirementsNotChecked: number;
  };
}
