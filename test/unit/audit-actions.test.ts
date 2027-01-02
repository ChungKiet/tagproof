import { expect, it } from 'vitest';
import { siteProfile, signal, type Button } from '../../src/audit/actions.js';
import type { Hit } from '../../src/types.js';

const button = (kind: Button['kind']): Button => ({
  kind, label: 'Test', device: 'computer', suggested: kind + '_click', status: 'untested', detail: '',
});
const hit = (event: string, destination: Hit['destination'] = 'ga4') => ({ event, destination } as Hit);

it('infers type conservatively and prioritises a shop over marketing links', () => {
  const software = [button('demo'), button('signup')];
  expect(siteProfile(true, software, []).type).toBe('Online shop');
  expect(siteProfile(false, software, []).type).toBe('Software / SaaS');
  expect(siteProfile(false, [button('signup')], []).type).toBe('Landing page');
  expect(siteProfile(false, [button('quote')], []).type).toBe('Service business');
  expect(siteProfile(false, [], [{ kind: 'form', name: 'Request', result: 'not_tested', note: '' }]).type).toBe('Service business');
  expect(siteProfile(false, [], []).type).toBe('General website');
});

it('does not equate intent with a completed conversion or a local push with delivery', () => {
  const demo = button('demo');
  expect(signal(demo, [hit('demo_click')]).status).toBe('seen');
  expect(signal(demo, [hit('demo_click', 'datalayer')]).status).toBe('review');
  expect(signal(demo, [hit('page_view'), hit('scroll')]).status).toBe('unseen');
  expect(signal(demo, [hit('click')]).status).toBe('review');
  expect(signal(demo, [hit('demo_click'), hit('generate_lead')]).detail).toContain('successful submission');
  expect(signal(button('signup'), [hit('sign_up')]).status).toBe('review');
  expect(signal(demo, [hit('name@private.example')]).detail).not.toContain('private');
});
