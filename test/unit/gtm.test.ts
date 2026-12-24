import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { parsePlan } from '../../src/config.js';
import { classify, resolveConstant } from '../../src/gtm/classify.js';
import { parseContainer, type RawTag, type RawTrigger, type RawVariable } from '../../src/gtm/container.js';
import { analyzeContainer, closest } from '../../src/gtm/lint.js';
import { gtmToJson, renderGtmHtml, renderGtmMarkdown } from '../../src/gtm/report.js';

const plan = parsePlan(readFileSync('examples/demo-shop/tracking-plan.yaml', 'utf8'));
const demo = (file: string) => analyzeContainer(parseContainer(readFileSync(`examples/demo-shop/${file}`, 'utf8')), plan);

const T = (key: string, value: string) => ({ type: 'TEMPLATE', key, value });
const html = (code: string) => [T('html', code)];
const ce = (triggerId: string, name: string, event: string, type = 'EQUALS'): RawTrigger => ({
  triggerId, name, type: 'CUSTOM_EVENT',
  customEventFilter: [{ type, parameter: [T('arg0', '{{_event}}'), T('arg1', event)] }],
});

/** A container from parts, with Page Path / Page URL / Event built-ins enabled. */
function container(tag: RawTag[], trigger: RawTrigger[] = [], variable: RawVariable[] = []) {
  return parseContainer(JSON.stringify({
    containerVersion: {
      containerVersionId: '1', container: { publicId: 'GTM-TEST', usageContext: ['WEB'] },
      tag, trigger, variable,
      builtInVariable: [{ type: 'PAGE_PATH', name: 'Page Path' }, { type: 'PAGE_URL', name: 'Page URL' }, { type: 'EVENT', name: 'Event' }],
    },
  }));
}
const rules = (c: ReturnType<typeof container>, p = undefined as Parameters<typeof analyzeContainer>[1]) =>
  analyzeContainer(c, p).findings.map((f) => f.rule).sort();

describe('GTM demo containers', () => {
  it('finds every planted mistake in the broken container', () => {
    const a = demo('gtm-container.json');
    const found = new Set(a.findings.map((f) => f.rule));
    for (const rule of [
      'undefined_variable', 'missing_tag_reference', 'never_fires', 'impossible_condition', 'duplicate_tag',
      'duplicate_base_code', 'conversion_on_every_page', 'missing_transaction_id', 'missing_event_id',
      'ecommerce_items_missing', 'ga4_no_google_tag', 'google_tag_too_late', 'legacy_universal_analytics',
      'consent_default_too_late', 'ad_tag_ignores_consent', 'pii_to_ga4', 'document_write',
      'multiple_measurement_ids', 'hardcoded_id', 'paused_tags', 'unused_triggers', 'unused_variables',
      'plan_param_not_mapped', 'event_name_not_in_plan', 'tag_not_in_plan',
    ]) expect(found, rule).toContain(rule);
    expect(a.stats).toMatchObject({ tags: 21, activeTags: 20, pausedTags: 1, usesConsentMode: true });
  });

  it('reports nothing on the fixed container (no false alarms)', () => {
    expect(demo('gtm-container.fixed.json').findings).toEqual([]);
  });

  it('explains findings with names, not ids, and suggests the fix', () => {
    const a = demo('gtm-container.json');
    const typo = a.findings.find((f) => f.rule === 'undefined_variable')!;
    expect(typo.message).toContain('Did you mean {{DLV - ecommerce.value}}?');
    const path = a.findings.find((f) => f.rule === 'impossible_condition')!;
    expect(path.fix).toContain('"/thank-you.html"');
    expect(path.message).toContain('Affected: "TikTok - CompletePayment"');
    const naming = a.findings.find((f) => f.rule === 'event_name_not_in_plan')!;
    expect(naming.message).toMatch(/waits for the dataLayer event "Purchase", but the plan says the site pushes "purchase".*"Meta - Purchase"/);
  });

  it('keeps fingerprints free of ids so container versions can be diffed', () => {
    for (const f of demo('gtm-container.json').findings) expect(f.fingerprint).not.toMatch(/\|\d+$/);
  });

  it('renders HTML, Markdown and JSON', () => {
    const a = demo('gtm-container.json');
    const page = renderGtmHtml(a);
    expect(page).toContain('14 error(s) to fix');
    expect(page).toContain('Tag inventory');
    expect(page).not.toContain('<script');
    expect(renderGtmMarkdown(a, 5)).toMatch(/\*\*14 error\(s\)\*\*[\s\S]*…and 24 more/);
    const json = gtmToJson(a) as { tags: { name: string; params: string[]; firesOn: string[] }[] };
    expect(json.tags.find((t) => t.name === 'Google Ads - purchase')).toMatchObject({ params: ['currency', 'value'], firesOn: ['All Pages'] });
  });
});

