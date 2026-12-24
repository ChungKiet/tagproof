/**
 * Server-side events: a local endpoint that speaks the vendors' server APIs, so a backend under test
 * (staging, a server-side GTM container, a queue worker) can point its vendor base URL here instead of
 * at Google / Meta / TikTok. Every call is decoded into ServerHits and handed to the scan, which pairs
 * them with the browser hits of the same journey run.
 *
 *   GA4 Measurement Protocol   POST /mp/collect?measurement_id=G-...&api_secret=...   (also /debug/mp/collect)
 *   Meta Conversions API       POST /v19.0/<pixel id>/events                           (JSON or form data=...)
 *   TikTok Events API          POST /open_api/v1.3/event/track/                        (2.0 "data" batch or 1.x single)
 */
import { createServer, type Server } from 'node:http';
import type { ParamValue, ServerHit } from '../types.js';

type Json = Record<string, unknown>;
const isObj = (v: unknown): v is Json => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string | undefined => (typeof v === 'string' && v !== '' ? v : typeof v === 'number' ? String(v) : undefined);
const num = (v: unknown): number | undefined => {
  if (typeof v === 'number' && Number.isFinite(v)) return v;
  if (typeof v === 'string' && /^-?\d+(\.\d+)?$/.test(v.trim())) return Number(v);
  return undefined;
};

/** A decoded server event before the scan gives it an id, a time and a step. */
export type ParsedServerEvent = Omit<ServerHit, 'id' | 'receivedAt' | 'stepIndex' | 'userConsent'>;

function scalarParams(o: Json, skip: string[] = []): Record<string, ParamValue> {
  const out: Record<string, ParamValue> = {};
  for (const [k, v] of Object.entries(o)) {
    if (!skip.includes(k)) out[k] = v as ParamValue;
  }
  return out;
}

function parseBody(body: string | undefined): unknown {
  if (!body) return undefined;
  const t = body.trim();
  if (t.startsWith('{') || t.startsWith('[')) {
    try { return JSON.parse(t); } catch { return undefined; }
  }
  // Graph API also takes form posts: data=<json array>&access_token=...
  const form = new URLSearchParams(t);
  const data = form.get('data');
  if (data) {
    try { return { data: JSON.parse(data), test_event_code: form.get('test_event_code') ?? undefined }; } catch { return undefined; }
  }
  return undefined;
}

function ga4(url: URL, body: unknown, raw: ServerHit['request']): ParsedServerEvent[] {
  if (!isObj(body) || !Array.isArray(body.events)) return [];
  const consent = isObj(body.consent) ? body.consent : undefined;
  return body.events.filter(isObj).flatMap((e) => {
    const name = str(e.name);
    if (!name) return [];
    const params = isObj(e.params) ? scalarParams(e.params) : {};
    return [{
      destination: 'ga4' as const,
      event: name,
      params,
      items: Array.isArray(params.items) ? (params.items as ServerHit['items']) : undefined,
      trackingId: url.searchParams.get('measurement_id') ?? url.searchParams.get('firebase_app_id') ?? undefined,
      clientId: str(body.client_id) ?? str(body.app_instance_id),
      userId: str(body.user_id),
      eventTime: num(body.timestamp_micros),
      timeUnit: 'micros' as const,
      userData: isObj(body.user_data) ? body.user_data : {},
      consent: consent ? { adUserData: str(consent.ad_user_data), adPersonalization: str(consent.ad_personalization) } : undefined,
      request: raw,
    }];
  });
}

function meta(pixel: string, body: unknown, raw: ServerHit['request']): ParsedServerEvent[] {
  if (!isObj(body) || !Array.isArray(body.data)) return [];
  return body.data.filter(isObj).flatMap((e) => {
    const name = str(e.event_name);
    if (!name) return [];
    const custom = isObj(e.custom_data) ? e.custom_data : {};
    const user = isObj(e.user_data) ? e.user_data : {};
    return [{
      destination: 'meta' as const,
      event: name,
      params: scalarParams(custom),
      trackingId: pixel,
      eventId: str(e.event_id),
      eventTime: num(e.event_time),
      timeUnit: 'seconds' as const,
      actionSource: str(e.action_source),
      sourceUrl: str(e.event_source_url),
      fbp: str(user.fbp),
      userData: user,
      testCode: str(body.test_event_code),
      request: raw,
    }];
  });
}

