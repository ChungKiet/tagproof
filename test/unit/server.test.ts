import { afterEach, describe, expect, it } from 'vitest';
import { parseJourneys, parsePlan } from '../../src/config.js';
import { evaluate } from '../../src/rules/index.js';
import { attachServerHits } from '../../src/scan.js';
import { createServer } from 'node:http';
import { parseServerRequest, RelaySource, ServerSink } from '../../src/server/sink.js';
import type { Hit, RunResult, ServerHit } from '../../src/types.js';

const HASH = 'a'.repeat(64);
const NOW = 1_800_000_000_000;

describe('parseServerRequest', () => {
  it('reads Meta Conversions API JSON and form posts', () => {
    const event = {
      event_name: 'Purchase', event_id: 'purchase-1', event_time: 1_800_000_000, action_source: 'website',
      event_source_url: 'https://shop.test/thanks', user_data: { em: [HASH], fbp: 'fb.1.1.2' }, custom_data: { value: 29, currency: 'USD' },
    };
    const [json] = parseServerRequest('POST', '/v19.0/123/events', JSON.stringify({ data: [event], test_event_code: 'TEST1' }));
    expect(json).toMatchObject({
      destination: 'meta', event: 'Purchase', trackingId: '123', eventId: 'purchase-1', eventTime: 1_800_000_000,
      timeUnit: 'seconds', actionSource: 'website', fbp: 'fb.1.1.2', params: { value: 29, currency: 'USD' }, testCode: 'TEST1',
    });
    const form = new URLSearchParams({ data: JSON.stringify([event]), access_token: 'x' }).toString();
    expect(parseServerRequest('POST', '/v21.0/123/events', form)[0].eventId).toBe('purchase-1');
  });

  it('reads GA4 Measurement Protocol batches', () => {
    const body = { client_id: '1.2', user_id: 'u1', timestamp_micros: NOW * 1000, consent: { ad_user_data: 'DENIED' },
      events: [{ name: 'purchase', params: { transaction_id: 'T1', value: 29 } }, { name: 'refund', params: {} }] };
    const events = parseServerRequest('POST', '/mp/collect?measurement_id=G-1&api_secret=s', JSON.stringify(body));
    expect(events.map((e) => e.event)).toEqual(['purchase', 'refund']);
    expect(events[0]).toMatchObject({ destination: 'ga4', trackingId: 'G-1', clientId: '1.2', userId: 'u1', timeUnit: 'micros', consent: { adUserData: 'DENIED' } });
    expect(parseServerRequest('POST', '/debug/mp/collect?measurement_id=G-1', JSON.stringify(body))).toHaveLength(2);
  });

  it('reads TikTok Events API 2.0 batches and 1.x single events', () => {
    const v2 = { event_source: 'web', event_source_id: 'CPIX', data: [{ event: 'CompletePayment', event_time: 1_800_000_000, event_id: 'p1', user: { email: HASH, ttp: 't1' }, properties: { value: 9 }, page: { url: 'https://shop.test/' } }] };
    expect(parseServerRequest('POST', '/open_api/v1.3/event/track/', JSON.stringify(v2))[0]).toMatchObject({
      destination: 'tiktok', event: 'CompletePayment', trackingId: 'CPIX', eventId: 'p1', ttp: 't1', sourceUrl: 'https://shop.test/', params: { value: 9 },
    });
    const v1 = { pixel_code: 'CPIX', event: 'CompletePayment', event_id: 'p1', timestamp: '2027-01-15T08:00:00Z', context: { user: { email: HASH } }, properties: {} };
    const [one] = parseServerRequest('POST', '/open_api/v1.2/pixel/track/', JSON.stringify(v1));
    expect(one.eventTime).toBe(Date.parse('2027-01-15T08:00:00Z') / 1000);
  });

  it('ignores unknown paths and bad bodies', () => {
    expect(parseServerRequest('POST', '/collect', '{}')).toEqual([]);
    expect(parseServerRequest('POST', '/v19.0/123/events', 'not json')).toEqual([]);
  });
});

describe('ServerSink', () => {
  let sink: ServerSink | undefined;
  afterEach(async () => { await sink?.close(); });

  it('answers like the vendors and hands over what it received', async () => {
    sink = new ServerSink();
    const url = await sink.start(0);
    const meta = await fetch(`${url}/v19.0/123/events`, { method: 'POST', body: JSON.stringify({ data: [{ event_name: 'Lead', event_time: 1 }] }) });
    expect(await meta.json()).toMatchObject({ events_received: 1 });
    const mp = await fetch(`${url}/mp/collect?measurement_id=G-1`, { method: 'POST', body: JSON.stringify({ client_id: 'c', events: [{ name: 'x' }] }) });
    expect(mp.status).toBe(204);
    await fetch(`${url}/wrong/path`, { method: 'POST', body: '{}' });
    expect((await sink.drain()).map((e) => e.event)).toEqual(['Lead', 'x']);
    expect(await sink.drain()).toEqual([]);
    expect(sink.unknown.map((u) => u.url)).toEqual(['/wrong/path']);
  });
});