describe('GTM tag classification', () => {
  const c = container([], [], [{ variableId: '1', name: 'GA4 ID', type: 'c', parameter: [T('value', 'G-ABC123')] }]);
  const tag = (code: string): RawTag => ({ tagId: '1', name: 'x', type: 'html', parameter: html(code) });

  it('reads Meta, TikTok and gtag calls in Custom HTML', () => {
    const meta = classify(tag("<script>fbq('track', 'Purchase', { value: {{DLV - v}}, currency: 'USD' }, { eventID: {{DLV - id}} });</script>"), c);
    expect(meta).toMatchObject({ vendor: 'meta', kind: 'event', events: ['Purchase'], hasEventId: true });
    expect([...meta.params]).toEqual(['value', 'currency']);

    const tiktok = classify(tag("<script>ttq.load('CABC');ttq.track('CompletePayment', { value: 1, contents: [] });</script>"), c);
    expect(tiktok).toMatchObject({ vendor: 'tiktok', kind: 'event', trackingIds: ['CABC'], hasEventId: false });
    expect(tiktok.params.has('items')).toBe(true);

    const ads = classify(tag("<script>gtag('event', 'conversion', { send_to: 'AW-123/abcLabel', value: 5, transaction_id: '1' });</script>"), c);
    expect(ads).toMatchObject({ vendor: 'gads', kind: 'conversion', events: ['abcLabel'], trackingIds: ['AW-123'] });

    const base = classify(tag("<script>fbq('init', {{Pixel}}); fbq('track', 'PageView');</script>"), c);
    expect(base).toMatchObject({ vendor: 'meta', kind: 'config', events: ['PageView'], trackingIds: ['{{Pixel}}'] });

    const consent = classify(tag("<script>gtag('consent', 'default', { ad_storage: 'denied' });</script>"), c);
    expect(consent).toMatchObject({ kind: 'consent', setsConsentDefault: true });
  });

  it('resolves Constant variables used as IDs', () => {
    expect(resolveConstant('{{GA4 ID}}', c)).toBe('G-ABC123');
    expect(resolveConstant('{{GA4 ID}}-x', c)).toBe('{{GA4 ID}}-x');
    expect(classify({ tagId: '1', name: 'g', type: 'googtag', parameter: [T('tagId', '{{GA4 ID}}')] }, c).vendor).toBe('ga4');
  });

  it('suggests close names only when they are plausible', () => {
    expect(closest('addToCart', ['add_to_cart', 'purchase'])).toBe('add_to_cart');
    expect(closest('Purchase', ['purchase'])).toBe('purchase');
    expect(closest('sign_up', ['purchase', 'add_to_cart'])).toBeUndefined();
  });
});