function tiktokOne(e: Json, pixel: string | undefined, raw: ServerHit['request']): ParsedServerEvent | null {
  const name = str(e.event);
  if (!name) return null;
  // 2.0: user / properties / page at the top of each event; 1.x: context.user, context.page, timestamp (ISO)
  const context = isObj(e.context) ? e.context : {};
  const user = isObj(e.user) ? e.user : isObj(context.user) ? context.user : {};
  const page = isObj(e.page) ? e.page : isObj(context.page) ? context.page : {};
  const props = isObj(e.properties) ? e.properties : {};
  let eventTime = num(e.event_time);
  if (eventTime === undefined && typeof e.timestamp === 'string' && !Number.isNaN(Date.parse(e.timestamp))) eventTime = Date.parse(e.timestamp) / 1000;
  return {
    destination: 'tiktok',
    event: name,
    params: scalarParams(props, ['contents']),
    trackingId: pixel ?? str(e.pixel_code),
    eventId: str(e.event_id),
    eventTime,
    timeUnit: 'seconds',
    ttp: str(user.ttp),
    sourceUrl: str(page.url),
    userData: user,
    request: raw,
  };
}

function tiktok(body: unknown, raw: ServerHit['request']): ParsedServerEvent[] {
  if (!isObj(body)) return [];
  if (Array.isArray(body.data)) {
    const pixel = str(body.event_source_id);
    return body.data.filter(isObj).map((e) => tiktokOne(e, pixel, raw)).filter((e): e is ParsedServerEvent => e !== null);
  }
  const one = tiktokOne(body, str(body.pixel_code), raw);
  return one ? [one] : [];
}

const SECRETS = ['api_secret', 'access_token', 'appsecret_proof'];

/** The request as stored in reports: credentials the backend sends along are masked. */
export function redactRequest(method: string, url: URL, body?: string): ServerHit['request'] {
  const u = new URL(url.toString());
  for (const k of SECRETS) if (u.searchParams.has(k)) u.searchParams.set(k, '***');
  let b = body;
  if (b) {
    const t = b.trim();
    if (t.startsWith('{')) {
      try {
        const o = JSON.parse(t) as Json;
        for (const k of SECRETS) if (k in o) o[k] = '***';
        b = JSON.stringify(o);
      } catch { /* keep */ }
    } else if (t.includes('=')) {
      const f = new URLSearchParams(t);
      for (const k of SECRETS) if (f.has(k)) f.set(k, '***');
      b = f.toString();
    }
  }
  return { method, url: u.pathname + u.search, body: b };
}

/** Decode one request sent to the sink. Unknown paths give no events. */
export function parseServerRequest(method: string, pathAndQuery: string, body?: string): ParsedServerEvent[] {
  let url: URL;
  try { url = new URL(pathAndQuery, 'http://sink.local'); } catch { return []; }
  const raw = redactRequest(method, url, body);
  const data = parseBody(body);
  if (/^(\/debug)?\/mp\/collect\/?$/.test(url.pathname)) return ga4(url, data, raw);
  const graph = /^\/v\d+(?:\.\d+)?\/(\d+)\/events\/?$/.exec(url.pathname);
  if (graph) return meta(graph[1], data, raw);
  if (/^\/open_api\/v1\.\d\/(pixel|event)\/(track|batch)\/?$/.test(url.pathname)) return tiktok(data, raw);
  return [];
}

