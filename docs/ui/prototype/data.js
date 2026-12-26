// Two real audits of the sample shop in demo-shop/ (26 December 2026): with its planted mistakes, and with --fixed.
// Only the address was replaced.
const AUDITS = {
 "before": {
  "findings": [
   {
    "id": "consent-before",
    "area": "consent",
    "severity": "error",
    "title": "GA4 and Meta Pixel track visitors before they answer the cookie banner",
    "what": "The banner asks for permission, but these tools already receive data while it is still open.",
    "impact": "Where consent is required first (the EU, the UK and others), this is a violation regulators fine, and Google can limit ads features for it. The banner gives no real choice.",
    "fix": "In your cookie tool or Google Tag Manager, make these tags wait for the visitor to accept. For Google tags, set Consent Mode to \"denied\" by default, before the Google tag loads, and update it when the visitor accepts.",
    "evidence": [
     "GA4 sent \"page_view\" to G-DEMO12345: no Consent Mode signal, so Google treats the visitor as having agreed (computer, phone)",
     "Meta Pixel sent \"PageView\" to 1234567890 (computer, phone)",
     "Tracking cookies stored: _ttp (TikTok Pixel)"
    ],
    "certainty": "confirmed",
    "verify": "Open the site in a private window, press F12, open \"Network\" and type \"collect\" (Google) or \"facebook.com/tr\" (Meta) in the filter, and reload without touching the banner. The requests are there already."
   },
   {
    "id": "consent-after-reject",
    "area": "consent",
    "severity": "error",
    "title": "GA4 and Meta Pixel still track visitors who refuse cookies",
    "what": "After clicking \"Reject\" and opening more pages, these tools keep receiving data as if the visitor had agreed.",
    "impact": "This is the most serious consent problem: the visitor said no and is tracked anyway. It is what complaints and regulator checks look for first.",
    "fix": "In your cookie tool or Google Tag Manager, make these tags wait for the visitor to accept. For Google tags, set Consent Mode to \"denied\" by default, before the Google tag loads, and update it when the visitor accepts.",
    "evidence": [
     "GA4 sent \"page_view\" to G-DEMO12345: no Consent Mode signal, so Google treats the visitor as having agreed (computer)",
     "Meta Pixel sent \"PageView\" to 1234567890 (computer)",
     "Tracking cookies stored: _ttp (TikTok Pixel)"
    ],
    "certainty": "confirmed",
    "verify": "Open the site in a private window, press F12, open \"Network\" and type \"collect\" (Google) or \"facebook.com/tr\" (Meta) in the filter, answer the banner and open another page. For Google, \"gcs=G111\" in the address means agreed, \"gcs=G100\" refused. Cookies are listed under \"Application\"."
   },
   {
    "id": "crawl-pii_in_url",
    "area": "privacy",
    "severity": "error",
    "title": "A page address contains an email address",
    "what": "/newsletter?email=j***@example.com&status=confirmed has an email address in the URL, and GA4, Meta Pixel received it with the page URL.",
    "impact": "Analytics and ad tools receive page addresses, so they receive the email address too. Google and Meta forbid this, and it breaks privacy law.",
    "fix": "Remove the address from the link; use a code instead.",
    "evidence": [
     "https://sample-shop.example/newsletter?email=***@example.com&status=confirmed"
    ],
    "certainty": "confirmed",
    "verify": "Open the pages below and read the address bar, or the requests under F12, \"Network\"."
   },
   {
    "id": "shop-missing-ga4-add_to_cart",
    "area": "shop",
    "severity": "error",
    "title": "GA4 misses \"add to cart\" on the phone",
    "what": "add_to_cart is sent on the computer, but not on the phone, where the same step was done.",
    "impact": "Cart numbers are too low, and ads cannot reach people who left something in the cart.",
    "fix": "The phone layout probably has its own button or template. Attach the add_to_cart event to it as well.",
    "evidence": [
     "add_to_cart: sent once (computer)",
     "add_to_cart: not sent (phone), on two visits"
    ],
    "certainty": "confirmed",
    "verify": "On the site, press F12, open \"Network\" and type \"g/collect\" in the filter, then do the same step yourself. Each line is one message to the tool."
   },
   {
    "id": "shop-missing-meta-add_to_cart",
    "area": "shop",
    "severity": "error",
    "title": "Meta Pixel misses \"add to cart\" on the phone",
    "what": "AddToCart is sent on the computer, but not on the phone, where the same step was done.",
    "impact": "Cart numbers are too low, and ads cannot reach people who left something in the cart.",
    "fix": "The phone layout probably has its own button or template. Attach the AddToCart event to it as well.",
    "evidence": [
     "AddToCart: sent once (computer)",
     "AddToCart: not sent (phone), on two visits"
    ],
    "certainty": "confirmed",
    "verify": "On the site, press F12, open \"Network\" and type \"facebook.com/tr\" in the filter, then do the same step yourself. Each line is one message to the tool."
   },
   {
    "id": "crawl-duplicate_page_view",
    "area": "quality",
    "severity": "error",
    "title": "Page views are counted more than once",
    "what": "GA4 page_view is sent 2 times per load to G-DEMO12345 on pages like /blog/:slug (2 of 2 checked).",
    "impact": "Page views are inflated and engagement numbers are wrong.",
    "fix": "Two installations are active, for example a theme or plugin and Google Tag Manager. Keep one.",
    "evidence": [
     "https://sample-shop.example/blog/caring-for-linen-bags",
     "https://sample-shop.example/blog/how-we-glaze-our-mugs"
    ],
    "certainty": "confirmed",
    "verify": "On the site, press F12, open \"Network\" and type \"collect\" (Google) or \"facebook.com/tr\" (Meta) in the filter, then do the same step yourself. Each line is one message to the tool."
   },
   {
    "id": "params-ga4-warning",
    "area": "quality",
    "severity": "warning",
    "title": "GA4 shop events could carry more detail",
    "what": "The events arrive, but some of the information in them is missing or unusable.",
    "impact": "Product and revenue reports in GA4 stay empty or show wrong amounts.",
    "fix": "Complete the listed fields in the tag, or in the data layer it reads from.",
    "evidence": [
     "view_item sends its value as text (\"24.00\") instead of a number, so GA4 may not add it up (computer, phone)"
    ],
    "certainty": "confirmed",
    "verify": "On the site, press F12, open \"Network\" and type \"g/collect\" in the filter, then do the same step yourself. Each line is one message to the tool."
   },
   {
    "id": "crawl-loaded_twice",
    "area": "pages",
    "severity": "warning",
    "title": "A tag library loads twice",
    "what": "gtag.js G-DEMO12345 is loaded 2 times on pages like /blog/:slug (2 of 2 checked).",
    "impact": "Tags in it can run twice, which doubles page views and conversions.",
    "fix": "Keep one copy: often a theme, a plugin and a tag manager each add their own.",
    "evidence": [
     "https://sample-shop.example/blog/caring-for-linen-bags",
     "https://sample-shop.example/blog/how-we-glaze-our-mugs"
    ],
    "certainty": "confirmed",
    "verify": "On the site, press F12, open \"Network\" and type \"collect\" (Google) or \"facebook.com/tr\" (Meta) in the filter, then do the same step yourself. Each line is one message to the tool."
   },
   {
    "id": "crawl-http_error",
    "area": "pages",
    "severity": "warning",
    "title": "Broken pages",
    "what": "/spring-sale returns HTTP 404; it is linked from the sitemap. /returns.html returns HTTP 404; it is linked from /product.html?id=p1.",
    "impact": "Visitors and ad clicks that land here are lost.",
    "fix": "Fix or redirect the address, and remove it from links and the sitemap.",
    "evidence": [
     "https://sample-shop.example/spring-sale",
     "https://sample-shop.example/returns.html"
    ],
    "certainty": "confirmed",
    "verify": "Open the addresses below."
   },
   {
    "id": "silent-tool",
    "area": "pages",
    "severity": "warning",
    "title": "TikTok Pixel library CDEMO0TIKTOK0PIXEL0 loads but sent nothing during the audit",
    "what": "The code of this tool is on the site, but it sent no page view and no shop event on any page that was checked.",
    "impact": "Unless it is set up to report purchases only, which the audit cannot see, it has no data from this site and its audiences never fill.",
    "fix": "Check the id, and that the tag starts and sends a page view after consent. If the tool is no longer used, remove it.",
    "evidence": [
     "TikTok Pixel library CDEMO0TIKTOK0PIXEL0"
    ],
    "certainty": "check",
    "verify": "Look in the tool itself: if it shows visits from today, they come from your server and all is well."
   },
   {
    "id": "crawl-no_tracking",
    "area": "pages",
    "severity": "warning",
    "title": "Some pages have no tracking at all",
    "what": "No tag library loads and no hit is sent on /about, while the rest of the site loads gtag.js G-DEMO12345.",
    "impact": "Visits and sales that start on these pages are missing from your reports and ad audiences.",
    "fix": "Add the same tag code to this page template as on the rest of the site.",
    "evidence": [
     "https://sample-shop.example/about"
    ],
    "certainty": "check",
    "verify": "Open one of the pages with F12, \"Network\", and type \"collect\" in the filter. The tags may only have been late during this audit."
   },
   {
    "id": "crawl-ga4_id_drift",
    "area": "pages",
    "severity": "warning",
    "title": "Some pages send to another GA4 property",
    "what": "GA4 hits go to G-TEST99999 on /help, while the rest of the site sends to G-DEMO12345.",
    "impact": "Their visits are missing from the reports you look at.",
    "fix": "Change the measurement id in this template to the one used on the rest of the site.",
    "evidence": [
     "https://sample-shop.example/help"
    ],
    "certainty": "check",
    "verify": "A separate property for a part of the site can be intended. If not, compare the measurement ids below with the one in GA4 under Admin, \"Data streams\"."
   }
  ],
  "areas": [
   {
    "area": "consent",
    "status": "fail",
    "note": "2 problems"
   },
   {
    "area": "shop",
    "status": "fail",
    "note": "2 problems"
   },
   {
    "area": "leads",
    "status": "skipped",
    "note": "Online shop: the checkout was tested instead"
   },
   {
    "area": "pages",
    "status": "warning",
    "note": "5 things to improve"
   },
   {
    "area": "quality",
    "status": "fail",
    "note": "1 problem"
   },
   {
    "area": "privacy",
    "status": "fail",
    "note": "1 problem"
   }
  ],
  "limits": [
   "Purchases were not checked: the audit never places an order. To check them, place a test order yourself with the TagProof browser extension open.",
   "No form was filled in or sent, so enquiries and personal data from forms were not checked. On your own site, ask for a test enquiry to check them.",
   "The site was seen from the place where the audit ran. A cookie banner can behave differently in other countries."
  ],
  "pages": 11,
  "summary": {
   "errors": 6,
   "warnings": 6,
   "checks": 3,
   "complete": true,
   "passed": false
  }
 },
 "after": {
  "findings": [
   {
    "id": "consent-before",
    "area": "consent",
    "severity": "error",
    "title": "Tracking cookies are stored before visitors answer the cookie banner",
    "what": "The banner asks for permission, but tracking cookies are already in the browser while it is still open.",
    "impact": "Where consent is required first (the EU, the UK and others), this is a violation regulators fine, and Google can limit ads features for it. The banner gives no real choice.",
    "fix": "In your cookie tool or Google Tag Manager, make these tags wait for the visitor to accept.",
    "evidence": [
     "Tracking cookies stored: _ttp (TikTok Pixel)"
    ],
    "certainty": "confirmed",
    "verify": "Open the site in a private window, press F12, open \"Network\" and type \"collect\" (Google) or \"facebook.com/tr\" (Meta) in the filter, and reload without touching the banner. The requests are there already."
   },
   {
    "id": "cookies-after-reject",
    "area": "consent",
    "severity": "warning",
    "title": "Tracking cookies stay in the browser after a refusal",
    "what": "After clicking \"Reject\", tracking cookies are still stored.",
    "impact": "Nothing was sent with them during the check, but storing them without agreement is itself not allowed where consent is required.",
    "fix": "Let the cookie tool delete these cookies on refusal, and do not set them before the choice.",
    "evidence": [
     "Tracking cookies stored: _ttp (TikTok Pixel)"
    ],
    "certainty": "confirmed",
    "verify": "Open the site in a private window, press F12, open \"Network\" and type \"collect\" (Google) or \"facebook.com/tr\" (Meta) in the filter, answer the banner and open another page. For Google, \"gcs=G111\" in the address means agreed, \"gcs=G100\" refused. Cookies are listed under \"Application\"."
   },
   {
    "id": "silent-tool",
    "area": "pages",
    "severity": "warning",
    "title": "TikTok Pixel library CDEMO0TIKTOK0PIXEL0 loads but sent nothing during the audit",
    "what": "The code of this tool is on the site, but it sent no page view and no shop event on any page that was checked.",
    "impact": "Unless it is set up to report purchases only, which the audit cannot see, it has no data from this site and its audiences never fill.",
    "fix": "Check the id, and that the tag starts and sends a page view after consent. If the tool is no longer used, remove it.",
    "evidence": [
     "TikTok Pixel library CDEMO0TIKTOK0PIXEL0"
    ],
    "certainty": "check",
    "verify": "Look in the tool itself: if it shows visits from today, they come from your server and all is well."
   }
  ],
  "areas": [
   {
    "area": "consent",
    "status": "fail",
    "note": "1 problem"
   },
   {
    "area": "shop",
    "status": "pass",
    "note": "All checked steps are tracked"
   },
   {
    "area": "leads",
    "status": "skipped",
    "note": "Online shop: the checkout was tested instead"
   },
   {
    "area": "pages",
    "status": "warning",
    "note": "1 thing to improve"
   },
   {
    "area": "quality",
    "status": "pass",
    "note": "No problem found"
   },
   {
    "area": "privacy",
    "status": "pass",
    "note": "No email address in any page address or request"
   }
  ],
  "limits": [
   "Purchases were not checked: the audit never places an order. To check them, place a test order yourself with the TagProof browser extension open.",
   "No form was filled in or sent, so enquiries and personal data from forms were not checked. On your own site, ask for a test enquiry to check them.",
   "The site was seen from the place where the audit ran. A cookie banner can behave differently in other countries."
  ],
  "pages": 9,
  "summary": {
   "errors": 1,
   "warnings": 2,
   "checks": 1,
   "complete": true,
   "passed": false
  }
 }
};
