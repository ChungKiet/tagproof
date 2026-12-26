import { readFile } from 'node:fs/promises';
import { parse as parseYaml } from 'yaml';
import { z } from 'zod';
import { secondOrder } from './orders.js';

// ---------- Tracking plan ----------

const ParamRule = z.object({
  type: z.enum(['string', 'number', 'boolean', 'array', 'object']).optional(),
  required: z.boolean().default(false),
  enum: z.array(z.union([z.string(), z.number()])).optional(),
  pattern: z.string().optional(),
  min: z.number().optional(),
  max: z.number().optional(),
});

const ItemsRule = z.object({
  required: z.boolean().default(false),
  min: z.number().int().nonnegative().default(1),
  required_fields: z.array(z.string()).default([]),
  numeric_fields: z.array(z.string()).default(['price', 'quantity']),
});

const PlanEvent = z.object({
  /** Stable id used in journeys, e.g. `ga4.purchase`. */
  id: z.string(),
  destination: z.enum(['ga4', 'meta', 'tiktok', 'gads', 'datalayer']),
  /**
   * Google Ads: `event` is the conversion label (the part after the slash in `send_to: AW-123/label`).
   * TikTok: `event` is the standard or custom event name, e.g. `CompletePayment`.
   */
  event: z.string(),
  /** Only what is sent to this id counts, e.g. `G-ABC123` when the site also feeds another GA4 property. */
  tracking_id: z.string().optional(),
  description: z.string().optional(),
  /**
   * Devices on which this event has to be checked, e.g. `[desktop-chrome, android]`. A scan that cannot check it there
   * is `incomplete`, never `passed`. Without it, an event no journey expects is for reference only.
   */
  required_on: z.array(z.string()).optional(),
  params: z.record(z.string(), ParamRule).default({}),
  items: ItemsRule.optional(),
  /** Param that must be unique across the whole run (e.g. transaction_id). */
  unique_by: z.string().optional(),
  /** Meta / TikTok: require an event id so browser and server-side (CAPI / Events API) events can be deduplicated. */
  require_event_id: z.boolean().default(false),
  /**
   * Meta / TikTok: the site's backend also sends this event through the Conversions API / Events API.
   * `required`: every browser hit needs a server twin with the same name and event id (checked when
   * the scan runs with a server sink). `allowed`: a twin is optional, but if one comes it must dedupe.
   */
  server: z.enum(['required', 'allowed']).optional(),
}).refine((e) => !e.server || e.destination === 'meta' || e.destination === 'tiktok', {
  message: '`server` is for Meta and TikTok events (GA4 Measurement Protocol has no event id to deduplicate with; any GA4 event sent by both gtag and MP is reported)',
  path: ['server'],
});

export const PlanSchema = z.object({
  name: z.string(),
  description: z.string().optional(),
  consent: z
    .object({
      /** When true, nothing may be sent with granted storage before the user accepts. */
      required: z.boolean().default(false),
      /** Google tags (GA4, Google Ads) may still send before consent if Consent Mode marks storage as denied. */
      allow_ga4_cookieless_pings: z.boolean().default(true),
    })
    .default({ required: false, allow_ga4_cookieless_pings: true }),
  /** Events that are fine to see but are not part of the plan (glob: `gtm.*`). */
  ignore_events: z.array(z.string()).default([]),
  /** Report events that are not in the plan. */
  report_unplanned: z.boolean().default(true),
  events: z.array(PlanEvent).min(1),
  /** Events (same step) whose fields must agree, e.g. GA4 vs Meta purchase value. */
  consistency: z
    .array(
      z.object({
        events: z.array(z.string()).min(2),
        fields: z.array(z.string()).min(1),
        tolerance: z.number().default(0.01),
      }),
    )
    .default([]),
});

export type Plan = z.infer<typeof PlanSchema>;
export type PlanEventDef = z.infer<typeof PlanEvent>;
export type ParamRuleDef = z.infer<typeof ParamRule>;

/** Is this hit the event the plan means? */
export const isPlanned = (def: Pick<PlanEventDef, 'destination' | 'event' | 'tracking_id'>, hit: { destination: string; event: string; trackingId?: string }): boolean =>
  hit.destination === def.destination && hit.event === def.event && (!def.tracking_id || hit.trackingId?.toUpperCase() === def.tracking_id.toUpperCase());

// ---------- Journeys ----------

const Expectation = z.union([
  z.string(),
  z.object({
    event: z.string(),
    min: z.number().int().nonnegative().default(1),
    max: z.number().int().nonnegative().optional(),
  }),
]);

const ValueCheck = z.object({
  selector: z.string(),
  events: z.array(z.string()).min(1),
  param: z.string().default('value'),
  tolerance: z.number().default(0.01),
});

const Step = z
  .object({
    name: z.string().optional(),
    goto: z.string().optional(),
    click: z.string().optional(),
    fill: z.object({ selector: z.string(), value: z.string(), pii: z.boolean().default(true) }).optional(),
    select: z.object({ selector: z.string(), value: z.string() }).optional(),
    reload: z.boolean().optional(),
    wait: z.number().optional(),
    /** Marks the user's consent choice after this step's action. */
    consent: z.enum(['granted', 'denied']).optional(),
    expect: z.array(Expectation).default([]),
    expect_none: z.array(z.string()).default([]),
    /**
     * Compare an event's `value` param with a number shown on the page. A list when tools follow different
     * definitions: GA4 wants the goods only, without shipping and tax; ad tools usually get the order total.
     */
    expect_value: z.union([ValueCheck, z.array(ValueCheck).min(1)]).optional(),
  })
  .refine(
    (s) => [s.goto, s.click, s.fill, s.select, s.reload, s.wait].filter((v) => v !== undefined).length === 1,
    { message: 'each step needs exactly one action: goto, click, fill, select, reload or wait' },
  );

