import { value, type RawCondition, type RawTrigger } from './container.js';

export interface TriggerInfo {
  id: string;
  name: string;
  type: string;
  /** Conditions other than the Custom Event name: filter + autoEventFilter + extra custom event filters. */
  conditions: RawCondition[];
  /** Custom Event trigger: the event name it waits for (EQUALS) or a regex (MATCH_REGEX). */
  eventName?: string;
  eventRegex?: string;
  eventRegexIgnoreCase?: boolean;
  builtin: boolean;
}

/** Order in which GTM processes page-level triggers; event triggers come after. */
export const PHASE: Record<string, number> = { CONSENT_INIT: 0, INIT: 1, PAGEVIEW: 2, DOM_READY: 3, WINDOW_LOADED: 4 };
export const PAGE_LOAD = new Set(['PAGEVIEW', 'DOM_READY', 'WINDOW_LOADED', 'INIT', 'CONSENT_INIT']);

/** The dataLayer event each trigger type listens to (Custom Event and Trigger Group excepted). */
export const EVENT_OF_TYPE: Record<string, RegExp> = {
  CONSENT_INIT: /^gtm\.init_consent$/,
  INIT: /^gtm\.init$/,
  PAGEVIEW: /^gtm\.js$/,
  DOM_READY: /^gtm\.dom$/,
  WINDOW_LOADED: /^gtm\.load$/,
  HISTORY_CHANGE: /^gtm\.historyChange(-v2)?$/,
  CLICK: /^gtm\.click$/,
  LINK_CLICK: /^gtm\.linkClick$/,
  FORM_SUBMISSION: /^gtm\.formSubmit$/,
  TIMER: /^gtm\.timer$/,
  SCROLL_DEPTH: /^gtm\.scrollDepth$/,
  ELEMENT_VISIBILITY: /^gtm\.elementVisibility$/,
  YOU_TUBE_VIDEO: /^gtm\.video$/,
  JS_ERROR: /^gtm\.pageError$/,
};

export const arg = (c: RawCondition, k: 'arg0' | 'arg1') => value(c.parameter, k) ?? '';
export const negated = (c: RawCondition) => value(c.parameter, 'negate') === 'true';
export const ignoreCase = (c: RawCondition) => value(c.parameter, 'ignore_case') === 'true' || c.type === 'MATCH_REGEX_IGNORE_CASE';

export function triggerInfo(t: RawTrigger): TriggerInfo {
  const conditions = [...(t.filter ?? []), ...(t.autoEventFilter ?? [])];
  const info: TriggerInfo = { id: t.triggerId, name: t.name, type: t.type, conditions, builtin: false };
  for (const c of t.customEventFilter ?? []) {
    if (arg(c, 'arg0').replace(/\s/g, '') !== '{{_event}}' || negated(c)) { conditions.push(c); continue; }
    if (c.type === 'EQUALS') info.eventName = arg(c, 'arg1');
    else if (c.type === 'MATCH_REGEX' || c.type === 'MATCH_REGEX_IGNORE_CASE') {
      info.eventRegex = arg(c, 'arg1');
      info.eventRegexIgnoreCase = ignoreCase(c);
    } else conditions.push(c);
  }
  return info;
}