describe('GTM rules', () => {
  const purchase = ce('10', 'CE - purchase', 'purchase');

  it('flags a conversion on a confirmation page view only when it has no dedup id', () => {
    const pv: RawTrigger = { triggerId: '11', name: 'PV - thank you', type: 'PAGEVIEW', filter: [{ type: 'CONTAINS', parameter: [T('arg0', '{{Page Path}}'), T('arg1', '/thank-you')] }] };
    const ads = (orderId?: string): RawTag => ({
      tagId: '1', name: 'Ads', type: 'awct', firingTriggerId: ['11'],
      parameter: [T('conversionId', '1'), T('conversionLabel', 'x'), ...(orderId ? [T('orderId', orderId)] : [])],
    });
    expect(rules(container([ads()], [pv]))).toEqual(['conversion_reload_risk', 'missing_transaction_id']);
    expect(rules(container([ads('{{Order}}')], [pv], [{ variableId: '1', name: 'Order', type: 'v', parameter: [T('name', 'order')] }]))).toEqual([]);
  });

  it('treats advanced matching as a note and plain PII to a vendor as an error', () => {
    const email: RawVariable = { variableId: '1', name: 'DLV - email', type: 'v', parameter: [T('name', 'user.email')] };
    const matching: RawTag = { tagId: '1', name: 'Meta base', type: 'html', firingTriggerId: ['2147479553'], parameter: html("<script>fbq('init', '1', { em: {{DLV - email}} }); fbq('track', 'PageView');</script>") };
    const leak: RawTag = { tagId: '2', name: 'Pixel img', type: 'img', firingTriggerId: ['2147479553'], parameter: [T('url', 'https://track.example/p?u={{DLV - email}}')] };
    const hashed: RawVariable = { variableId: '2', name: 'DLV - email sha256', type: 'v', parameter: [T('name', 'user.email_sha256')] };
    expect(rules(container([matching], [], [email]))).toEqual(['pii_advanced_matching']);
    expect(rules(container([leak], [], [email]))).toEqual(['pii_to_vendor']);
    expect(rules(container([{ ...leak, parameter: [T('url', 'https://t.example/?u={{DLV - email sha256}}')] }], [], [hashed]))).toEqual([]);
  });

  it('detects sequence loops, self-blocking, invalid regex and padded event names', () => {
    const a: RawTag = { tagId: '1', name: 'A', type: 'html', parameter: html('<script>1</script>'), firingTriggerId: ['10'], setupTag: [{ tagName: 'B' }] };
    const b: RawTag = { tagId: '2', name: 'B', type: 'html', parameter: html('<script>2</script>'), firingTriggerId: ['10'], setupTag: [{ tagName: 'A' }] };
    expect(rules(container([a, b], [purchase]))).toEqual(['sequence_cycle']);

    const blocked: RawTag = { tagId: '3', name: 'C', type: 'html', parameter: html('<script>3</script>'), firingTriggerId: ['10'], blockingTriggerId: ['10'] };
    expect(rules(container([blocked], [purchase]))).toEqual(['blocked_by_own_trigger']);

    const regex = ce('12', 'CE - bad regex', '(add|remove', 'MATCH_REGEX');
    const padded = ce('13', 'CE - padded', 'purchase ');
    const user = (id: string): RawTag => ({ tagId: id, name: `T${id}`, type: 'html', parameter: html('<script></script>'), firingTriggerId: [id === '4' ? '12' : '13'] });
    // A regex on {{_event}} is read as the event pattern; a broken one in a filter is reported.
    const filtered: RawTrigger = { triggerId: '12', name: 'CE - bad regex', type: 'CUSTOM_EVENT', customEventFilter: regex.customEventFilter, filter: [{ type: 'MATCH_REGEX', parameter: [T('arg0', '{{Page URL}}'), T('arg1', '(shop')] }] };
    expect(rules(container([user('4'), user('5')], [filtered, padded]))).toEqual(['impossible_condition', 'invalid_regex']);
  });

  it('counts Custom HTML with no id as a duplicate of a tag with a known id', () => {
    const v: RawVariable = { variableId: '1', name: 'GA4 ID', type: 'c', parameter: [T('value', 'G-ABC123')] };
    const google: RawTag = { tagId: '1', name: 'Google tag', type: 'googtag', parameter: [T('tagId', '{{GA4 ID}}')], firingTriggerId: ['2147479573'] };
    const builtin: RawTag = { tagId: '2', name: 'GA4 purchase', type: 'gaawe', firingTriggerId: ['10'], parameter: [T('eventName', 'purchase'), T('measurementIdOverride', '{{GA4 ID}}'), { type: 'BOOLEAN', key: 'sendEcommerceData', value: 'true' }] };
    const old: RawTag = { tagId: '3', name: 'old', type: 'html', firingTriggerId: ['10'], parameter: html("<script>gtag('event', 'purchase', { transaction_id: 1, value: 2, currency: 'USD', items: [] });</script>") };
    const other: RawTag = { ...old, tagId: '4', name: 'other property', parameter: html("<script>gtag('event', 'purchase', { send_to: 'G-OTHER', transaction_id: 1, value: 2, currency: 'USD', items: [] });</script>") };
    expect(rules(container([google, builtin, old], [purchase], [v]))).toEqual(['duplicate_tag']);
    expect(rules(container([google, builtin], [purchase], [v]))).toEqual([]);
    expect(rules(container([google, builtin, other], [purchase], [v])).filter((r) => r === 'duplicate_tag')).toHaveLength(1);
  });

  it('refuses files that are not web container exports', () => {
    expect(() => parseContainer('{"tag":[]}', 'x.json')).toThrow(/Export Container/);
    expect(() => parseContainer('not json', 'x.json')).toThrow(/not valid JSON/);
    expect(() => parseContainer('{"containerVersion":{"container":{"usageContext":["SERVER"]}}}', 'x.json')).toThrow(/SERVER container/);
  });
});