/** What the vendor would answer, so the backend under test takes its normal success path. */
function reply(pathname: string, n: number): { status: number; body: string } {
  if (/\/mp\/collect/.test(pathname)) return { status: pathname.startsWith('/debug') ? 200 : 204, body: pathname.startsWith('/debug') ? '{"validationMessages":[]}' : '' };
  if (/\/events\/?$/.test(pathname)) return { status: 200, body: JSON.stringify({ events_received: n, messages: [], fbtrace_id: 'tagproof-sink' }) };
  if (/open_api/.test(pathname)) return { status: 200, body: JSON.stringify({ code: 0, message: 'OK', request_id: 'tagproof-sink' }) };
  return { status: 404, body: '{"error":"unknown endpoint"}' };
}

export interface ReceivedEvent extends ParsedServerEvent {
  receivedAt: number;
}

/** Where a scan gets the backend's server-side events from. */
export interface ServerEventSource {
  /** Shown in the report: where the backend sends its calls. */
  readonly url: string;
  /** Requests to paths that are no vendor API (a wrong base URL). */
  readonly unknown: { method: string; url: string; at: number }[];
  /** Everything received since the last call. */
  drain(): Promise<ReceivedEvent[]>;
}

/** Local HTTP endpoint collecting server-side events until the scan takes them. */
export class ServerSink implements ServerEventSource {
  private server?: Server;
  private pending: ReceivedEvent[] = [];
  /** Requests to paths the sink does not know, so a wrong base URL shows up in the report. */
  unknown: { method: string; url: string; at: number }[] = [];
  url = '';

  async start(port = 0, host = '127.0.0.1'): Promise<string> {
    this.server = createServer((req, res) => {
      const chunks: Buffer[] = [];
      req.on('data', (c: Buffer) => chunks.push(c));
      req.on('end', () => {
        const at = Date.now();
        const body = Buffer.concat(chunks).toString('utf8') || undefined;
        const events = parseServerRequest(req.method ?? 'GET', req.url ?? '/', body);
        const path = (req.url ?? '/').split('?')[0];
        if (events.length) this.pending.push(...events.map((e) => ({ ...e, receivedAt: at })));
        else if (!(req.method === 'GET' && path === '/')) this.unknown.push({ method: req.method ?? 'GET', url: path, at });
        const r = req.method === 'GET' && path === '/' ? { status: 200, body: '{"tagproof":"server sink"}' } : reply(path, events.length);
        res.writeHead(r.status, { 'content-type': 'application/json' }).end(r.body);
      });
    });
    await new Promise<void>((resolve, reject) => {
      this.server!.once('error', reject);
      this.server!.listen(port, host, () => resolve());
    });
    const addr = this.server.address();
    const actual = typeof addr === 'object' && addr ? addr.port : port;
    this.url = `http://${host}:${actual}`;
    return this.url;
  }

  /** Everything received since the last call. */
  async drain(): Promise<ReceivedEvent[]> {
    const out = this.pending;
    this.pending = [];
    return out;
  }

  async close(): Promise<void> {
    if (!this.server) return;
    await new Promise<void>((r) => this.server!.close(() => r()));
    this.server = undefined;
  }
}

/**
 * Events received by the TagProof service at /ingest/<token> and relayed to this scan
 * (`--server-relay`): the service keeps the raw calls, the CLI decodes them.
 */
export class RelaySource implements ServerEventSource {
  url: string;
  unknown: { method: string; url: string; at: number }[] = [];

  constructor(private relay: string) {
    this.url = relay;
  }

  async drain(): Promise<ReceivedEvent[]> {
    const res = await fetch(`${this.relay.replace(/\/$/, '')}/drain`);
    if (!res.ok) throw new Error(`server relay answered ${res.status}`);
    const data = (await res.json()) as { ingest?: string; requests?: { method: string; url: string; body?: string; at: number }[] };
    if (data.ingest) this.url = data.ingest;
    const out: ReceivedEvent[] = [];
    for (const r of data.requests ?? []) {
      const events = parseServerRequest(r.method, r.url, r.body);
      if (events.length) out.push(...events.map((e) => ({ ...e, receivedAt: r.at })));
      else this.unknown.push({ method: r.method, url: r.url.split('?')[0], at: r.at });
    }
    return out;
  }
}