describe('secrets in server requests', () => {
  it('are masked before they reach a report', () => {
    const [mp] = parseServerRequest('POST', '/mp/collect?measurement_id=G-1&api_secret=S3CRET', JSON.stringify({ client_id: 'c', events: [{ name: 'x' }] }));
    expect(mp.request.url).toBe('/mp/collect?measurement_id=G-1&api_secret=***');
    const form = new URLSearchParams({ data: JSON.stringify([{ event_name: 'Lead', event_time: 1 }]), access_token: 'EAAB' }).toString();
    const [capi] = parseServerRequest('POST', '/v19.0/1/events', form);
    expect(capi.request.body).not.toContain('EAAB');
    const [json] = parseServerRequest('POST', '/v19.0/1/events?access_token=EAAB', JSON.stringify({ data: [{ event_name: 'Lead' }], access_token: 'EAAB' }));
    expect(JSON.stringify(json.request)).not.toContain('EAAB');
  });
});

describe('RelaySource', () => {
  it('decodes the calls the service relays and keeps unknown paths', async () => {
    const server = createServer((req, res) => {
      expect(req.url).toBe('/tok/drain');
      res.setHeader('content-type', 'application/json');
      res.end(JSON.stringify({
        ingest: 'https://tp.example.com/ingest/…abcd',
        requests: [
          { method: 'POST', url: '/v19.0/1/events', body: JSON.stringify({ data: [{ event_name: 'Purchase', event_time: 1 }] }), at: 42 },
          { method: 'POST', url: '/collect?x=1', body: '{}', at: 43 },
        ],
      }));
    });
    await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
    const { port } = server.address() as { port: number };
    try {
      const relay = new RelaySource(`http://127.0.0.1:${port}/tok`);
      const got = await relay.drain();
      expect(got.map((e) => [e.event, e.receivedAt])).toEqual([['Purchase', 42]]);
      expect(relay.url).toBe('https://tp.example.com/ingest/…abcd');
      expect(relay.unknown).toEqual([{ method: 'POST', url: '/collect', at: 43 }]);
    } finally {
      server.close();
    }
  });
});

// ---------- rules ----------

const plan = parsePlan(`
name: server
consent: { required: true }
events:
  - id: ga4.purchase
    destination: ga4
    event: purchase
  - id: meta.Purchase
    destination: meta
    event: Purchase
    require_event_id: true
    server: required
  - id: tiktok.CompletePayment
    destination: tiktok
    event: CompletePayment
    server: required
`);

const journeys = parseJourneys(`
base_url: http://shop.test
journeys:
  - name: buy
    steps:
      - goto: /
        consent: granted
      - click: "#pay"
`, plan);

let n = 0;
function hit(p: Partial<Hit> & Pick<Hit, 'destination' | 'event'>): Hit {
  return { id: `h${++n}`, params: {}, request: { url: 'https://x.test/', method: 'GET' }, pageUrl: 'http://shop.test/', timestamp: NOW, stepIndex: 1, userConsent: 'granted', ...p };
}
function srv(p: Partial<ServerHit> & Pick<ServerHit, 'destination' | 'event'>): ServerHit {
  return { id: `s${++n}`, params: {}, timeUnit: 'seconds', userData: {}, request: { url: '/', method: 'POST' }, receivedAt: NOW, stepIndex: 1, userConsent: 'granted', ...p };
}

const metaBrowser = (extra: Partial<Hit> = {}) => hit({
  destination: 'meta', event: 'Purchase', eventId: 'purchase-1', params: { value: 29, currency: 'USD' },
  request: { url: 'https://www.facebook.com/tr/?id=1&ev=Purchase&fbp=fb.1.1.2', method: 'GET' }, ...extra,
});
const metaServer = (extra: Partial<ServerHit> = {}) => srv({
  destination: 'meta', event: 'Purchase', eventId: 'purchase-1', eventTime: NOW / 1000, actionSource: 'website', sourceUrl: 'https://shop.test/',
  fbp: 'fb.1.1.2', userData: { em: [HASH], fbp: 'fb.1.1.2', client_user_agent: 'UA' }, params: { value: 29, currency: 'USD' }, ...extra,
});
const ttBrowser = () => hit({ destination: 'tiktok', event: 'CompletePayment', eventId: 'purchase-1' });
const ttServer = (extra: Partial<ServerHit> = {}) => srv({ destination: 'tiktok', event: 'CompletePayment', eventId: 'purchase-1', eventTime: NOW / 1000, userData: { email: HASH }, ...extra });

function run(hits: Hit[], serverHits: ServerHit[] | undefined): RunResult {
  return {
    journey: 'buy', device: 'desktop-chrome', browser: 'chromium', hits, serverHits, sensitiveValues: ['jane@example.com'],
    steps: [{ index: 0, label: 'a', ok: true, url: 'http://shop.test/', durationMs: 1 }, { index: 1, label: 'b', ok: true, url: 'http://shop.test/', durationMs: 1 }],
    startedAt: '', durationMs: 0,
  };
}
const rules = (hits: Hit[], server: ServerHit[] | undefined) =>
  evaluate(plan, journeys, [run(hits, server)]).issues.filter((i) => i.rule.startsWith('server_')).map((i) => i.rule).sort();

