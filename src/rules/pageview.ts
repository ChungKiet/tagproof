import type { Hit } from '../types.js';

/** Shopify runs customer event pixels in a hidden frame; its address says nothing about the page the visitor sees. */
const SHOPIFY_SANDBOX = /\/web-pixels@[^/]+\/.*\/sandbox\//;

/** Commands to the Google tag and GTM's own events: machinery every Google tag has, not events the site chose to send. */
export const isGoogleInternal = (h: Pick<Hit, 'destination' | 'event'>) => h.destination === 'datalayer' && /^(gtag|gtm)\./.test(h.event);

/**
 * Why GA4 got a second page_view, when the requests show it: one was sent by the Google tag as it started, the
 * other by the site. Empty when anything else could explain it, such as a page view after a history change.
 * `visit` holds everything recorded in the same step. Without its dataLayer pushes a history change cannot be
 * ruled out, so then only the sandbox address counts as proof.
 */
export function doublePageViewCause(pageViews: Hit[], visit: Hit[] = []): string {
  const auto = pageViews.filter((h) => h.explicit === false);
  const own = pageViews.filter((h) => h.explicit === true);
  if (auto.length !== 1 || !own.length || own.some((h) => h.trackingId !== auto[0].trackingId)) return '';
  const pushes = visit.filter((h) => h.destination === 'datalayer');
  if (pushes.some((h) => h.event.startsWith('gtm.historyChange'))) return '';

  const sandbox = SHOPIFY_SANDBOX.test(String(auto[0].params.page_location ?? ''));
  if (!pushes.length && !sandbox) return '';
  const turnedOff = pushes.some((h) => {
    const args = h.event === 'gtag.config' ? h.params.args : undefined;
    const settings = Array.isArray(args) && args[0] === auto[0].trackingId ? (args[1] as Record<string, unknown> | undefined) : undefined;
    return settings?.send_page_view === false;
  });
  return ' The Google tag sends one by itself when it starts, and the site sends its own as well.'
    + (sandbox ? ' The automatic one comes from a Shopify custom pixel (Settings → Customer events) and carries the address of its sandbox instead of the page.' : '')
    + (turnedOff
      ? ' The code does set send_page_view to false, but only in "config", and this tag did not follow it. Add gtag(\'set\', { send_page_view: false }) above gtag(\'js\', …).'
      : ' Keep one: set send_page_view to false for the Google tag, or remove the page_view the site sends.');
}
