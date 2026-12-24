/**
 * GTM's abstract data model: the state Data Layer Variables read from.
 *
 * Every dataLayer.push(obj) is merged into one model, following Google's data-layer-helper:
 * - keys with dots are expanded ({ 'a.b': 1 } is { a: { b: 1 } });
 * - plain objects are merged recursively;
 * - arrays are merged by index, so a shorter array leaves the old tail in place;
 * - anything else overwrites.
 * This is why the recommended pattern is to push { ecommerce: null } before each ecommerce event:
 * without it, fields and items from the previous event stay in the model.
 */

export type Json = null | boolean | number | string | Json[] | { [k: string]: Json };
type Obj = { [k: string]: Json };

const isPlain = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

/** { 'a.b': 1, c: 2 } -> { a: { b: 1 }, c: 2 } */
export function expandDots(obj: Obj): Obj {
  const out: Obj = {};
  for (const [key, value] of Object.entries(obj)) {
    const parts = key.split('.');
    let target = out;
    for (const part of parts.slice(0, -1)) {
      if (!isPlain(target[part])) target[part] = {};
      target = target[part] as Obj;
    }
    const last = parts[parts.length - 1];
    target[last] = isPlain(value) ? merge(isPlain(target[last]) ? target[last] : {}, expandDots(value)) : value;
  }
  return out;
}

/** Recursive merge with data-layer-helper semantics. Returns the merged value (does not mutate `into`). */
export function merge(into: Json | undefined, from: Json): Json {
  if (isPlain(into) && isPlain(from)) {
    const out: Obj = { ...into };
    for (const [k, v] of Object.entries(from)) out[k] = merge(into[k], v);
    return out;
  }
  if (Array.isArray(into) && Array.isArray(from)) {
    const out: Json[] = [...into];
    from.forEach((v, i) => { out[i] = merge(into[i], v); });
    return out;
  }
  return from;
}

/** Read a dotted path (Data Layer Variable, version 2). Undefined when any step is missing. */
export function getPath(model: Obj, path: string): Json | undefined {
  let cur: Json | undefined = model;
  for (const part of path.split('.')) {
    if (Array.isArray(cur) && /^\d+$/.test(part)) cur = cur[Number(part)];
    else if (isPlain(cur)) cur = cur[part];
    else return undefined;
    if (cur === undefined) return undefined;
  }
  return cur;
}

export class DataModel {
  private state: Obj = {};

  push(entry: unknown): void {
    if (!isPlain(entry)) return;
    this.state = merge(this.state, expandDots(entry as Obj)) as Obj;
  }

  get(path: string): Json | undefined {
    return getPath(this.state, path);
  }

  snapshot(): Obj {
    return structuredClone(this.state);
  }

  /** A new page load starts with an empty model. */
  reset(): void {
    this.state = {};
  }
}