describe('server rules', () => {
  it('are silent for a correct pair and when no sink was used', () => {
    expect(rules([metaBrowser(), ttBrowser()], [metaServer(), ttServer()])).toEqual([]);
    expect(rules([metaBrowser(), ttBrowser()], undefined)).toEqual([]);
  });

  it('report a planned server twin that never came', () => {
    expect(rules([metaBrowser(), ttBrowser()], [metaServer()])).toEqual(['server_event_missing']);
  });

  it('report missing and different event ids', () => {
    expect(rules([metaBrowser({ eventId: undefined }), ttBrowser()], [metaServer(), ttServer()])).toEqual(['server_dedup_missing_id']);
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ eventId: 'uuid-9' }), ttServer()])).toEqual(['server_dedup_id_mismatch']);
  });

  it('report the same id under another name', () => {
    expect(rules([metaBrowser(), ttBrowser()], [metaServer(), ttServer({ event: 'Purchase' })])).toEqual(['server_event_name_mismatch']);
  });

  it('report value, browser id and timestamp problems', () => {
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ params: { value: 24, currency: 'usd' } }), ttServer()])).toEqual(['server_value_mismatch']);
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ fbp: 'fb.1.9.9' }), ttServer()])).toEqual(['server_identity_mismatch']);
    const noFbp = metaServer({ fbp: undefined, userData: { em: [HASH], client_user_agent: 'UA' } });
    expect(rules([metaBrowser(), ttBrowser()], [noFbp, ttServer()])).toEqual(['server_match_keys']);
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ eventTime: NOW }), ttServer()])).toEqual(['server_bad_timestamp']);
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ eventTime: NOW / 1000 - 9 * 86_400 }), ttServer()])).toEqual(['server_bad_timestamp']);
  });

  it('report unhashed match keys and typed personal data', () => {
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ userData: { em: ['jane@example.com'], fbp: 'fb.1.1.2', client_user_agent: 'UA' } }), ttServer()]))
      .toEqual(['server_unhashed_pii']);
    expect(rules([metaBrowser(), ttBrowser()], [metaServer(), ttServer({ params: { note: 'Jane@Example.com' } })])).toEqual(['server_unhashed_pii']);
  });

  it('report incomplete Conversions API events', () => {
    const bare = metaServer({ actionSource: 'website', sourceUrl: undefined, userData: { em: [HASH], fbp: 'fb.1.1.2' } });
    const issues = evaluate(plan, journeys, [run([metaBrowser(), ttBrowser()], [bare, ttServer()])]).issues.filter((i) => i.rule === 'server_missing_required');
    expect(issues.map((i) => i.details?.field).sort()).toEqual(['event_source_url', 'user_data.client_user_agent']);
  });

  it('report server events sent without consent', () => {
    expect(rules([metaBrowser(), ttBrowser()], [metaServer({ userConsent: 'denied' }), ttServer()])).toEqual(['server_consent_violation']);
  });

  it('report GA4 events counted by gtag and MP, and a foreign client_id', () => {
    const browser = hit({ destination: 'ga4', event: 'purchase', params: { transaction_id: 'T1' }, request: { url: 'https://www.google-analytics.com/g/collect?v=2&tid=G-1&cid=111.222', method: 'POST' } });
    const mp = (extra: Partial<ServerHit> = {}) => srv({ destination: 'ga4', event: 'purchase', timeUnit: 'micros', eventTime: NOW * 1000, clientId: '111.222', params: { transaction_id: 'T1' }, ...extra });
    expect(rules([browser], [mp()])).toEqual(['server_double_count']);
    expect(rules([browser], [mp({ params: { transaction_id: 'T2' } })])).toEqual([]);
    expect(rules([browser], [mp({ clientId: '9.9', params: { transaction_id: 'T2' } })])).toEqual(['server_identity_mismatch']);
    expect(rules([browser], [mp({ eventTime: NOW, params: { transaction_id: 'T2' } })])).toEqual(['server_bad_timestamp']);
  });

  it('rejects `server` on GA4 plan events', () => {
    expect(() => parsePlan('name: x\nevents:\n  - { id: a, destination: ga4, event: purchase, server: required }')).toThrow(/server/);
  });
});

describe('attachServerHits', () => {
  it('places server events on the step that was running and gives them its consent', () => {
    const r = run([], undefined);
    r.steps[0].at = 1000;
    r.steps[1].at = 2000;
    const received = [
      { ...metaServer(), receivedAt: 500 },
      { ...metaServer(), receivedAt: 1500 },
      { ...metaServer(), receivedAt: 2500 },
    ];
    const out = attachServerHits(r, received, [undefined, 'granted']);
    expect(out.map((s) => [s.id, s.stepIndex, s.userConsent])).toEqual([['s1', 0, 'unknown'], ['s2', 0, 'unknown'], ['s3', 1, 'granted']]);
  });
});
