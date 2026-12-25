// Control set: small order pages whose right answer was written down before TagProof ran on them.
// Same order everywhere: one mug at 24, shipping 5, the customer pays 29. Expected answers follow what the vendors
// document (GA4 `value` leaves out shipping and tax), not what TagProof does.
//
// answer.sent      what leaves the browser, as "tool event value id" (checked against an independent recorder too)
// answer.findings  the complete list of what should be reported, as "rule subject"
// answer.status    passed | failed | incomplete
// knownLimit       TagProof is known to get this one wrong; it is counted as wrong, but does not fail the run

const tools = `
  const say = (u, body) => body === undefined ? (new Image().src = u) : fetch(u, { method: 'POST', body, mode: 'no-cors', keepalive: true }).catch(() => {});
  const ga4url = (gcs = 'G111', host = 'https://www.google-analytics.com') => host + '/g/collect?v=2&tid=G-CONTROL01&cid=11.22&sid=33&dl=' + encodeURIComponent(location.href) + (gcs ? '&gcs=' + gcs : '');
  const line = (event, { value, id = 'A-1', shipping, tax, currency = 'EUR', items = 'pr1=idMUG~nmMug~pr24~qt1', text } = {}) => 'en=' + event
    + (currency ? '&cu=' + currency : '') + (value === undefined ? '' : '&' + (text ? 'ep' : 'epn') + '.value=' + encodeURIComponent(value))
    + (shipping === undefined ? '' : '&epn.shipping=' + shipping) + (tax === undefined ? '' : '&epn.tax=' + tax) + '&ep.transaction_id=' + id + '&' + items;
  const ga4 = (event, p, gcs) => say(ga4url(gcs), line(event, p));
  let n = 0;
  const meta = (event, { value, currency = 'EUR', id, extra = '' } = {}) => say('https://www.facebook.com/tr/?id=1234567890&ev=' + event + '&dl=' + encodeURIComponent(location.origin + '/') + '&ec=' + (++n) + '&ts=' + Date.now()
    + (value === undefined ? '' : '&cd[value]=' + value + '&cd[currency]=' + currency) + (id ? '&eid=' + id : '') + extra);
  const tiktok = (event, value, id, user = {}) => say('https://analytics.tiktok.com/api/v2/pixel', JSON.stringify({ event, event_id: id, context: { pixel: { code: 'CCONTROL' }, page: { url: location.origin + '/' }, user }, properties: { value, currency: 'EUR' } }));
  window.dataLayer = window.dataLayer || [];`;

const TOTALS = '<p>Goods <b id="goods">€24.00</b></p><p>Shipping €5.00</p><p>Paid <b id="paid">€29.00</b></p>';
/** The home page has the order button; the thank-you page runs `js`. */
const order = (js, { totals = TOTALS, home = '<a id="buy" href="/thanks">Place order</a>', homeJs = '' } = {}) => ({
  '/': `<h1>Shop</h1>${home}<script>${tools}\n${homeJs}</script>`,
  '/thanks': `<h1>Thank you</h1>${totals}<script>${tools}\n${js}</script>`,
});

const OPEN = { goto: '/' };
const BUY = { click: '#buy', expect: ['ga4.purchase'] };
const RELOAD = { reload: true, expect_none: ['ga4.purchase'] };
const GA4 = { id: 'ga4.purchase', destination: 'ga4', event: 'purchase', unique_by: 'transaction_id', params: { transaction_id: { type: 'string', required: true }, value: { type: 'number', required: true }, currency: { type: 'string', required: true } } };
const META = { id: 'meta.Purchase', destination: 'meta', event: 'Purchase', require_event_id: true, params: { value: { type: 'number', required: true }, currency: { type: 'string', required: true } } };
const TIKTOK = { id: 'tiktok.CompletePayment', destination: 'tiktok', event: 'CompletePayment', require_event_id: true };
const DL = { id: 'datalayer.purchase', destination: 'datalayer', event: 'purchase' };
const agree = [{ events: ['ga4.purchase', 'meta.Purchase'], fields: ['currency'] }];
const consent = { required: true };
const BANNER = '<button id="yes">Accept</button><button id="no">Reject</button><a id="buy" href="/thanks">Place order</a>';

