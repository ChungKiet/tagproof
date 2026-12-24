import type { ParamRuleDef } from '../config.js';
import type { ParamValue } from '../types.js';
import { describe, type RuleContext } from './context.js';

function typeOf(v: ParamValue): string {
  if (Array.isArray(v)) return 'array';
  if (v === null) return 'null';
  return typeof v;
}

/** Validate every planned event's parameters and items against the tracking plan. */
export function checkSchema(ctx: RuleContext): void {
  for (const hit of ctx.run.hits) {
    const def = ctx.planEventOf(hit);
    if (!def) continue;
    const name = describe(def);
    const base = { planEvent: def.id, stepIndex: hit.stepIndex };

    for (const [param, rule] of Object.entries(def.params) as [string, ParamRuleDef][]) {
      const value = hit.params[param];
      if (value === undefined || value === '') {
        if (rule.required) {
          ctx.issues.add(`missing_param|${def.id}|${param}`, {
            ...base, rule: 'missing_param', severity: 'error',
            message: `${name} is missing required parameter "${param}".`,
            details: { param },
          }, hit.id);
        }
        continue;
      }
      const actual = typeOf(value);
      if (rule.type && actual !== rule.type) {
        const hint = def.destination === 'ga4' && rule.type === 'number' && actual === 'string'
          ? ' GA4 received it as text (ep.) instead of a number (epn.), so it will not sum in reports.'
          : '';
        ctx.issues.add(`wrong_type|${def.id}|${param}`, {
          ...base, rule: 'wrong_type', severity: 'error',
          message: `${name} parameter "${param}" should be ${rule.type} but was ${actual} (${JSON.stringify(value)}).${hint}`,
          details: { param, expected: rule.type, actual, value },
        }, hit.id);
        continue;
      }
      const problems: string[] = [];
      if (rule.enum && !rule.enum.includes(value as string | number)) problems.push(`not one of ${rule.enum.join(', ')}`);
      if (rule.pattern && typeof value === 'string' && !new RegExp(rule.pattern).test(value)) problems.push(`does not match ${rule.pattern}`);
      if (typeof value === 'number') {
        if (rule.min !== undefined && value < rule.min) problems.push(`below minimum ${rule.min}`);
        if (rule.max !== undefined && value > rule.max) problems.push(`above maximum ${rule.max}`);
      }
      if (problems.length) {
        ctx.issues.add(`invalid_value|${def.id}|${param}`, {
          ...base, rule: 'invalid_value', severity: 'error',
          message: `${name} parameter "${param}" = ${JSON.stringify(value)} is ${problems.join(' and ')}.`,
          details: { param, value },
        }, hit.id);
      }
    }

    if (def.items) {
      const items = hit.items ?? [];
      if (items.length < (def.items.required ? Math.max(1, def.items.min) : 0)) {
        ctx.issues.add(`missing_items|${def.id}`, {
          ...base, rule: 'missing_items', severity: 'error',
          message: `${name} has ${items.length} item(s); at least ${Math.max(1, def.items.min)} expected.`,
        }, hit.id);
      }
      const missing = new Set<string>();
      const wrongType = new Set<string>();
      for (const item of items) {
        for (const f of def.items.required_fields) if (item[f] === undefined || item[f] === '') missing.add(f);
        for (const f of def.items.numeric_fields) if (item[f] !== undefined && typeof item[f] !== 'number') wrongType.add(f);
      }
      if (missing.size) {
        ctx.issues.add(`item_missing_field|${def.id}|${[...missing].sort().join(',')}`, {
          ...base, rule: 'item_missing_field', severity: 'error',
          message: `${name} items are missing ${[...missing].map((f) => `"${f}"`).join(', ')}.`,
          details: { fields: [...missing] },
        }, hit.id);
      }
      if (wrongType.size) {
        ctx.issues.add(`item_wrong_type|${def.id}|${[...wrongType].sort().join(',')}`, {
          ...base, rule: 'item_wrong_type', severity: 'error',
          message: `${name} item field(s) ${[...wrongType].map((f) => `"${f}"`).join(', ')} should be numbers.`,
          details: { fields: [...wrongType] },
        }, hit.id);
      }
    }

    if (def.require_event_id && !hit.eventId) {
      ctx.issues.add(`missing_event_id|${def.id}`, {
        ...base, rule: 'missing_event_id', severity: 'warning',
        message: hit.destination === 'tiktok'
          ? `${name} has no event_id, so TikTok cannot deduplicate it against the same event sent by the Events API (conversions may be double counted).`
          : `${name} has no eventID, so Meta cannot deduplicate it against the same event sent by the Conversions API (conversions may be double counted).`,
      }, hit.id);
    }
  }
}
