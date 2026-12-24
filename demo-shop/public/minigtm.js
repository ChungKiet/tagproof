// A small Google Tag Manager runtime for the demo shop's "GTM mode".
// It executes a container export (window.__DEMO_GTM__) the way gtm.js does, so TagProof can scan a site whose
// tracking comes from a container and explain missing hits from that container:
//   - dataLayer queue with GTM's data model merge (dot keys expand, objects merge, arrays merge by index)
//   - built-in events gtm.init_consent, gtm.init, gtm.js, gtm.dom, gtm.load, and custom events
//   - triggers with filters and exceptions, built-in triggers, tag firing options, pause, consent checks
//   - Consent Mode from gtag('consent', 'default' | 'update', ...): an update wins over a default
//   - tag types: Google tag, GA4 event, Google Ads conversion, Conversion Linker, Custom HTML, Meta Pixel template
// Vendor libraries are shims (fbq, ttq, gtag 'event') that send through tracking.js in the real wire formats.
// It is a demo runtime, not a copy of gtm.js: no auto-event listeners, no custom template sandbox.
(function () {
  const container = window.__DEMO_GTM__;
  if (!container) return;
  const cv = container.containerVersion;
  const tags = cv.tag || [];
  const triggers = new Map((cv.trigger || []).map((t) => [t.triggerId, t]));
  const variables = new Map((cv.variable || []).map((v) => [v.name, v]));
  const BUILTIN = { 2147479553: 'gtm.js', 2147479572: 'gtm.init_consent', 2147479573: 'gtm.init' };
  const EVENT_OF_TYPE = { PAGEVIEW: 'gtm.js', DOM_READY: 'gtm.dom', WINDOW_LOADED: 'gtm.load', CONSENT_INIT: 'gtm.init_consent', INIT: 'gtm.init' };
  const log = (...a) => console.debug('[minigtm]', ...a);

  // ---------- data model ----------
  let model = {};
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  function expand(obj) {
    const out = {};
    for (const [k, v] of Object.entries(obj)) {
      const parts = k.split('.');
      let cur = out;
      parts.slice(0, -1).forEach((p) => { cur = isObj(cur[p]) ? cur[p] : (cur[p] = {}); });
      cur[parts[parts.length - 1]] = isObj(v) ? expand(v) : v;
    }
    return out;
  }
  function merge(into, from) {
    if (Array.isArray(from)) {
      const base = Array.isArray(into) ? into : [];
      from.forEach((v, i) => { base[i] = (isObj(v) || Array.isArray(v)) ? merge(base[i], v) : v; });
      return base;
    }
    if (isObj(from)) {
      const base = isObj(into) ? into : {};
      for (const [k, v] of Object.entries(from)) base[k] = (isObj(v) || Array.isArray(v)) ? merge(base[k], v) : v;
      return base;
    }
    return from;
  }
  const getPath = (path) => path.split('.').reduce((cur, p) => (cur == null ? undefined : cur[p]), model);

  // ---------- consent ----------
  const defaults = {};
  const updates = {};
  const consentOf = (type) => updates[type] || defaults[type];
  window.track.gcs = () => {
    if (!consentOf('ad_storage') && !consentOf('analytics_storage')) return undefined;
    return 'G1' + (consentOf('ad_storage') === 'denied' ? '0' : '1') + (consentOf('analytics_storage') === 'denied' ? '0' : '1');
  };

  // ---------- variables ----------
  const param = (list, key) => (list || []).find((p) => p.key === key);
  const value = (list, key) => param(list, key)?.value;
  let current = { event: undefined };
  const BUILTIN_VARS = {
    'Page URL': () => location.href,
    'Page Path': () => location.pathname,
    'Page Hostname': () => location.hostname,
    Referrer: () => document.referrer,
    Event: () => current.event,
    _event: () => current.event,
  };
  function variable(name, depth = 0) {
    if (depth > 10) return undefined;
    if (BUILTIN_VARS[name]) return BUILTIN_VARS[name]();
    const v = variables.get(name);
    if (!v) return undefined; // a typo in a variable name resolves to undefined, as in GTM
    const p = v.parameter;
    if (v.type === 'c') return text(value(p, 'value') ?? '', depth + 1);
    if (v.type === 'v') return getPath(value(p, 'name') ?? '');
    if (v.type === 'jsm') {
      try { return (0, eval)('(' + code(value(p, 'javascript') ?? '', depth + 1) + ')')(); } catch (e) { log('variable failed', name, e); return undefined; }
    }
    return undefined;
  }
  const REF = /\{\{([^{}]+)\}\}/g;
  // A value in a field: a lone {{ref}} keeps its type, anything else becomes text.
  function text(s, depth = 0) {
    const lone = /^\{\{([^{}]+)\}\}$/.exec(s);
    if (lone) return variable(lone[1], depth);
    return s.replace(REF, (_, n) => { const v = variable(n, depth); return v === undefined ? 'undefined' : String(v); });
  }
  // A {{ref}} inside code becomes a JavaScript literal of its value.
  const literal = (v) => (v === undefined ? 'undefined' : JSON.stringify(v));
  const code = (s, depth = 0) => s.replace(REF, (_, n) => literal(variable(n, depth)));

  // ---------- triggers ----------
  const OPS = {
    EQUALS: (a, b) => a === b,
    CONTAINS: (a, b) => a.includes(b),
    STARTS_WITH: (a, b) => a.startsWith(b),
    ENDS_WITH: (a, b) => a.endsWith(b),
    MATCH_REGEX: (a, b) => new RegExp(b).test(a),
    MATCH_REGEX_IGNORE_CASE: (a, b) => new RegExp(b, 'i').test(a),
    LESS: (a, b) => Number(a) < Number(b),
    LESS_OR_EQUALS: (a, b) => Number(a) <= Number(b),
    GREATER: (a, b) => Number(a) > Number(b),
    GREATER_OR_EQUALS: (a, b) => Number(a) >= Number(b),
  };
  function condition(c) {
    const op = OPS[c.type];
    if (!op) return false;
    const ic = value(c.parameter, 'ignore_case') === 'true';
    let a = String(text(value(c.parameter, 'arg0') ?? '') ?? '');
    let b = String(value(c.parameter, 'arg1') ?? '');
    if (ic) { a = a.toLowerCase(); b = b.toLowerCase(); }
    const r = op(a, b);
    return value(c.parameter, 'negate') === 'true' ? !r : r;
  }
  function matches(id, event) {
    if (BUILTIN[id]) return BUILTIN[id] === event;
    const t = triggers.get(id);
    if (!t) return false;
    if (t.type === 'CUSTOM_EVENT') {
      if (!(t.customEventFilter || []).every(condition)) return false;
    } else if (EVENT_OF_TYPE[t.type] !== event) {
      return false;
    }
    return (t.filter || []).every(condition);
  }

  // ---------- vendor shims ----------
  window.fbq = window.fbq || function (cmd, ev, data, opts) {
    if (cmd === 'track' || cmd === 'trackCustom') window.track.meta(ev, data || {}, opts && opts.eventID);
  };
  window.ttq = window.ttq || {
    load() {},
    page() {},
    track(ev, props, opts) { window.track.tiktok(ev, props || {}, opts && opts.event_id, {}); },
  };
  window.gtag = window.gtag || function () { window.dataLayer.push(arguments); };

  function ga4Event(name, params, tid) {
    const { items, ...rest } = params || {};
    window.track.ga4(name, rest, Array.isArray(items) ? items : [], { tid });
  }

  // ---------- tags ----------
  const runHtml = (html) => {
    // Custom HTML runs in the page, like GTM's injected <script>. document.write is not supported there.
    if (/document\.write/.test(html)) { log('skipped: document.write is not supported'); return; }
    for (const m of html.matchAll(/<script[^>]*>([\s\S]*?)<\/script>/gi)) {
      const s = document.createElement('script');
      s.text = m[1];
      document.head.appendChild(s);
      s.remove();
    }
  };
  const EXEC = {
    googtag(p) { window.track.ga4('page_view', {}, [], { tid: text(value(p, 'tagId') ?? '') }); },
    gaawe(p) {
      const params = {};
      if (value(p, 'sendEcommerceData') === 'true') {
        const e = getPath('ecommerce');
        if (isObj(e)) Object.assign(params, e);
      }
      for (const row of param(p, 'eventParameters')?.list || []) {
        const name = value(row.map, 'name');
        const v = text(value(row.map, 'value') ?? '');
        if (name && v !== undefined) params[name] = v;
      }
      ga4Event(text(value(p, 'eventName') ?? ''), params, text(value(p, 'measurementIdOverride') ?? ''));
    },
    awct(p) {
      const data = { value: text(value(p, 'conversionValue') ?? ''), currency: text(value(p, 'currencyCode') ?? '') };
      const oid = value(p, 'orderId');
      if (oid) data.transaction_id = text(oid);
      window.track.gads(text(value(p, 'conversionLabel') ?? ''), data);
    },
    gclidw() {},
    html(p) { runHtml(code(value(p, 'html') ?? '')); },
  };
  function execute(tag) {
    const p = tag.parameter;
    if (EXEC[tag.type]) return EXEC[tag.type](p);
    if (/^cvt_/.test(tag.type) && value(p, 'pixelId')) { // Meta Pixel community template
      window.fbq('init', text(value(p, 'pixelId')));
      return window.fbq('track', value(p, 'standardEventName') || value(p, 'customEventName') || 'PageView');
    }
    log('tag type not supported by the demo runtime:', tag.type, tag.name);
  }

  let firedOnPage = new Set();
  function consentOk(tag) {
    const s = tag.consentSettings;
    if (!s || s.consentStatus !== 'NEEDED') return true;
    return (s.consentType?.list || []).every((x) => consentOf(x.value) !== 'denied');
  }
  function fire(event) {
    current = { event };
    for (const tag of tags) {
      if (tag.paused) continue;
      if (!(tag.firingTriggerId || []).some((id) => matches(id, event))) continue;
      if ((tag.blockingTriggerId || []).some((id) => matches(id, event))) continue;
      if (tag.tagFiringOption === 'ONCE_PER_LOAD' && firedOnPage.has(tag.tagId)) continue;
      if (!consentOk(tag)) { log('blocked by consent:', tag.name, 'on', event); continue; }
      firedOnPage.add(tag.tagId);
      log('fire', tag.name, 'on', event);
      try { execute(tag); } catch (e) { log('tag failed', tag.name, e); }
    }
  }

  // ---------- the dataLayer queue ----------
  const queue = [];
  let busy = false;
  function process(entry) {
    if (Object.prototype.toString.call(entry) === '[object Arguments]') {
      const [command, a, b] = Array.from(entry);
      if (command === 'consent' && (a === 'default' || a === 'update') && isObj(b)) {
        const into = a === 'default' ? defaults : updates;
        for (const [k, v] of Object.entries(b)) if (v === 'granted' || v === 'denied') into[k] = v;
      } else if (command === 'event' && typeof a === 'string') {
        ga4Event(a, b);
      }
      return;
    }
    if (!isObj(entry)) return;
    model = merge(model, expand(entry));
    if (typeof entry.event === 'string') fire(entry.event);
  }
  function drain() {
    if (busy) return; // pushes made by tags wait until the current message is done, as in GTM
    busy = true;
    try { while (queue.length) process(queue.shift()); } finally { busy = false; }
  }

  const dl = (window.dataLayer = window.dataLayer || []);
  const original = dl.push;
  dl.push = function (...args) {
    const r = original.apply(this, args);
    queue.push(...args);
    drain();
    return r;
  };
  queue.push(...dl); // what the page pushed before the container loaded, in order
  drain();
  dl.push({ event: 'gtm.init_consent' });
  dl.push({ event: 'gtm.init' });
  dl.push({ 'gtm.start': Date.now(), event: 'gtm.js' });
  document.addEventListener('DOMContentLoaded', () => dl.push({ event: 'gtm.dom' }));
  window.addEventListener('load', () => dl.push({ event: 'gtm.load' }));
  log('container', cv.container?.publicId, 'version', cv.containerVersionId, 'loaded');
})();
