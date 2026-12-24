/** The side panel: what looks wrong, then everything that was sent. Built with DOM calls only, page data is never HTML. */
import { VENDOR_NAME } from '../vendors.js';
import { review, type LiveHit } from './checks.js';
import { chrome, keyOf, read, type TabState } from './store.js';

const tab = Number(new URLSearchParams(location.search).get('tab'));
const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T;

function el(tag: string, cls = '', ...kids: (Node | string)[]): HTMLElement {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...kids);
  return e;
}

const time = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const show = (v: unknown) => (typeof v === 'object' && v !== null ? JSON.stringify(v) : String(v));
const path = (page: string) => { try { const u = new URL(page); return u.pathname + u.search; } catch { return page; } };

function hitRow(h: LiveHit, bad: boolean): HTMLElement {
  const rows: [string, string][] = [];
  if (h.trackingId) rows.push(['account', h.trackingId]);
  if (h.consent) rows.push(['consent', `ads ${h.consent.ads}, analytics ${h.consent.analytics}`]);
  for (const [k, v] of Object.entries(h.params)) if (!k.startsWith('__')) rows.push([k, show(v)]);
  h.items?.forEach((item, i) => rows.push([`item ${i + 1}`, Object.entries(item).map(([k, v]) => `${k}: ${v}`).join(', ')]));
  const dl = el('dl');
  for (const [k, v] of rows) dl.append(el('dt', '', k), el('dd', '', v));
  const d = el('details', `hit ${h.destination}${bad ? ' bad' : ''}`) as HTMLDetailsElement;
  d.dataset.id = h.id;
  const s = el('summary', '', el('span', 'tool', VENDOR_NAME[h.destination]), el('span', 'event', h.event), el('time', '', time(h.at)));
  if (h.blocked) s.append(el('span', 'blocked', 'stopped by a blocker'));
  d.append(s, rows.length ? dl : el('p', 'muted', 'No parameters.'));
  return d;
}

function render(s: TabState | undefined): void {
  const site = !!s?.host;
  $('none').hidden = site;
  $('start').hidden = !site || !!s?.on;
  $('live').hidden = !s?.on;
  $('host').textContent = s?.host ?? '';
  if (!s?.on) return;
  const openIds = new Set([...document.querySelectorAll<HTMLElement>('details.hit[open]')].map((d) => d.dataset.id));
  const findings = review(s.hits);
  const bad = new Set(findings.flatMap((f) => f.hits));
  const errors = findings.filter((f) => f.severity === 'error').length;
  $('verdict').textContent = !s.hits.length ? 'Waiting for tracking requests' : findings.length ? `${findings.length} ${findings.length === 1 ? 'thing looks' : 'things look'} wrong` : 'Nothing looks wrong so far';
  $('verdict').className = !s.hits.length ? '' : errors ? 'bad' : findings.length ? 'warn' : 'good';
  const tools = [...new Set(s.hits.map((h) => VENDOR_NAME[h.destination]))];
  $('seen').textContent = s.hits.length ? `${s.hits.length} ${s.hits.length === 1 ? 'event' : 'events'} to ${tools.join(', ')}. Use the page as a visitor would: open a product, put it in the cart.`
    : 'Use the page as a visitor would. If nothing appears after accepting the cookie banner, this page has no GA4, Meta, TikTok or Google Ads tracking, or another extension stops it.';
  $('findings').replaceChildren(...findings.map((f) => el('li', f.severity, el('b', '', f.title), el('p', '', f.detail))));
  const nodes: HTMLElement[] = [];
  let last: string | undefined;
  for (const h of [...s.hits].reverse()) {
    const group = `${h.load}|${h.page}`;
    if (group !== last) nodes.push(el('h3', '', path(h.page)));
    last = group;
    const row = hitRow(h, bad.has(h.id)) as HTMLDetailsElement;
    row.open = openIds.has(h.id);
    nodes.push(row);
  }
  $('hits').replaceChildren(...nodes);
}

async function main(): Promise<void> {
  render(await read(tab));
  let due = false;
  chrome.storage.session.onChanged.addListener((c: Record<string, { newValue?: TabState }>) => {
    if (!(keyOf(tab) in c) || due) return;
    due = true;
    setTimeout(async () => { due = false; render(await read(tab)); }, 150);
  });

  const begin = () => chrome.runtime.sendMessage({ type: 'start', tab });
  $('go').addEventListener('click', async () => {
    const s = current ?? await read(tab);
    if (!s) return;
    const ok = await chrome.permissions.request({ origins: s.origins });
    $('refused').hidden = ok;
    if (ok) await begin();
  });
  $('reload').addEventListener('click', begin);
  $('clear').addEventListener('click', () => chrome.runtime.sendMessage({ type: 'clear', tab }));

  const server = $<HTMLInputElement>('server');
  server.value = (await chrome.storage.local.get('server')).server ?? '';
  const target = () => { try { const u = new URL(server.value.trim()); return /^https?:$/.test(u.protocol) ? u.origin + u.pathname.replace(/\/$/, '') : null; } catch { return null; } };
  const sync = async () => {
    const s = await read(tab);
    const t = target();
    $('open-audit').hidden = !t;
    $('server-bad').hidden = !server.value.trim() || !!t;
    $('command').textContent = `npx github:ChungKiet/tagproof audit ${s?.url ? new URL(s.url).host : 'shop.example.com'}`;
    $('by-hand').hidden = !!t;
  };
  server.addEventListener('input', async () => { await chrome.storage.local.set({ server: target() ? server.value.trim() : '' }); await sync(); });
  $('open-audit').addEventListener('click', async () => {
    const s = await read(tab);
    if (s && target()) await chrome.tabs.create({ url: `${target()}/audits?url=${encodeURIComponent(new URL(s.url).origin)}` });
  });
  $('copy').addEventListener('click', async () => { await navigator.clipboard.writeText($('command').textContent ?? ''); $('copy').textContent = 'Copied'; setTimeout(() => { $('copy').textContent = 'Copy'; }, 1500); });
  await sync();
}

/** Kept in memory so the permission request follows the click at once. */
let current: TabState | undefined;
void read(tab).then((s) => { current = s; });
chrome.storage.session.onChanged.addListener((c: Record<string, { newValue?: TabState }>) => { if (keyOf(tab) in c) current = c[keyOf(tab)].newValue; });
void main();
