import { describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { parseGa4 } from '../../src/parsers/ga4.js';
import { evaluate } from '../../src/rules/index.js';
import { dataLayerToHit } from '../../src/runner.js';
import type { Hit } from '../../src/types.js';

const ID = 'G-SHOP1234';
const SANDBOX = 'https://shop.test/web-pixels@c50d/custom/web-pixel-689@1/sandbox/modern/';
const plan = parsePlan('name: t\nevents:\n  - id: pv\n    destination: ga4\n    event: page_view\n');
const journeys = parseJourneys('base_url: https://shop.test\njourneys:\n  - name: visit\n    steps:\n      - goto: /\n        expect: [pv]\n', plan);

let n = 0;
const at = { stepIndex: 0, userConsent: 'unknown' as const, timestamp: 0 };
const sent = (dl: string, own: boolean, id = ID): Hit => {
  const url = `https://www.google-analytics.com/g/collect?v=2&tid=${id}&dl=${encodeURIComponent(dl)}&en=page_view${own ? '&_ee=1' : ''}`;
  return { ...parseGa4(new URL(url))[0], id: `h${++n}`, request: { url, method: 'POST' }, pageUrl: dl, ...at };
};
const push = (entry: unknown): Hit => ({ destination: 'datalayer', ...dataLayerToHit(entry)!, id: `h${++n}`, request: { url: 'dataLayer.push', method: 'JS' }, pageUrl: '', ...at });
const config = (settings: object) => push({ __gtag: ['config', ID, settings] });
const issues = (...hits: Hit[]) => evaluate(plan, journeys, [{
  journey: 'visit', device: 'desktop-chrome', browser: 'chromium', hits, sensitiveValues: [], startedAt: '', durationMs: 0,
  steps: [{ index: 0, label: 'goto /', ok: true, url: 'https://shop.test/', durationMs: 1 }],
}]).issues;

describe('why page_view was sent twice', () => {
  it('names the Shopify custom pixel and the setting the tag did not follow', () => {
    const [i, ...rest] = issues(push({ __gtag: ['js', {}] }), config({ send_page_view: false }), sent(SANDBOX, false), sent('https://shop.test/', true));
    expect(rest).toEqual([]);
    expect(i.rule).toBe('duplicate_event');
    expect(i.message).toContain('Shopify custom pixel');
    expect(i.message).toContain('did not follow it');
  });

  it('suggests keeping one when the site never turned the automatic one off', () => {
    const { message } = issues(config({}), sent('https://shop.test/', false), sent('https://shop.test/', true))[0];
    expect(message).toContain('Keep one');
    expect(message).not.toMatch(/Shopify|did not follow/);
  });

  it('gives no cause when the requests do not show one', () => {
    const page = 'https://shop.test/';
    for (const hits of [
      [config({}), sent(page, true), sent(page, true)], // the site sent both
      [config({}), sent(page, false), sent(page, false)],
      [config({}), push({ event: 'gtm.historyChange-v2' }), sent(page, false), sent(page, true)], // may follow a history change
      [config({}), sent(page, false), sent(page, true, 'G-OTHER123')], // two properties
      [sent(page, false), sent(page, true)], // the dataLayer was not seen
    ]) expect(issues(...hits)[0].message).toMatch(/\(expected once\)\.$/);
  });

  it('reads the mark from each line of a batched request', () => {
    const url = new URL(`https://www.google-analytics.com/g/collect?v=2&tid=${ID}`);
    expect(parseGa4(url, 'en=page_view\r\nen=view_item&_ee=1').map((e) => e.explicit)).toEqual([false, true]);
  });
});

it('leaves commands to the Google tag and GTM\'s own events out of "not in the plan", but not the site\'s events', () => {
  const found = issues(sent('https://shop.test/', false), push({ __gtag: ['set', {}] }), push({ __gtag: ['event', 'x'] }), push({ event: 'gtm.dom' }), push({ event: 'gtmark_signup' }));
  expect(found.map((i) => i.message)).toEqual(['datalayer event "gtmark_signup" is not in the tracking plan.']);
});