export const cases = [
  // ---- How much is an order worth in GA4
  { id: 'value-goods', group: 'Order value', about: 'value 24, shipping 5: what Google asks for',
    pages: order(`ga4('purchase', { value: 24, shipping: 5 })`), events: [GA4],
    steps: [OPEN, { ...BUY, expect_value: { selector: '#goods', events: ['ga4.purchase'] } }],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'value-with-shipping', group: 'Order value', about: 'value 29 = goods + shipping, and nobody said what the page shows',
    pages: order(`ga4('purchase', { value: 29, shipping: 5 })`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 29 A-1'], findings: ['value_with_shipping ga4.purchase'], status: 'passed' } },
  { id: 'value-not-the-page', group: 'Order value', about: 'value 29, the page shows 24 of goods',
    pages: order(`ga4('purchase', { value: 29, shipping: 5 })`), events: [GA4],
    steps: [OPEN, { ...BUY, expect_value: { selector: '#goods', events: ['ga4.purchase'] } }],
    answer: { sent: ['ga4 purchase 29 A-1'], findings: ['value_mismatch ga4.purchase'], status: 'failed' } },
  { id: 'value-discount-quantity', group: 'Order value', about: '3 mugs at 10, 2 off each: 3 x 8 = 24; tax 2.40 and shipping 5 left out',
    pages: order(`ga4('purchase', { value: 24, shipping: 5, tax: 2.4, items: 'pr1=idMUG~nmMug~pr8~qt3~ds2' })`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'value-with-tax', group: 'Order value', about: 'value 26.40 = goods 24 + tax 2.40',
    pages: order(`ga4('purchase', { value: 26.4, tax: 2.4 })`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 26.4 A-1'], findings: ['value_with_shipping ga4.purchase'], status: 'passed' } },
  { id: 'value-as-text', group: 'Order value', about: 'value sent as the text "24,00"',
    pages: order(`ga4('purchase', { value: '24,00', text: true })`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 24,00 A-1'], findings: ['wrong_type ga4.purchase'], status: 'failed' } },

  // ---- One order, sent more than once
  { id: 'repeat-four', group: 'Repeated orders', about: 'the same order id four times on one page',
    pages: order(`for (let i = 0; i < 4; i++) ga4('purchase', { value: 24 })`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: Array(4).fill('ga4 purchase 24 A-1'), findings: ['duplicate_event ga4.purchase', 'duplicate_transaction ga4.purchase'], status: 'failed', never: /4x|four times the revenue|counted 4|revenue is (counted|multiplied)/i } },
  { id: 'repeat-reload', group: 'Repeated orders', about: 'sent again when the thank-you page is reloaded',
    pages: order(`ga4('purchase', { value: 24 })`), events: [GA4], steps: [OPEN, BUY, RELOAD],
    answer: { sent: Array(2).fill('ga4 purchase 24 A-1'), findings: ['unexpected_event ga4.purchase', 'duplicate_transaction ga4.purchase'], status: 'failed' } },
  { id: 'repeat-guarded', group: 'Repeated orders', about: 'the page remembers that it sent the order; a reload sends nothing',
    pages: order(`if (!sessionStorage.sent) { sessionStorage.sent = 1; ga4('purchase', { value: 24 }); }`), events: [GA4], steps: [OPEN, BUY, RELOAD],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'batch-two-events', group: 'Repeated orders', about: 'one request carries page_view and purchase: two events, no repeat',
    pages: order(`say(ga4url(), 'en=page_view\\r\\n' + line('purchase', { value: 24 }))`), events: [GA4, { id: 'ga4.page_view', destination: 'ga4', event: 'page_view' }], steps: [OPEN, BUY],
    answer: { sent: ['ga4 page_view', 'ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'batch-hides-repeat', group: 'Repeated orders', about: 'one request carries the same purchase twice',
    pages: order(`say(ga4url(), line('purchase', { value: 24 }) + '\\r\\n' + line('purchase', { value: 24 }))`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: Array(2).fill('ga4 purchase 24 A-1'), findings: ['duplicate_event ga4.purchase', 'duplicate_transaction ga4.purchase'], status: 'failed' } },

  // ---- Is the event there at all
  { id: 'missing', group: 'Missing or late', about: 'the thank-you page sends nothing',
    pages: order(''), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: [], findings: ['missing_event ga4.purchase', 'never_observed ga4.purchase'], status: 'failed' } },
  { id: 'late-half-second', group: 'Missing or late', about: 'sent half a second after the page',
    pages: order(`setTimeout(() => ga4('purchase', { value: 24 }), 500)`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'late-three-seconds', group: 'Missing or late', about: 'sent three seconds after the page, as a slow tag manager does',
    pages: order(`setTimeout(() => ga4('purchase', { value: 24 }), 3000)`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'late-repeat', group: 'Missing or late', about: 'sent at once, and a second time three seconds later on the last page',
    pages: order(`ga4('purchase', { value: 24 }); setTimeout(() => ga4('purchase', { value: 24 }), 3000)`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: Array(2).fill('ga4 purchase 24 A-1'), findings: ['duplicate_event ga4.purchase', 'duplicate_transaction ga4.purchase'], status: 'failed' } },
  { id: 'late-reload', group: 'Missing or late', about: 'a reload sends the order again, but only after three seconds',
    pages: order(`setTimeout(() => ga4('purchase', { value: 24 }), sessionStorage.sent ? 3000 : 0); sessionStorage.sent = 1`), events: [GA4], steps: [OPEN, BUY, RELOAD],
    answer: { sent: Array(2).fill('ga4 purchase 24 A-1'), findings: ['unexpected_event ga4.purchase', 'duplicate_transaction ga4.purchase'], status: 'failed' } },
  { id: 'late-other-event', group: 'Missing or late', about: 'one order, and three seconds later a scroll event: nothing wrong',
    pages: order(`ga4('purchase', { value: 24 }); setTimeout(() => say(ga4url(), 'en=scroll'), 3000)`), events: [GA4, { id: 'ga4.scroll', destination: 'ga4', event: 'scroll' }], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 24 A-1', 'ga4 scroll'], findings: [], status: 'passed' } },
  { id: 'late-repeat-nine', group: 'Missing or late', about: 'sent again nine seconds later',
    pages: order(`ga4('purchase', { value: 24 }); setTimeout(() => ga4('purchase', { value: 24 }), 9000)`), events: [GA4], steps: [OPEN, BUY], recordMs: 10_000,
    answer: { sent: Array(2).fill('ga4 purchase 24 A-1'), findings: ['duplicate_event ga4.purchase', 'duplicate_transaction ga4.purchase'], status: 'failed' },
    knownLimit: 'a page with an order is watched for five more seconds (late_events_ms), not longer' },
  { id: 'own-domain', group: 'Missing or late', about: 'GA4 through the shop\'s own address (server-side tagging)',
    pages: order(`say(ga4url('G111', location.origin + '/metrics'), line('purchase', { value: 24 }))`), events: [GA4], steps: [OPEN, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },

  // ---- Not checked is not passed
  { id: 'button-gone', group: 'Not checked', about: 'the order button is gone, so nobody knows whether the purchase is sent',
    pages: order(`ga4('purchase', { value: 24 })`, { home: '<p>Sold out</p>' }), events: [GA4], steps: [OPEN, BUY, RELOAD],
    answer: { sent: [], findings: ['step_failed'], status: 'incomplete' } },
  { id: 'turned-away', group: 'Not checked', about: 'the site answers 403 to the visit',
    pages: { '/': { status: 403, body: '<h1>Access denied</h1>' } }, events: [GA4], steps: [OPEN, BUY],
    answer: { sent: [], findings: ['step_failed'], status: 'incomplete' } },

  // ---- Cookie choice
  { id: 'consent-too-early', group: 'Cookie choice', about: 'Meta runs before the visitor answers',
    pages: order('', { home: BANNER, homeJs: `meta('PageView')` }), events: [{ id: 'meta.PageView', destination: 'meta', event: 'PageView' }], consent,
    steps: [OPEN, { click: '#yes', consent: 'granted' }],
    answer: { sent: ['meta PageView'], findings: ['consent_violation meta'], status: 'failed' } },
  { id: 'consent-ignored', group: 'Cookie choice', about: 'Meta sends the purchase although the visitor refused',
    pages: order(`meta('Purchase', { value: 29, id: 'e1' })`, { home: BANNER }), events: [META], consent,
    steps: [OPEN, { click: '#no', consent: 'denied' }, { click: '#buy' }],
    answer: { sent: ['meta Purchase 29 e1'], findings: ['consent_violation meta'], status: 'failed' } },
  { id: 'consent-respected', group: 'Cookie choice', about: 'Meta only after yes, GA4 says the choice was yes',
    pages: order(`ga4('purchase', { value: 24 }); meta('Purchase', { value: 29, id: 'e1' })`, { home: BANNER }), events: [GA4, META], consent,
    steps: [OPEN, { click: '#yes', consent: 'granted' }, { click: '#buy', expect: ['ga4.purchase', 'meta.Purchase'] }],
    answer: { sent: ['ga4 purchase 24 A-1', 'meta Purchase 29 e1'], findings: [], status: 'passed' } },
  { id: 'consent-cookieless', group: 'Cookie choice', about: 'refused; GA4 sends the allowed signal without cookies (G100)',
    pages: order(`ga4('purchase', { value: 24 }, 'G100')`, { home: BANNER }), events: [GA4], consent,
    steps: [OPEN, { click: '#no', consent: 'denied' }, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: [], status: 'passed' } },
  { id: 'consent-no-signal', group: 'Cookie choice', about: 'refused; GA4 sends without saying so',
    pages: order(`ga4('purchase', { value: 24 }, '')`, { home: BANNER }), events: [GA4], consent,
    steps: [OPEN, { click: '#no', consent: 'denied' }, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: ['consent_violation ga4'], status: 'failed' } },
  { id: 'consent-not-passed-on', group: 'Cookie choice', about: 'accepted, but GA4 still says refused',
    pages: order(`ga4('purchase', { value: 24 }, 'G100')`, { home: BANNER }), events: [GA4], consent,
    steps: [OPEN, { click: '#yes', consent: 'granted' }, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: ['consent_not_updated ga4'], status: 'passed' } },

  // ---- Personal data
  { id: 'email-in-address', group: 'Personal data', about: 'the typed email is in the page address that GA4 receives',
    pages: { ...order(`ga4('purchase', { value: 24 })`), '/': '<input id="mail"><button id="buy" onclick="location=\'/thanks?mail=\'+encodeURIComponent(document.getElementById(\'mail\').value)">Place order</button>' }, events: [GA4],
    steps: [OPEN, { fill: { selector: '#mail', value: 'control.buyer@example.com' } }, BUY],
    answer: { sent: ['ga4 purchase 24 A-1'], findings: ['pii_leak ga4'], status: 'failed' } },
  { id: 'email-hashed', group: 'Personal data', about: 'Meta gets the SHA-256 of the email, as it asks for',
    pages: order(`meta('Purchase', { value: 29, id: 'e1', extra: '&ud[em]=5d41402abc4b2a76b9719d911017c5925d41402abc4b2a76b9719d911017c592' })`), events: [META],
    steps: [OPEN, { click: '#buy', expect: ['meta.Purchase'] }],
    answer: { sent: ['meta Purchase 29 e1'], findings: [], status: 'passed' } },
  { id: 'email-raw-tiktok', group: 'Personal data', about: 'TikTok gets the email itself',
    pages: order(`tiktok('CompletePayment', 29, 'e1', { email: 'control.buyer@example.com' })`), events: [TIKTOK],
    steps: [OPEN, { click: '#buy', expect: ['tiktok.CompletePayment'] }],
    answer: { sent: ['tiktok CompletePayment 29 e1'], findings: ['pii_leak tiktok'], status: 'failed' } },

  // ---- Two tools, one order
  { id: 'tools-agree', group: 'Tools compared', about: 'GA4 gets the goods, Meta the order total: different by definition, both right',
    pages: order(`ga4('purchase', { value: 24, shipping: 5 }); meta('Purchase', { value: 29, id: 'e1' })`), events: [GA4, META], consistency: agree,
    steps: [OPEN, { click: '#buy', expect: ['ga4.purchase', 'meta.Purchase'], expect_value: [{ selector: '#goods', events: ['ga4.purchase'] }, { selector: '#paid', events: ['meta.Purchase'] }] }],
    answer: { sent: ['ga4 purchase 24 A-1', 'meta Purchase 29 e1'], findings: [], status: 'passed' } },
  { id: 'tools-currency', group: 'Tools compared', about: 'GA4 says EUR, Meta says USD',
    pages: order(`ga4('purchase', { value: 24 }); meta('Purchase', { value: 29, id: 'e1', currency: 'USD' })`), events: [GA4, META], consistency: agree,
    steps: [OPEN, { click: '#buy', expect: ['ga4.purchase', 'meta.Purchase'] }],
    answer: { sent: ['ga4 purchase 24 A-1', 'meta Purchase 29 e1'], findings: ['cross_tool_mismatch'], status: 'failed' } },
  { id: 'meta-no-id', group: 'Tools compared', about: 'Meta Purchase without an event id',
    pages: order(`meta('Purchase', { value: 29 })`), events: [META], steps: [OPEN, { click: '#buy', expect: ['meta.Purchase'] }],
    answer: { sent: ['meta Purchase 29'], findings: ['missing_event_id meta.Purchase'], status: 'passed' } },

  // ---- dataLayer
  { id: 'datalayer-shared', group: 'dataLayer', about: 'two pushes share one object that is changed afterwards; the purchase keeps what it had',
    pages: order(`const shared = { value: 24, items: [{ item_id: 'MUG' }] };
      dataLayer.push({ event: 'purchase', ecommerce: shared, again: shared }); shared.value = 999; shared.items.length = 0;`), events: [DL],
    steps: [OPEN, { click: '#buy', expect: ['datalayer.purchase'] }],
    answer: { sent: ['datalayer purchase 24 items=1 again=24/1'], findings: [], status: 'passed' } },
  { id: 'datalayer-loop', group: 'dataLayer', about: 'a push that contains itself must not stop the page',
    pages: order(`const loop = { value: 24, items: [{ item_id: 'MUG' }] }; loop.self = loop;
      dataLayer.push({ event: 'purchase', ecommerce: loop, again: { value: 24, items: [1] } });`), events: [DL],
    steps: [OPEN, { click: '#buy', expect: ['datalayer.purchase'] }],
    answer: { sent: ['datalayer purchase 24 items=1 again=24/1'], findings: [], status: 'passed' } },
];
