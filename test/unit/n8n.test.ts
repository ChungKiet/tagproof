import { readdirSync, readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

const dir = new URL('../../n8n/', import.meta.url);
const files = readdirSync(dir).filter((f) => f.endsWith('.json'));

// The full run in a real n8n is scripts/test-n8n.mjs; this keeps the files importable.
describe.each(files)('n8n/%s', (file) => {
  const text = readFileSync(new URL(file, dir), 'utf8');
  const flow = JSON.parse(text);
  const names: string[] = flow.nodes.map((n: { name: string }) => n.name);

  it('connects nodes that exist, each with a name of its own', () => {
    expect(new Set(names).size).toBe(names.length);
    for (const [from, out] of Object.entries<{ main: { node: string }[][] }>(flow.connections)) {
      expect(names).toContain(from);
      for (const to of out.main.flat()) expect(names).toContain(to.node);
    }
    for (const [, name] of text.matchAll(/\$\('([^']+)'\)/g)) expect(names).toContain(name);
  });

  it('has code that parses, is off, and holds no key', () => {
    const AsyncFunction = (async () => {}).constructor as FunctionConstructor;
    for (const n of flow.nodes) if (n.parameters.jsCode) expect(() => new AsyncFunction(n.parameters.jsCode), n.name).not.toThrow();
    expect(flow.active).toBe(false);
    expect(text).not.toMatch(/Bearer [\w-]{4}|shp(at|ss|ca)_|PRIVATE KEY|iam\.gserviceaccount\.com|test-n8n|demo\.myshopify/);
  });
});
