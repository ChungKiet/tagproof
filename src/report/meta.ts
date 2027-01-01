import type {Hit, RunResult, ServerHit} from '../types.js';

type Purchase = Pick<Hit | ServerHit, 'trackingId' | 'eventId' | 'event' | 'destination' | 'params'>;
export interface MetaProof {
  browser: number; server: number; paired: number; repeated: number;
  missingId: number; unmatched: number; different: number; unknown: number;
}

const usableId = (id?: string) => !!id?.trim() && !/^(?:\[redacted\]|<redacted>|redacted|\*+|null|undefined)$/i.test(id.trim());

// Count each pixel + event ID once within a single run. A repeated key cannot
// justify a one-to-one match. Do not copy raw IDs, URLs or customer data into the summary.
export function metaPurchases(hits: Purchase[], serverHits?: Purchase[]): MetaProof | undefined {
  if (!serverHits) return;
  const groups = new Map<string, {browser: Purchase[]; server: Purchase[]}>();
  const proof: MetaProof = {browser:0, server:0, paired:0, repeated:0, missingId:0, unmatched:0, different:0, unknown:0};
  for (const side of ['browser','server'] as const) {
    for (const h of side === 'browser' ? hits : serverHits) {
      if (h.destination !== 'meta' || h.event !== 'Purchase') continue;
      proof[side]++;
      if (!usableId(h.trackingId) || !usableId(h.eventId)) { proof.missingId++; continue; }
      const key = JSON.stringify([h.trackingId,h.eventId]);
      const pair = groups.get(key) ?? {browser:[],server:[]};
      pair[side].push(h);
      groups.set(key,pair);
    }
  }
  if (!proof.browser && !proof.server) return;
  for (const {browser,server} of groups.values()) {
    if (browser.length > 1 || server.length > 1) { proof.repeated++; continue; }
    if (!browser.length || !server.length) { proof.unmatched++; continue; }
    proof.paired++;
    const fields = [browser[0],server[0]].map(({params}) => {
      const raw = params.value;
      const value = typeof raw === 'number' || (typeof raw === 'string' && /^-?\d+(\.\d+)?$/.test(raw.trim())) ? Number(raw) : NaN;
      const code = String(params.currency ?? '').trim().toUpperCase();
      return {value,code};
    });
    const [a,b]=fields;
    const values = Number.isFinite(a.value) && Number.isFinite(b.value);
    const codes = /^[A-Z]{3}$/.test(a.code) && /^[A-Z]{3}$/.test(b.code);
    if ((values && a.value !== b.value) || (codes && a.code !== b.code)) proof.different++;
    else if (!values || !codes) proof.unknown++;
  }
  return proof;
}

export function metaEvidence(run: RunResult): string {
  const p=metaPurchases(run.hits,run.serverHits);
  if (!p) return '';
  return `<section class="card"><h3>Meta Purchase · Pixel and Conversions API</h3>
    <p>Browser attempts <b>${p.browser}</b> · Server attempts <b>${p.server}</b> · One-to-one ID pairs <b>${p.paired}</b></p>
    <p>${p.missingId} attempts missing a pixel or event ID · ${p.unmatched} unpaired IDs · ${p.repeated} repeated IDs</p>
    <p>Of the ID pairs, ${p.different} differ in value or currency and ${p.unknown} have incomplete amounts.</p>
    <p class="muted">Captured test traffic only. Confirm delivery and deduplication in Meta Events Manager.</p></section>`;
}