/** The `expect_value` checks of a step, written as one or as a list. */
export const valueChecks = (step: { expect_value?: z.infer<typeof ValueCheck> | z.infer<typeof ValueCheck>[] }): z.infer<typeof ValueCheck>[] =>
  step.expect_value === undefined ? [] : [step.expect_value].flat();

const Journey = z.object({
  name: z.string(),
  devices: z.array(z.string()).optional(),
  /**
   * true: this journey places an order. It is left out unless the run allows one (`--allow-orders`), and then it runs
   * once, on its own first device, whatever devices the run asks for. One run places one order at most.
   * false: a person says that it places none. Without either, a journey that looks like buying is not run at all.
   */
  places_order: z.boolean().optional(),
  steps: z.array(Step).min(1),
});

export const JourneyFileSchema = z.object({
  base_url: z.url(),
  devices: z.array(z.string()).default(['desktop-chrome']),
  /** Wait after each step so late hits are attributed to it. */
  settle_ms: z.number().default(800),
  /**
   * An event a step expects may come this much later before it is called missing (slow tag managers). A step that names
   * an order event, in `expect` or `expect_none`, always keeps the page open this long, to see the order sent again.
   */
  late_events_ms: z.number().nonnegative().default(5000),
  /** Answer tracking requests locally instead of sending them to Google / Meta. */
  block_vendor_requests: z.boolean().default(true),
  /**
   * Vendor libraries (gtm.js, gtag.js, fbevents.js, events.js). `load`: fetched from the vendor, as on the live
   * site; without gtm.js no GTM tag can fire. `stub`: answered with an empty file, for sites that send hits
   * themselves (offline tests). Hits are controlled separately by `block_vendor_requests`.
   */
  vendor_scripts: z.enum(['load', 'stub']).default('load'),
  /** When a popup covers an element, click it anyway through the DOM instead of failing the step. */
  click_through_overlays: z.boolean().default(false),
  /**
   * Also hold tools the plan cannot describe (Clarity, Hotjar, HubSpot, Pinterest, ...) and tracking cookies to the
   * visitor's consent choice. Needs `consent.required` in the plan.
   */
  other_tools: z.boolean().default(false),
  screenshots: z.boolean().default(false),
  journeys: z.array(Journey).min(1),
});

export type JourneyFile = z.infer<typeof JourneyFileSchema>;
export type JourneyDef = z.infer<typeof Journey>;
export type StepDef = z.infer<typeof Step>;
export type ExpectationDef = z.infer<typeof Expectation>;

function formatZodError(file: string, error: z.ZodError): string {
  const lines = error.issues.map((i) => `  - ${i.path.join('.') || '(root)'}: ${i.message}`);
  return `Invalid ${file}:\n${lines.join('\n')}`;
}

function parseWith<T>(file: string, text: string, schema: z.ZodType<T>): T {
  const parsed = schema.safeParse(parseYaml(text));
  if (!parsed.success) throw new Error(formatZodError(file, parsed.error));
  return parsed.data;
}

export function parsePlan(text: string, file = 'tracking plan'): Plan {
  const plan = parseWith(file, text, PlanSchema);
  const ids = new Set<string>();
  for (const e of plan.events) {
    if (ids.has(e.id)) throw new Error(`Invalid ${file}: duplicate event id "${e.id}"`);
    ids.add(e.id);
  }
  for (const c of plan.consistency) {
    for (const id of c.events) {
      if (!ids.has(id)) throw new Error(`Invalid ${file}: consistency refers to unknown event "${id}"`);
    }
  }
  return plan;
}

export function parseJourneys(text: string, plan: Plan, file = 'journeys file'): JourneyFile {
  const journeys = parseWith(file, text, JourneyFileSchema);
  const ids = new Set(plan.events.map((e) => e.id));
  for (const j of journeys.journeys) {
    j.steps.forEach((s, i) => {
      const refs = [
        ...s.expect.map((e) => (typeof e === 'string' ? e : e.event)),
        ...s.expect_none,
        ...valueChecks(s).flatMap((c) => c.events),
      ];
      for (const r of refs) {
        if (!ids.has(r)) {
          throw new Error(`Invalid ${file}: journey "${j.name}" step ${i + 1} refers to unknown plan event "${r}"`);
        }
      }
    });
    const twice = secondOrder(j, plan);
    if (twice) throw new Error(`Invalid ${file}: journey "${j.name}" would place two orders (steps ${twice[0] + 1} and ${twice[1] + 1}). One journey places one order.`);
  }
  return journeys;
}

export async function loadPlan(file: string): Promise<Plan> {
  return parsePlan(await readFile(file, 'utf8'), file);
}

export async function loadJourneys(file: string, plan: Plan): Promise<JourneyFile> {
  return parseJourneys(await readFile(file, 'utf8'), plan, file);
}

export function stepLabel(step: StepDef, index: number): string {
  if (step.name) return step.name;
  if (step.goto) return `goto ${step.goto}`;
  if (step.click) return `click ${step.click}`;
  if (step.fill) return `fill ${step.fill.selector}`;
  if (step.select) return `select ${step.select.selector}`;
  if (step.reload) return 'reload';
  return `wait ${step.wait}ms (step ${index + 1})`;
}
