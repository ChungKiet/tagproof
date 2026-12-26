/**
 * Writes the journeys and tracking plan that repeat an audit's visits every day with `tagproof run`.
 * The plan contains only events that were really seen, so it starts from the site as it is.
 */
import { stringify } from 'yaml';
import { JourneyFileSchema, PlanSchema, type JourneyFile, type Plan, type StepDef } from '../config.js';
import { hiddenNames } from '../hide.js';
import type { Hit } from '../types.js';
import { EVENTS, isEvent, SHOP_VENDORS, STAGES, type FunnelStage, type ShopVendor } from './events.js';
import type { VisitData } from './findings.js';

export interface MonitorInput {
  origin: string;
  title: string;
  visits: (VisitData & { steps: StepDef[]; device: string })[];
  refuse: VisitData & { steps: StepDef[]; device: string };
  hasBanner: boolean;
  settleMs: number;
}

/** Consent Mode at work: the hit itself says that nothing may be stored (the same test as the consent rule). */
const cookieless = (h: Hit) => h.destination === 'ga4' && h.consentSignal?.analyticsStorage === 'denied' && h.consentSignal.adStorage !== 'granted';
const has = (h: Hit, k: string) => h.params[k] !== undefined && h.params[k] !== '';

export function monitorFiles(input: MonitorInput): { journeys: string; plan: string } | null {
  const seen = new Map<string, { vendor: ShopVendor; stage: FunnelStage; hits: Hit[] }>();
  for (const v of input.visits) {
    for (const s of STAGES) for (const vendor of SHOP_VENDORS) {
      const hits = v.run.hits.filter((h) => isEvent(h, vendor, s.stage) && s.roles.includes(v.roles[h.stepIndex]));
      if (!hits.length) continue;
      const id = `${vendor}.${EVENTS[vendor][s.stage]}`;
      const e = seen.get(id) ?? { vendor, stage: s.stage, hits: [] };
      e.hits.push(...hits);
      seen.set(id, e);
    }
  }
  if (!seen.size) return null;

  const plan = {
    name: `${new URL(input.origin).hostname} tracking`,
    description: 'Written by a TagProof audit from the events the site sends. Add your purchase event and stricter rules as you need them.',
    consent: { required: input.hasBanner, allow_ga4_cookieless_pings: true },
    report_unplanned: false,
    events: [...seen].map(([id, e]) => {
      const shop = e.stage !== 'page';
      const params: Record<string, unknown> = {};
      if (shop && e.hits.some((h) => has(h, 'value'))) params.value = { type: 'number', required: true, min: 0 };
      if (shop && e.hits.some((h) => has(h, 'currency'))) params.currency = { type: 'string', required: true, pattern: '^[A-Z]{3}$' };
      return {
        id, destination: e.vendor, event: e.hits[0].event,
        ...(Object.keys(params).length ? { params } : {}),
        ...(shop && e.vendor === 'ga4' && e.hits.some((h) => h.items?.length) ? { items: { required: true } } : {}),
      };
    }),
  };

  const journeys = {
    base_url: input.origin,
    settle_ms: input.settleMs,
    vendor_scripts: 'load',
    click_through_overlays: true,
    other_tools: true,
    journeys: [
      ...input.visits.filter((v) => v.reached.has('home')).map((v) => ({
        name: `Visit on a ${v.label}`,
        devices: [v.device],
        places_order: false, // an audit stops at the checkout
        steps: v.steps.flatMap((step, i) => {
          if (!v.run.steps[i]?.ok || ['chat', 'empty_form', 'test_lead', 'thanks'].includes(v.roles[i])) return [];
          // What a tag sends before the visitor agreed is reported as a problem. Expecting it too would raise an alarm once
          // that is fixed. A Google hit that says storage is denied is allowed there, and has to keep coming.
          const early = input.hasBanner && i < v.roles.indexOf('accept');
          const allowed = (e: { vendor: ShopVendor; stage: FunnelStage }) => !early || input.visits
            .flatMap((x) => x.run.hits.filter((h) => x.roles[h.stepIndex] === v.roles[i] && isEvent(h, e.vendor, e.stage))).every(cookieless);
          const expect = [...seen].filter(([, e]) => expectedSteps(input.visits, e, v).has(i) && allowed(e)).map(([id]) => ({ event: id, min: 1 }));
          return [clean(step, expect)];
        }),
      })),
      ...(input.refuse.roles.includes('reject') && input.refuse.run.steps.every((s) => s.ok) ? [{
        name: 'Visitor refuses cookies', devices: [input.refuse.device], places_order: false, steps: input.refuse.steps.map((s) => clean(s, [])),
      }] : []),
    ],
  };
  const parsedPlan: Plan = PlanSchema.parse(plan);
  const parsedJourneys: JourneyFile = JourneyFileSchema.parse(journeys);
  void parsedPlan; void parsedJourneys; // both files must load again exactly as written
  const keys = [...new Set(journeys.journeys.flatMap((j) => j.steps.flatMap((s) => (typeof s.goto === 'string' ? hiddenNames(s.goto) : []))))];
  return { journeys: (keys.length ? `# Keep this file to yourself: its addresses contain private values (${keys.join(', ')}), and the pages may not open without them.\n` : '') + stringify(journeys, { lineWidth: 0 }), plan: stringify(plan, { lineWidth: 0 }) };
}

/**
 * The steps of a visit that must send this event again. Page views: every step that sent one, so a tag that waits for
 * consent is expected after the choice and not before. Shop events: the first step that sent it, which may be the cart
 * page instead of the button. A device that never sent it is held to the steps of the others: a gap there is a bug.
 */
function expectedSteps(visits: MonitorInput['visits'], e: { vendor: ShopVendor; stage: FunnelStage }, v: VisitData): Set<number> {
  const { roles } = STAGES.find((s) => s.stage === e.stage)!;
  const sentAt = (x: VisitData) => {
    const at = [...new Set(x.run.hits.filter((h) => isEvent(h, e.vendor, e.stage) && roles.includes(x.roles[h.stepIndex])).map((h) => h.stepIndex))].sort((a, b) => a - b);
    return e.stage === 'page' ? at : at.slice(0, 1);
  };
  const own = sentAt(v);
  if (own.length) return new Set(own);
  const elsewhere = new Set(visits.flatMap((x) => sentAt(x).map((i) => x.roles[i])));
  return new Set(v.roles.flatMap((role, i) => (elsewhere.has(role) ? [i] : [])));
}

function clean(step: StepDef, expect: { event: string; min: number }[]): Record<string, unknown> {
  const { expect: _e, expect_none: _n, ...rest } = step;
  return { ...Object.fromEntries(Object.entries(rest).filter(([, v]) => v !== undefined)), ...(expect.length ? { expect } : {}) };
}
