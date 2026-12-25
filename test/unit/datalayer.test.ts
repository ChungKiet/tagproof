/** The script that copies dataLayer pushes, run outside a browser. */
import vm from 'node:vm';
import { describe, expect, it } from 'vitest';
import { DATALAYER_HOOK } from '../../src/runner.js';

function page(code: string): { got: Record<string, any>[]; ms: number } {
  const got: string[] = [];
  const window: Record<string, unknown> = { __tagproofDL: (p: unknown) => got.push(JSON.stringify(p)) };
  window.top = {}; // an iframe: no lifecycle messages
  const started = Date.now();
  vm.runInNewContext(`${DATALAYER_HOOK}\nconst dataLayer = window.dataLayer;\n${code}`, { window }, { timeout: 5_000 });
  return { got: got.map((g) => JSON.parse(g)), ms: Date.now() - started };
}

describe('copy of what is pushed', () => {
  it('keeps the items when two pushes share one object', () => {
    const { got } = page(`
      const ecommerce = { value: 24, items: [{ item_id: 'p1' }] };
      dataLayer.push({ event: 'view_item', ecommerce });
      dataLayer.push({ event: 'add_to_cart', ecommerce });`);
    expect(got.map((g) => g.ecommerce)).toEqual([{ value: 24, items: [{ item_id: 'p1' }] }, { value: 24, items: [{ item_id: 'p1' }] }]);
  });
  it('keeps one object used twice in one push', () => {
    expect(page(`const p = { id: 1 }; dataLayer.push({ event: 'x', a: p, b: [p, p] });`).got[0]).toEqual({ event: 'x', a: { id: 1 }, b: [{ id: 1 }, { id: 1 }] });
  });
  it('is not changed by what the page does to the object later', () => {
    const { got } = page(`const o = { event: 'purchase', ecommerce: { value: 24 } }; dataLayer.push(o); o.ecommerce.value = 99; dataLayer.push(o);`);
    expect(got.map((g) => g.ecommerce.value)).toEqual([24, 99]);
  });
  it('survives a real loop, a deep object and a huge one', () => {
    const loop = page(`const o = { event: 'x' }; o.self = o; o.in = { back: o }; dataLayer.push(o);`).got[0];
    expect(loop).toEqual({ event: 'x', self: '[circular]', in: { back: '[circular]' } });
    expect(JSON.stringify(page(`let o = {}; for (let i = 0; i < 50; i++) o = { o }; dataLayer.push(o);`).got[0])).toContain('[too deep]');
    const wide = page(`let o = { leaf: 1 }; for (let i = 0; i < 6; i++) o = Object.fromEntries(Array.from({ length: 30 }, (_, k) => ['k' + k, o])); dataLayer.push(o);`);
    expect(JSON.stringify(wide.got[0])).toContain('[too large]');
    expect(wide.ms).toBeLessThan(3_000);
  });
  it('reads gtag calls', () => {
    expect(page(`function gtag() { dataLayer.push(arguments); } const p = { value: 1 }; gtag('event', 'a', p); gtag('event', 'b', p);`).got).toEqual([{ __gtag: ['event', 'a', { value: 1 }] }, { __gtag: ['event', 'b', { value: 1 }] }]);
  });
});
