/** Which events the daily checks written by an audit insist on, step by step. */
import { describe, expect, it } from 'vitest';
import { monitorFiles, type MonitorInput } from '../../src/audit/monitor.js';
import type { Role } from '../../src/audit/funnel.js';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { evaluate } from '../../src/rules/index.js';
import type { Hit, RunResult } from '../../src/types.js';

const ROLES: Role[] = ['home', 'accept', 'product', 'add_to_cart', 'cart'];
type Sent = Partial<Record<number, string[]>>;

function runOf(sent: Sent, name: string, device: string, until = ROLES.length, early = 'G111'): RunResult {
  let n = 0;
  const hits = Object.entries(sent).flatMap(([i, events]) => events!.map((event): Hit => ({
    id: `h${++n}`, destination: 'ga4', event, params: {}, request: { url: '', method: 'GET' }, pageUrl: '', timestamp: 0, stepIndex: Number(i), userConsent: Number(i) ? 'granted' : 'unknown',
    consentSignal: Number(i) || early === 'G111' ? { raw: 'G111', adStorage: 'granted', analyticsStorage: 'granted' } : { raw: 'G100', adStorage: 'denied', analyticsStorage: 'denied' },
  })));
  return { journey: name, device, browser: 'chromium', hits, sensitiveValues: [], startedAt: '', durationMs: 0, steps: ROLES.slice(0, until).map((label, index) => ({ index, label, ok: true, url: '', durationMs: 0 })) };
}

function files(visits: { label: string; device: string; sent: Sent }[], early?: string) {
  const steps = [{ goto: '/' }, { click: '#yes', consent: 'granted' }, { goto: '/p' }, { click: '#add' }, { goto: '/cart' }] as MonitorInput['refuse']['steps'];
  const data = (v: { label: string; device: string; sent: Sent }) => ({ label: v.label, device: v.device, run: runOf(v.sent, v.label, v.device, ROLES.length, early), roles: ROLES, reached: new Set(ROLES), addConfirmed: true, steps });
  const f = monitorFiles({ origin: 'https://shop.example', title: '', hasBanner: true, settleMs: 100, visits: visits.map(data),
    refuse: { ...data({ label: 'computer', device: 'desktop-chrome', sent: {} }), roles: ['home', 'reject'], steps: [{ goto: '/' }, { click: '#no', consent: 'denied' }] as MonitorInput['refuse']['steps'], run: { ...runOf({}, 'r', 'desktop-chrome', 2) } } })!;
  const plan = parsePlan(f.plan);
  return { plan, journeys: parseJourneys(f.journeys, plan) };
}
const expected = (f: ReturnType<typeof files>, j: number) => f.journeys.journeys[j].steps.map((s) => s.expect.map((e) => (typeof e === 'string' ? e : e.event).replace('ga4.', '')).join('+'));

describe('daily checks written by an audit', () => {
  const normal: Sent = { 1: ['page_view'], 2: ['page_view', 'view_item'], 3: ['add_to_cart'], 4: ['page_view'] };
  it('expects page views where they were seen: after the choice, not before', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: normal }]);
    expect(expected(f, 0)).toEqual(['', 'page_view', 'page_view+view_item', 'add_to_cart', 'page_view']);
  });
  it('fails when the tag is gone, also on a site that only sends page views', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: { 1: ['page_view'], 2: ['page_view'] } }]);
    const check = (sent: Sent) => evaluate(f.plan, f.journeys, [runOf(sent, 'Visit on a computer', 'desktop-chrome'), runOf({}, 'Visitor refuses cookies', 'desktop-chrome', 2)]).issues.filter((i) => i.severity === 'error').map((i) => `${i.rule} ${i.stepIndex}`);
    expect(check({ 1: ['page_view'], 2: ['page_view'] })).toEqual([]);
    expect(check({})).toEqual(['missing_event 1', 'missing_event 2']);
  });
  it('expects an event that comes from the cart page on the cart page', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: { 1: ['page_view'], 4: ['page_view', 'add_to_cart'] } }]);
    expect(expected(f, 0)[3]).toBe('');
    expect(expected(f, 0)[4]).toBe('page_view+add_to_cart');
  });
  it('holds a device that never sent it to the step of the others', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: normal }, { label: 'phone', device: 'android', sent: { 1: ['page_view'], 2: ['page_view', 'view_item'], 4: ['page_view'] } }]);
    expect(expected(f, 1)[3]).toBe('add_to_cart');
  });
  it('does not expect what was sent before the visitor agreed: that is the bug, not the target', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: { ...normal, 0: ['page_view'] } }]);
    expect(expected(f, 0)).toEqual(['', 'page_view', 'page_view+view_item', 'add_to_cart', 'page_view']);
  });
  it('expects a cookieless page view before the choice, which is allowed, and fails when it is gone', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: { 0: ['page_view'] } }], 'G100');
    expect(expected(f, 0)).toEqual(['page_view', '', '', '', '']);
    const errors = (sent: Sent) => evaluate(f.plan, f.journeys, [runOf(sent, 'Visit on a computer', 'desktop-chrome', ROLES.length, 'G100'), runOf({}, 'Visitor refuses cookies', 'desktop-chrome', 2)]).issues.filter((i) => i.severity === 'error').map((i) => `${i.rule} ${i.stepIndex}`);
    expect(errors({ 0: ['page_view'] })).toEqual([]);
    expect(errors({})).toEqual(['missing_event 0']);
  });
  it('expects nothing from a visitor who refuses', () => {
    const f = files([{ label: 'computer', device: 'desktop-chrome', sent: normal }]);
    expect(expected(f, 1)).toEqual(['', '']);
  });
});
