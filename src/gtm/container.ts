/**
 * Google Tag Manager container export (Admin → Export Container), normalised.
 *
 * The export stores every setting as a typed "parameter" tree:
 *   { type: 'TEMPLATE' | 'BOOLEAN' | 'INTEGER' | 'LIST' | 'MAP' | 'TAG_REFERENCE' | ..., key?, value?, list?, map? }
 * This module turns that into plain objects and gives helpers to read it.
 */
import { readFile } from 'node:fs/promises';

export interface GtmParam {
  type: string;
  key?: string;
  value?: string;
  list?: GtmParam[];
  map?: GtmParam[];
}

export interface RawTag {
  tagId: string;
  name: string;
  type: string;
  parameter?: GtmParam[];
  firingTriggerId?: string[];
  blockingTriggerId?: string[];
  paused?: boolean;
  tagFiringOption?: string;
  priority?: { type: string; key?: string; value?: string };
  setupTag?: { tagName: string; stopOnSetupFailure?: boolean }[];
  teardownTag?: { tagName: string; stopTeardownOnFailure?: boolean }[];
  consentSettings?: { consentStatus?: string; consentType?: GtmParam };
  parentFolderId?: string;
}

export interface RawCondition {
  type: string;
  parameter?: GtmParam[];
}

export interface RawTrigger {
  triggerId: string;
  name: string;
  type: string;
  filter?: RawCondition[];
  customEventFilter?: RawCondition[];
  autoEventFilter?: RawCondition[];
  parameter?: GtmParam[];
  /** Trigger groups list their member triggers here. */
  waitForTags?: GtmParam;
}

export interface RawVariable {
  variableId: string;
  name: string;
  type: string;
  parameter?: GtmParam[];
}

export interface RawTemplate {
  templateId: string;
  name: string;
  templateData?: string;
  galleryReference?: { host?: string; owner?: string; repository?: string };
}

export interface RawExport {
  exportFormatVersion?: number;
  containerVersion: {
    containerVersionId?: string;
    name?: string;
    container?: { publicId?: string; name?: string; usageContext?: string[] };
    tag?: RawTag[];
    trigger?: RawTrigger[];
    variable?: RawVariable[];
    builtInVariable?: { type: string; name: string }[];
    customTemplate?: RawTemplate[];
  };
}

export interface Container {
  publicId: string;
  name: string;
  versionId: string;
  tags: RawTag[];
  triggers: RawTrigger[];
  variables: RawVariable[];
  /** Names of built-in variables that are enabled, e.g. "Page URL". */
  builtIns: Set<string>;
  templates: RawTemplate[];
}

/** Built-in triggers have fixed ids that never appear in the trigger list. */
export const BUILTIN_TRIGGERS: Record<string, { name: string; type: string }> = {
  '2147479553': { name: 'All Pages', type: 'PAGEVIEW' },
  '2147479572': { name: 'Consent Initialization - All Pages', type: 'CONSENT_INIT' },
  '2147479573': { name: 'Initialization - All Pages', type: 'INIT' },
};

export function parseContainer(text: string, file = 'container'): Container {
  let raw: RawExport;
  try {
    raw = JSON.parse(text) as RawExport;
  } catch (err) {
    throw new Error(`${file} is not valid JSON: ${(err as Error).message}`);
  }
  const v = raw?.containerVersion;
  if (!v || typeof v !== 'object') {
    throw new Error(`${file} does not look like a GTM export (no "containerVersion"). In GTM: Admin → Export Container.`);
  }
  if (v.container?.usageContext && !v.container.usageContext.includes('WEB')) {
    throw new Error(`${file} is a ${v.container.usageContext.join('/')} container; only web containers are supported.`);
  }
  return {
    publicId: v.container?.publicId ?? '(unknown)',
    name: v.container?.name ?? v.name ?? '',
    versionId: v.containerVersionId ?? '',
    tags: v.tag ?? [],
    triggers: v.trigger ?? [],
    variables: v.variable ?? [],
    builtIns: new Set((v.builtInVariable ?? []).map((b) => b.name)),
    templates: v.customTemplate ?? [],
  };
}

export async function loadContainer(file: string): Promise<Container> {
  return parseContainer(await readFile(file, 'utf8'), file);
}

// ---------- parameter helpers ----------

export function param(params: GtmParam[] | undefined, key: string): GtmParam | undefined {
  return params?.find((p) => p.key === key);
}

/** Scalar value of a parameter (TEMPLATE / BOOLEAN / INTEGER / TAG_REFERENCE), or undefined. */
export function value(params: GtmParam[] | undefined, key: string): string | undefined {
  const p = param(params, key);
  return p?.value;
}

export function bool(params: GtmParam[] | undefined, key: string): boolean {
  return value(params, key) === 'true';
}

/** A LIST of MAPs as plain records, e.g. GA4 eventParameters → [{ name, value }]. */
export function mapList(params: GtmParam[] | undefined, key: string): Record<string, string>[] {
  const p = param(params, key);
  return (p?.list ?? []).map((item) => {
    const out: Record<string, string> = {};
    for (const m of item.map ?? []) if (m.key && m.value !== undefined) out[m.key] = m.value;
    return out;
  });
}

/** Every string value anywhere in a parameter tree, with the key path it sits under. */
export function strings(params: GtmParam[] | undefined, prefix = ''): [string, string][] {
  const out: [string, string][] = [];
  for (const p of params ?? []) {
    const here = p.key ? (prefix ? `${prefix}.${p.key}` : p.key) : prefix;
    if (p.value !== undefined) out.push([here, p.value]);
    if (p.list) out.push(...strings(p.list, here));
    if (p.map) out.push(...strings(p.map, here));
  }
  return out;
}

const REF = /\{\{\s*([^{}]+?)\s*\}\}/g;

/** Variable names referenced as {{Name}} in a string. */
export function refsIn(text: string): string[] {
  return [...text.matchAll(REF)].map((m) => m[1]);
}

/** Internal variables GTM always defines (used in trigger filters). */
export const INTERNAL_VARIABLES = new Set(['_event', '_triggers', '_html_id']);
