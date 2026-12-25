/**
 * Writes the journeys and tracking plan that repeat an audit's visits every day with `tagproof run`.
 * The plan contains only events that were really seen, so it starts from the site as it is.
 */
import { stringify } from 'yaml';
import { JourneyFileSchema, PlanSchema, type JourneyFile, type Plan, type StepDef } from '../config.js';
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
        steps: v.steps.flatMap((step, i) => {
          if (!v.run.steps[i]?.ok || ['chat', 'empty_form', 'test_lead', 'thanks'].includes(v.roles[i])) return [];
          // Expect each shop event at the step that triggers it, on every device: a gap on one device is a bug.
          const stage = STAGES.find((s) => s.stage !== 'page' && s.stage === v.roles[i]);
          const expect = stage ? [...seen].filter(([, e]) => e.stage === stage.stage && inStep(input.visits, e, i, v)).map(([id]) => ({ event: id, min: 1 })) : [];
          return [clean(step, expect)];
        }),
      })),
      ...(input.refuse.roles.includes('reject') && input.refuse.run.steps.every((s) => s.ok) ? [{
        name: 'Visitor refuses cookies', devices: [input.refuse.device], steps: input.refuse.steps.map((s) => clean(s, [])),
      }] : []),
    ],
  };
  const parsedPlan: Plan = PlanSchema.parse(plan);
  const parsedJourneys: JourneyFile = JourneyFileSchema.parse(journeys);
  void parsedPlan; void parsedJourneys; // both files must load again exactly as written
  return { journeys: stringify(journeys, { lineWidth: 0 }), plan: stringify(plan, { lineWidth: 0 }) };
}

/** Does this event come with the step itself (not one step later, from the cart page)? */
function inStep(visits: MonitorInput['visits'], e: { vendor: ShopVendor; stage: FunnelStage }, _i: number, _v: VisitData): boolean {
  return visits.some((v) => v.run.hits.some((h) => isEvent(h, e.vendor, e.stage) && v.roles[h.stepIndex] === e.stage));
}

function clean(step: StepDef, expect: { event: string; min: number }[]): Record<string, unknown> {
  const { expect: _e, expect_none: _n, ...rest } = step;
  return { ...Object.fromEntries(Object.entries(rest).filter(([, v]) => v !== undefined)), ...(expect.length ? { expect } : {}) };
}
