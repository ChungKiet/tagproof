/**
 * Cookie banner detection: known consent platforms by their markup, then any banner by what its buttons say.
 */
import { pause } from '../browser.js';
import type { Frame, Page } from 'playwright';
import { findClickable, type Clickable, type FindQuery } from './dom.js';

interface Cmp { name: string; accept: string[]; reject: string[] }

/** The banner's own buttons; one that is loaded but hidden for this visitor does not count. */
const CMPS: Cmp[] = [
  { name: 'OneTrust', accept: ['#onetrust-accept-btn-handler'], reject: ['#onetrust-reject-all-handler', '.ot-bnr-save-handler'] },
  { name: 'Cookiebot', accept: ['#CybotCookiebotDialogBodyLevelButtonLevelOptinAllowAll', '#CybotCookiebotDialogBodyButtonAccept'], reject: ['#CybotCookiebotDialogBodyButtonDecline', '#CybotCookiebotDialogBodyLevelButtonLevelOptinDeclineAll'] },
  { name: 'CookieYes', accept: ['.cky-btn-accept'], reject: ['.cky-btn-reject'] },
  { name: 'Didomi', accept: ['#didomi-notice-agree-button'], reject: ['#didomi-notice-disagree-button', '.didomi-continue-without-agreeing'] },
  { name: 'Usercentrics', accept: ['[data-testid="uc-accept-all-button"]', '#uc-main-dialog #accept', 'button.uc-accept-button'], reject: ['[data-testid="uc-deny-all-button"]', '#uc-main-dialog #deny', 'button.uc-deny-button'] },
  { name: 'Complianz', accept: ['.cmplz-cookiebanner .cmplz-accept'], reject: ['.cmplz-cookiebanner .cmplz-deny'] },
  { name: 'Osano', accept: ['.osano-cm-accept-all', '.osano-cm-accept'], reject: ['.osano-cm-denyAll', '.osano-cm-deny'] },
  { name: 'iubenda', accept: ['.iubenda-cs-accept-btn'], reject: ['.iubenda-cs-reject-btn'] },
  { name: 'Shopify privacy banner', accept: ['#shopify-pc__banner__btn-accept'], reject: ['#shopify-pc__banner__btn-decline'] },
  { name: 'TrustArc', accept: ['#truste-consent-button'], reject: ['#truste-consent-required'] },
  { name: 'Quantcast / InMobi', accept: ['.qc-cmp2-summary-buttons button[mode="primary"]'], reject: [] },
  { name: 'Cookie Notice', accept: ['#cn-accept-cookie'], reject: ['#cn-refuse-cookie'] },
  { name: 'Borlabs Cookie', accept: ['#BorlabsCookieBox [data-cookie-accept-all]', '#BorlabsCookieBox .brlbs-btn-accept-all'], reject: ['#BorlabsCookieBox [data-cookie-refuse]', '#BorlabsCookieBox .brlbs-btn-accept-only-essential'] },
  { name: 'Klaro', accept: ['.klaro .cm-btn-success'], reject: ['.klaro .cn-decline'] },
  { name: 'CookieScript', accept: ['#cookiescript_accept'], reject: ['#cookiescript_reject'] },
  { name: 'Termly', accept: ['[data-tid="banner-accept"]'], reject: ['[data-tid="banner-decline"]'] },
  { name: 'tarteaucitron', accept: ['#tarteaucitronPersonalize2', '#tarteaucitronPersonalize'], reject: ['#tarteaucitronAllDenied2'] },
  { name: 'Axeptio', accept: ['#axeptio_btn_acceptAll'], reject: ['#axeptio_btn_dismiss'] },
  { name: 'Cookie Information', accept: ['.coi-banner__accept'], reject: ['.coi-banner__decline', '#declineButton'] },
  { name: 'GDPR Cookie Compliance (Moove)', accept: ['.moove-gdpr-infobar-allow-all'], reject: ['.moove-gdpr-infobar-reject-btn'] },
];

export const COOKIE_WORDS = 'cookie|consent|gdpr|dsgvo|rgpd|tracking technolog|similar technolog|datenschutz|confidentialit|vie privée|privacidad|privacidade|riservatezza|traceur|quyền riêng tư|dữ liệu cá nhân|プライバシー|개인정보|隐私';
const ACCEPT = '^(yes,? )?(i )?(accept|allow|agree)( to)?( (all|everything|selected))?( (the )?(cookies|tracking))?( (and|&) (close|continue|proceed))?$|^(ok|okay|got it|ok for me|i understand|that\'?s ok|sounds good|continue|enable all)[.!]?$|^alle(s)? (cookies )?(akzeptieren|zulassen|erlauben|accepteren|toestaan)$|^(akzeptieren|zustimmen|einverstanden|accepteren|akkoord)$|^(tout |j\')?accepte[rz]?( tout| et (fermer|continuer)| les cookies)?$|^(aceptar|aceitar|accetta|accetto|permitir)( (tod[oa]s?|tutt[oi]))?( (las|os|i) cookies?)?$|^(akceptuj|zaakceptuj|zgadzam się)( wszystk\\w+)?$|^(godkänn|acceptera|tillad|accepter|godta|hyväksy)( (alla?|alle|kaikki))?( (kakor|cookies|evästeet))?$|^(đồng ý|chấp nhận|tôi đồng ý|cho phép)( tất cả)?( cookies?)?$|^(同意(する)?|すべて(許可|同意)(する)?|接受(全部|所有)?|全部接受|동의|모두 (동의|허용))$';
const REJECT = '^(reject|decline|deny|refuse|disagree|disallow|opt out)( (all|everything|optional|non-essential|additional))*( (the )?cookies)?$|^i (do not|don\'?t) (accept|agree)$|^no,? thanks?( you)?$|^(use |accept |allow )?(only )?(strictly )?(necessary|essential|required)( cookies)?( only)?$|^continue without (accepting|agreeing|consent)( ?→)?$|^(alle(s)? )?(cookies )?(ablehnen|verweigeren|weigeren|afwijzen)$|^(nur|alleen) (notwendige|erforderliche|essenzielle|technisch notwendige|noodzakelijke)( cookies)?( (akzeptieren|zulassen|accepteren))?$|^(tout |je )?refuse[rz]?( tout)?( les cookies)?$|^continuer sans accepter( ?→)?$|^(rechazar|rejeitar|recusar|rifiuta|denegar)( (tod[oa]s?|tutt[oi]))?( (las|os|i) cookies?)?$|^(odrzuć|avvisa|neka|afvis|avslå|hylkää)( (wszystk\\w+|alla?|alle|kaikki))?$|^(từ chối|không đồng ý|chỉ (cookie )?cần thiết)( tất cả)?$|^(拒否(する)?|すべて拒否(する)?|拒绝(全部|所有)?|全部拒绝|거부|모두 거부)$';

export interface Banner {
  /** Consent platform, or null for a home-made one. */
  cmp: string | null;
  accept: Clickable | null;
  reject: Clickable | null;
}

async function find(frame: Page | Frame, q: FindQuery): Promise<Clickable | null> {
  return frame.evaluate(findClickable, q).catch(() => null);
}

async function look(page: Page): Promise<Banner | null> {
  for (const c of CMPS) {
    const known = [...c.accept, ...c.reject];
    if (!(await find(page, { known }))) continue;
    const accept = await find(page, { known: c.accept, text: ACCEPT, near: COOKIE_WORDS, not: REJECT });
    const reject = await find(page, { known: c.reject, text: REJECT, near: COOKIE_WORDS });
    return { cmp: c.name, accept, reject };
  }
  const accept = await find(page, { known: [], text: ACCEPT, near: COOKIE_WORDS, not: REJECT });
  const reject = await find(page, { known: [], text: REJECT, near: COOKIE_WORDS });
  if (accept || reject) return { cmp: null, accept, reject };

  // Some platforms (Sourcepoint) draw the banner in an iframe.
  for (const frame of page.frames()) {
    if (frame === page.mainFrame()) continue;
    const el = await frame.frameElement().catch(() => null);
    if (!el || !(await el.isVisible().catch(() => false))) continue;
    const a = await find(frame, { known: [], text: ACCEPT, near: COOKIE_WORDS, not: REJECT });
    const r = await find(frame, { known: [], text: REJECT, near: COOKIE_WORDS });
    if (!a && !r) continue;
    const id = await el.evaluate((e) => {
      const f = e as HTMLIFrameElement;
      return f.id ? { id: f.id.replace(/\d+$/, '') } : { title: f.title };
    });
    const host = 'id' in id && id.id ? `iframe[id^=${JSON.stringify(id.id)}]` : 'title' in id && id.title ? `iframe[title=${JSON.stringify(id.title)}]` : null;
    if (!host) continue;
    const inside = (c: Clickable | null) => c && { ...c, selector: `${host} >> internal:control=enter-frame >> ${c.selector}` };
    return { cmp: /^sp_message/.test('id' in id ? id.id ?? '' : '') ? 'Sourcepoint' : null, accept: inside(a), reject: inside(r) };
  }
  return null;
}

/** Wait for a banner (they often appear a second or two after load). */
export async function findBanner(page: Page, waitMs = 6000): Promise<Banner | null> {
  const until = Date.now() + waitMs;
  for (;;) {
    const b = await look(page);
    if (b) return b;
    if (Date.now() > until) return null;
    await pause(500);
  }
}

/** For tests: which button texts count as a choice. */
export const consentText = {
  isAccept: (t: string) => new RegExp(ACCEPT, 'iu').test(t) && !new RegExp(REJECT, 'iu').test(t),
  isReject: (t: string) => new RegExp(REJECT, 'iu').test(t),
};
