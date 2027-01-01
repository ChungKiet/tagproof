# TagProof

**Test your analytics tracking like you test your software.**

Give it a web address and it checks the site's tracking and cookie consent. Nothing to install on the site, nothing to configure:

```bash
npx github:ChungKiet/tagproof install      # once: the test browser
npx github:ChungKiet/tagproof audit shop.example.com
```

It opens the site as a new visitor, refuses and accepts the cookie banner, puts a product in the cart on a computer and on a phone, opens the checkout, and samples the other pages. On a site that sells a service, it follows the path of an enquiry instead: phone number, contact form, booking tool. You get a report in plain words: what is wrong, why it matters, how to fix it, and the requests that prove it. See [Audit a site from its address](#audit-a-site-from-its-address).

TagProof runs real user journeys in real browsers (Chrome, Safari/WebKit, mobile), captures everything your site sends to **GA4**, the **Meta Pixel**, the **TikTok Pixel**, **Google Ads** conversion tags and the **GTM dataLayer**, and checks it against a tracking plan. It finds the bugs that make marketing data untrustworthy:

- a purchase sent twice, or again when the customer reloads the confirmation page
- a purchase value that doesn't match the order
- events that fire on desktop but not on mobile
- customer emails leaking to Google, Meta or TikTok, including raw (unhashed) emails in advanced matching
- tags that ignore the cookie banner
- parameters with the wrong type, missing items, missing deduplication ids

Each scan writes an HTML report for people, JSON for tools, Markdown for pull requests and JUnit XML for CI. Use it these ways:

- **Audit** (`tagproof audit <url>`): a full check from the address alone, with a report you can hand to a client.
- **Chrome extension** ([`extension/`](extension/README.md)): see what the page you are on sends, and what looks wrong, while you click through it.
- **WordPress / WooCommerce plugin** ([`wordpress/`](wordpress/tagproof/readme.txt)): check the shop from the admin area, every day and after each plugin or theme update.
- **CLI**: one scan on your machine or a staging site.
- **GTM audit** (`tagproof gtm`): static analysis of a Google Tag Manager container export, before anything reaches the site.
- **GitHub Action**: fail a pull request when a change breaks tracking, with the findings as a PR comment.
- **Service** (`tagproof-server`, Go): scheduled and deploy-triggered scans, history, "what changed since the last scan", alerts by email, Slack or webhook and a small web UI.
- **Reconciliation** (`tagproof-recon`, Go): join real orders with what GA4 and Meta recorded, and measure how much data tracking loses, where, and since when.

![Audit result](docs/images/server-audit.png)

## Why

Most tracking QA is still done by hand: open Tag Assistant, click through the checkout, eyeball the network tab. Nobody re-checks after every deploy, and tracking breaks quietly. A redesigned button or a new consent banner is enough. Teams find out weeks later when numbers in GA4, Meta and the order database stop agreeing.

TagProof turns that manual check into an automated, repeatable test.

## Audit a site from its address

```bash
npx github:ChungKiet/tagproof audit shop.example.com --pdf --brand-name "Your Agency" --brand-logo logo.png
```

| It checks | For example |
|---|---|
| Cookie consent | tags that run before the visitor answers the banner, or after they refuse; tracking cookies stored without a choice; accepting that never reaches Google Consent Mode; no reject button |
| Shop events | product view, add to cart and checkout, in GA4, Meta Pixel and TikTok Pixel, on a computer and on a phone |
| Enquiries | a phone tap, a form or a booking that no tool is told about; a "lead" counted when the form is merely opened, or sent empty; an enquiry counted twice |
| Data quality | the same event sent twice, a value without a currency, no product in the event, tools that receive different amounts |
| Every page | page types without tracking, with another GA4 property, or with a missing container; pages that move visitors on by script after the tags have run; tools blocked by the site's own Content-Security-Policy |
| Personal data | email addresses in page addresses or requests |

It writes `audit.html`, `audit.pdf` and the one-page `summary.pdf` (both with `--pdf`), `audit.md`, `audit.json`, and two files, `journeys.yaml` and `tracking-plan.yaml`, that repeat the same visits with `tagproof run` whenever you want. If you edited those two, a later audit into the same directory leaves them alone, writes its own next to them (`tracking-plan.new.yaml`) and shows the lines that differ.

**Proven, or worth a look.** Every finding says which of the two it is. *Proven* means the recorded requests show it; something missing on the phone only, or on the computer only, is looked at a second time first. *Check* means the signs point to a problem, but there may be a good explanation that is not visible from outside, such as a server that sends the event itself; the report then says how to find out. Only proven findings can be errors.

**What it never does.** It never places an order or clicks a pay button, and no form is sent unless you ask for it. To see whether a site counts unsent forms as leads, it presses the send button of the *empty* contact form once, in a browser whose connection to the internet has been cut. Requests to the tracking tools it knows are recorded and not delivered, so these visits do not appear in their reports. Servers it does not know are contacted as in any visit, and the report names them. It does not get around bot protection: if a site turns it away, it says so. Its user agent contains `TagProof`, so site owners can allow or block it.

**Your own site: one real enquiry.** `--test-lead` fills in the contact form and sends it once, as "TagProof Test", to see whether the enquiry is counted, and counted once. Your team receives that message. Use it only on your own site or with the owner's permission. It stops at a captcha.

**What it cannot see.** Purchases (it never buys), enquiries sent through a form (without `--test-lead`), and how the banner behaves in other countries. Each report lists what was not checked. A step it could not reach is reported as "not checked", never as a tracking bug.

**How it finds its way.** The banner is recognised by the markup of 20 consent tools (OneTrust, Cookiebot, CookieYes, Didomi, Usercentrics, Complianz and others) and otherwise by what its buttons say, in 15 languages, also inside iframes and shadow DOM. Products come from the public catalogue of Shopify, Haravan and WooCommerce shops, and from links, product cards and structured data elsewhere. Sizes and colours are chosen from lists, radio buttons or plain buttons, and the cart may be a page or a drawer. If it picks the wrong thing, `--product`, `--form-page`, `--accept` and `--reject` tell it.

**How it is tested.** [Ten small sites with known bugs](test/fixtures/stores.ts) plus the demo shop, broken and fixed. The tests compare the complete list of findings, so a false alarm fails them just like a missed bug. In December 2026 the results were also compared with an [independent recorder](scripts/record-requests.mjs) on ten public sites (Shopify, BigCommerce, Magento PWA, Saleor and Haravan storefronts, and sites with up to 19 trackers). A second round on 13 other sites, shops and service companies, checked the findings marked as proven against the raw requests. It uncovered more false alarms, now fixed and covered by [a test site full of such traps](test/fixtures/stores.ts): tags that wait for the first mouse movement, bot checks answered in place of a page, a checkout that is still loading. Six more sites could not be audited: five turned automated visitors away and one did not answer. Expect that your site can still show new ones, and please [report them](https://github.com/ChungKiet/tagproof/issues). [What is verified, and what is not](docs/verification.md) lists the test behind each claim, a control set with answers written in advance, and the known limits.

For a site on your own machine or network add `--allow-private`. Without it, private addresses are refused, also when a public page or redirect points to one.

**Two cases to look at first**, each with a film of less than a minute and the commands to repeat it: [a button only phones show, which told nobody](docs/cases/mobile-cart.md), and [GA4 has 92 of 100 orders, which 8 are missing?](docs/cases/orders-92-of-100.md)

## What it checks

| Check | Example finding |
|---|---|
| Event not sent | `add_to_cart` is not sent when tapping the sticky mobile button (a late event gets up to 5 more seconds, `late_events_ms`) |
| Event sent twice | GA4 `purchase` sent 2 times after "Place order" (a step that names an order event is watched for 10 seconds, or for `late_events_ms` if you set it) |
| Event sent when it should not | `purchase` re-sent after reloading the confirmation page |
| Order sent more than once | `transaction_id` ORD-651987 sent 4 times. The browser shows what was sent, not what was counted: GA4 normally keeps one purchase per `transaction_id` and user, so the finding says that instead of claiming 4x revenue. A Google Ads conversion without `transaction_id`, so repeats can't be dropped |
| Value differs from the page | GA4 `purchase` value = 29, but the goods cost 24 (shipping is in it, although [Google defines value without shipping and tax](https://developers.google.com/analytics/devguides/collection/protocol/ga4/reference/events#purchase)) |
| GA4 value includes shipping or tax | the event's own numbers add up to goods + shipping + tax; a warning, since some shops want the order total there |
| Tools disagree | `value` differs between the Google Ads conversion (24) and Meta `Purchase` and TikTok `CompletePayment` (29) |
| Parameter rules | missing / wrong type / not in enum / pattern / min-max; GA4 numbers sent as text (`ep.` instead of `epn.`) |
| Items | missing items, items without `price`, non-numeric `quantity` |
| No deduplication id | Meta `Purchase` without `eventID` (or TikTok without `event_id`), so it can't be deduplicated against the Conversions API / Events API |
| Personal data leaked | the customer's email reaches every tag through the page URL (`dl`); TikTok advanced matching gets the raw email instead of its SHA-256 hash |
| Ignores cookie consent | Meta or TikTok Pixel fires before the banner is answered or after "Reject"; GA4 or Google Ads sends without Consent Mode |
| Consent not passed on | user accepted, but GA4 still reports `gcs=G100` (denied) |
| Browser vs server (with `--server-sink`) | the Conversions API copy of `Purchase` has its own `event_id`, so Meta cannot tell that they are one order; GA4 `purchase` sent by gtag and by the Measurement Protocol |
| Step could not run | the add-to-cart button is gone, or the site turned the visit away: the result is *not fully checked*, never *passed*, and the report names the events nobody could check |
| Not in tracking plan / never observed | events nobody documented; plan events no journey ever triggered |

## Quick start

Requires Node.js 20+.

```bash
npm install
npx playwright install chromium webkit
npm run demo:report        # scans the bundled demo shop, broken and fixed
```

Open `reports/broken/report.html`. The demo shop ships with twelve planted tracking bugs, and TagProof catches all of them. The same journeys run against the fixed shop with zero errors and zero warnings, which guards against false alarms on this shop.

Scan your own site:

```bash
npm run build
node dist/cli.js run --journeys journeys.yaml --plan tracking-plan.yaml --out report
```

| Option | |
|---|---|
| `-b, --base-url <url>` | Override `base_url` (e.g. a staging or preview deploy) |
| `-d, --devices <list>` | `desktop-chrome`, `desktop-safari`, `desktop-firefox`, `iphone`, `android`, `ipad`, or any Playwright device name |
| `--only <text>` | Run only journeys whose name contains the text |
| `--fail-on error\|warning\|never` | Exit code policy for CI (default `error`) |
| `--allow-orders` | Allow **one** order: the first journey marked `places_order: true` runs once. Without it such journeys are left out and the scan ends as *incomplete* |
| `--screenshots` | Save a screenshot after every step |
| `--headed` | Watch the browser |
| `--visits-at-once <n>` | How many visits (one journey on one device) look at the site at the same time, 2 when left out. A visit that places an order is always alone, and so are all of them with `--server-sink` or `--headed` |
| `--passthrough` | Let hits reach Google/Meta. By default they are answered locally, to keep test traffic out of your real data ([limits](docs/verification.md#known-limits)). |

`node dist/cli.js validate --plan tracking-plan.yaml --journeys journeys.yaml` checks both files without opening a browser.

**A scan ends as passed, failed or incomplete.** *Incomplete* means that nothing wrong was found, but not everything required was checked. It is never a pass: the exit code is not zero unless you use `--fail-on never`. Two settings decide what is required:

```yaml
# tracking-plan.yaml
- event: begin_checkout
  required_on: [desktop-chrome, iphone]   # must be seen on both. Not reached on the phone = incomplete; reached and not sent = failed

# journeys.yaml
- name: Test order
  places_order: true                       # runs only when a person allows it for that run, once, on its first device
```

One run places one order at most. With several order journeys the first one runs and the others are reported as not checked; pick another with `--only`. A journey that looks like buying (it expects a purchase, or clicks something like *Place order*) and says nothing about `places_order` is **not run at all**, with or without `--allow-orders`, until you write `true` or `false` under it. Journeys you wrote for an earlier version need this line once.

An event without `required_on` is for reference: if no step sees it, that is a warning.

## Chrome extension

```bash
npm ci && npm run build:extension     # then: chrome://extensions, Developer mode, Load unpacked, build/extension
```

<img src="docs/images/extension.png" width="300" alt="The side panel lists events as they are sent and what is wrong with them">

It asks for access to one site at a time, keeps everything in the browser's memory and sends nothing anywhere. It uses the same decoders as the scanner. [More](extension/README.md)

## WordPress and WooCommerce

Zip the folder `wordpress/tagproof`, upload it under *Plugins*, then open *Tools → TagProof* and enter the address and token of your TagProof server. *Check my shop* runs the audit and lists what to fix. *Check every day and after changes* repeats it daily, and five minutes after a plugin, theme or WordPress update. The plugin adds nothing to the pages your visitors see and sends no customer data.

## n8n workflows

Three ready-made [n8n](https://n8n.io) workflows connect the TagProof service to other tools: compare Shopify orders with GA4 every morning, scan as soon as a new Google Tag Manager version or theme goes live (built into the service now, so only needed for your own variations), and keep tracking errors as a to-do list in Google Sheets. Files and setup are in [n8n/](n8n/README.md).

## The two files

**Tracking plan**: what each tool must receive ([full example](examples/demo-shop/tracking-plan.yaml)):

```yaml
name: My shop
consent: { required: true }
ignore_events: ["gtm.*", "gtag.*"]
events:
  - id: ga4.purchase
    destination: ga4            # ga4 | meta | datalayer
    # tracking_id: G-ABC1234567  # optional: only this property counts
    event: purchase
    params:
      transaction_id: { type: string, required: true, pattern: "^ORD-\\d+$" }
      value:          { type: number, required: true, min: 0.01 }
      currency:       { type: string, required: true, pattern: "^[A-Z]{3}$" }
    items: { required: true, required_fields: [item_id, item_name, price, quantity] }
    unique_by: transaction_id   # the same order must never be sent twice
  - id: meta.Purchase
    destination: meta
    event: Purchase
    params:
      value:    { type: number, required: true }
      currency: { type: string, required: true }
    require_event_id: true
consistency:
  - events: [ga4.purchase, meta.Purchase]
    fields: [value, currency]
```

**Journeys**: what a user does, and what each step must send ([full example](examples/demo-shop/journeys.yaml)):

```yaml
base_url: https://staging.my-shop.com
devices: [desktop-chrome, iphone]
journeys:
  - name: Purchase with cookies accepted
    places_order: true                   # left out unless you run with --allow-orders
    steps:
      - goto: /
      - click: "#consent-accept"
        consent: granted                 # hits after this carry the user's choice
      - click: "[data-testid=product-1]"
        expect: [ga4.view_item, meta.ViewContent]
      - click: "[data-testid^=add-to-cart]:visible"
        expect: [ga4.add_to_cart, meta.AddToCart]
      # ... checkout steps ...
      - fill: { selector: "#email", value: "test.buyer@example.com" }   # typed values are watched for leaks
      - click: "[data-testid=place-order]"
        expect: [ga4.purchase, meta.Purchase]
        expect_value:   # GA4 wants the goods only; ad tools usually get the order total
          - { selector: "[data-testid=order-subtotal]", events: [ga4.purchase] }
          - { selector: "[data-testid=order-total]", events: [meta.Purchase] }
      - reload: true
        expect_none: [ga4.purchase, meta.Purchase]
```

Step actions: `goto`, `click`, `fill`, `select`, `reload`, `wait`. Expectations: `expect` (exactly once by default, or `{ event, min, max }`), `expect_none`, `expect_value` (one check or a list).

## Audit a GTM container

Most tracking bugs are configuration mistakes you can see without loading the site: a trigger waiting for `Purchase` when the site pushes `purchase`, an old Custom HTML purchase tag still running next to the new one, a Google Ads conversion on All Pages, a Meta Pixel with no consent requirement. `tagproof gtm` reads a container export (GTM → Admin → Export Container) and finds them.

```bash
npx github:ChungKiet/tagproof gtm --container gtm-container.json --plan tracking-plan.yaml --out tagproof-report
```

![GTM audit](docs/images/gtm-findings.png)

| Area | Checks |
|---|---|
| Integrity | `{{variables}}` that don't exist (with a "did you mean"), missing triggers, tag sequences that point nowhere or loop, tags that can never fire, tags blocked by their own trigger, invalid regexes, conditions that can never match (`{{Page Path}}` compared with a full URL, event names with spaces) |
| Double counting | the same event sent by two tags on the same trigger (including an old Custom HTML version next to a template), a pixel or Google tag loaded twice |
| Conversions | conversion on every page, conversion on a page-load trigger with no dedup id, GA4 purchase without `transaction_id`, Google Ads without Transaction ID, Meta / TikTok without event id, ecommerce events without items, value without currency |
| GA4 setup | event tags with no Google tag for their ID, Google tag firing after the events, several measurement IDs, IDs typed by hand, Universal Analytics still running |
| Consent | Consent Mode defaults set after Consent Initialization, Meta / TikTok tags with no consent requirement (they don't read Consent Mode), no Consent Mode at all when the plan requires it |
| Privacy | email / phone / name variables mapped into GA4 or sent as plain values to a vendor; advanced matching noted separately |
| Tracking plan | plan events no tag sends (with a hint when a tag sends a similar name), required parameters a tag does not map, triggers waiting for a dataLayer event the plan doesn't know, tag events missing from the plan |

Tags are understood whatever their implementation: built-in tag types, community templates, and Custom HTML (`fbq`, `ttq`, `gtag` calls are parsed, including their parameters and event ids). Constant variables are resolved, so `{{GA4 ID}}` and `G-ABC123` count as the same property. The demo ships a container with planted mistakes (14 errors, 8 warnings, 7 notes) and the same container fixed; the fixed one produces no findings at all.

### Why is an event missing? Root cause with the container

A scan says *what* is wrong; give it the container too and it says *why*. TagProof records the page's dataLayer and lifecycle during each journey, replays them through the container (GTM's data model merge, trigger conditions, firing options, tag sequences, Consent Mode) and compares what the container should have sent with what actually left the browser.

```bash
npx github:ChungKiet/tagproof run --journeys journeys.yaml --plan tracking-plan.yaml --gtm gtm-container.json
```

![GTM root cause](docs/images/gtm-root-cause.png)

- **Missing event:** the tag at fault and the condition that failed, with the value it saw: *"Meta - Purchase" did not fire on "purchase": "CE - Purchase (Meta)" waits for event "Purchase", this was "purchase"*.
- **Sent twice:** the two tags that fire for it, or "the other hit comes from code outside this container".
- **Sent where it should not be / against consent:** which tag fired on which event, and whether it has no consent requirement or ran before any Consent Mode default was set.
- **New findings:** `gtm_tag_not_sent` (the container fired a tag but no request left the browser) and `hit_outside_gtm` (hits no tag explains: hard-coded pixels, plugins, a second container).

Try it on the demo: `npm run demo:gtm-mode` serves the shop with its tracking run entirely by the broken container (`--gtm fixed` for the fixed one), and `npm run demo:report` writes `reports/gtm-mode-broken/report.html`.

## Audit the whole site: crawl

Journeys cover the funnel; tracking also breaks on pages nobody tests. `tagproof crawl` visits the site like a first-time visitor: robots.txt and the sitemap, then links, on one origin. Each page gets a fresh browser, so no cookies and no stored consent. Pages are grouped into templates (`/product/123` and `/product/456` are both `/product/:id`) and only a few pages of each template are visited, so the time depends on the number of page types and on `--max-pages`, not on the size of the shop.

```bash
npx github:ChungKiet/tagproof crawl --url https://shop.example/ --consent-click "#accept-cookies" --max-pages 200 --per-template 3
```

![Site crawl audit](docs/images/crawl-audit.png)

The site's own majority is the baseline, so no setup is needed: if 40 pages load GTM-ABC and send to G-123, the two that don't are the bug.

| Check | Finds |
|---|---|
| Coverage | templates with no tag snippet at all, the site's container missing on some templates, an old or test container left in one |
| Double counting | a container or gtag.js loaded twice (also caught when the second copy comes from cache), GA4 page_view / Meta PageView sent twice per load |
| Properties | a template sending to another GA4 property (often a test one) |
| Consent | ad pixels firing on a first visit before the banner is answered, Google tags without a Consent Mode signal or reporting storage as granted, templates where the banner never shows |
| Privacy | email addresses in page URLs (with the vendors that received them via the page URL), personal data in hits |
| Health | broken internal links and stale sitemap entries (with the page that links to them), JavaScript errors that stop tags from running |

A problem on every template is reported once as site-wide. Others are reported per template, with how many pages were visited and how many were not. Reports never repeat a leaked email address or key: they are masked in the HTML, Markdown and JSON. Hits are answered locally unless `--passthrough` is given; vendor libraries load as on the live site, because without them no Google Tag Manager tag would fire (`--stub-libraries` answers them locally too). Try it with `npm run demo:crawl`: the broken demo shop has five template bugs (a page without the snippet, a hard-coded snippet on blog articles, a help centre on the test property, an editor's confirmation link with their email, links to removed pages). The fixed shop comes out clean.

## Browser vs server: CAPI / Measurement Protocol deduplication

Many shops send each conversion twice: from the pixel in the browser and from the backend (Meta Conversions API, TikTok Events API, GA4 Measurement Protocol), so conversions blocked by ad blockers are not lost. The vendor counts it once only if the two copies match: same event name and same event id for Meta and TikTok. GA4 has no event id: it recognises a purchase sent by gtag and by MP as one only by the same `transaction_id` from the same user (`client_id`). None of this is visible in the browser.

`--server-sink` starts a local endpoint that speaks those three APIs. Point the backend's vendor base URL at it (staging, or a server-side GTM container), run the journeys, and every server event is attached to the step that caused it and paired with the browser hits of the same run:

```bash
npx github:ChungKiet/tagproof run -j journeys.yaml -p tracking-plan.yaml --server-sink 4199 --server-wait 1500
# then set your backend's vendor base URLs on staging to the sink, e.g. META_GRAPH_URL=http://<runner>:4199  GA4_MP_URL=http://<runner>:4199  TIKTOK_API_URL=http://<runner>:4199
```

| Check | Finds |
|---|---|
| No shared id / ids differ | the backend makes its own `event_id` (or the pixel sends none), so the tool cannot tell that the two are one conversion |
| Names differ | same id, but `Purchase` on the server and `CompletePayment` in the pixel: no dedup |
| No server-side twin | a plan event marked `server: required` that the backend never sent |
| Counted by browser and server | a GA4 event sent by gtag and by the Measurement Protocol |
| Server uses another user id | MP `client_id` is not the browser's `_ga` id (the event loses its session and source), CAPI `fbp` is not the browser's `_fbp` |
| Value differs | browser and server report different value or currency for the same conversion |
| Bad timestamp | `event_time` in milliseconds, `timestamp_micros` in milliseconds, events older than the API accepts |
| Unhashed personal data | `em`, `ph`, TikTok `email` not SHA-256 hashed, typed form values in server parameters |
| Incomplete / weak matching | missing `action_source`, `client_user_agent`, `event_source_url`, no match key, `fbp` not forwarded, `test_event_code` left in |
| Server ignores consent | server events for a user who rejected cookies (MP may forward `consent.ad_user_data: DENIED`) |

Mark the events the backend sends in the plan:

```yaml
  - id: meta.Purchase
    destination: meta
    event: Purchase
    require_event_id: true
    server: required        # the backend sends it too; every browser hit needs a twin with the same id
```

Try it on the demo: start the shop with a backend that sends server events (`node demo-shop/server.mjs --server-events http://127.0.0.1:4199`, add `--fixed` for the correct one) and run the demo journeys with `--server-sink 4199`. The broken backend has eight seeded bugs (own event ids, a renamed TikTok event, milliseconds, a raw email, the subtotal as value, no fbp, an MP duplicate with its own client id, events despite rejected cookies); the fixed one comes out clean.

## In CI: GitHub Action

```yaml
# .github/workflows/tracking.yml
on: pull_request
permissions: { contents: read, pull-requests: write }
jobs:
  tracking:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: ChungKiet/tagproof@main   # this repository
        with:
          journeys: tracking/journeys.yaml
          plan: tracking/tracking-plan.yaml
          base-url: ${{ env.PREVIEW_URL }}   # e.g. the preview deployment of this PR
          fail-on: error                     # or warning / never
          gtm-container: tracking/gtm-container.json   # optional: root cause for each failure
```

The action installs TagProof and the browsers, writes the Markdown summary to the job page, keeps **one** PR comment up to date with the findings, and sets the outputs `passed`, `status`, `errors`, `warnings` and `report`. A result of `incomplete` fails the job too, unless `fail-on` is `never`. Journeys that place an order are left out unless you set `allow-orders: 'true'`; then **every** run of the workflow places one order, so use it only on a shop meant for that. Upload the `tagproof-report/` folder with `actions/upload-artifact` to keep the HTML report.

Other CI systems: run `node dist/cli.js run ...` and publish `junit.xml`. Each journey step becomes a test case, so tracking failures show up next to your other test results. Add a nightly run as well: tag manager changes and vendor script updates break tracking without any code change.

## As a service: scheduled scans, history and alerts

A one-off scan tells you tracking works today. `tagproof-server` keeps checking: hourly on production, after every deploy on staging, and alerts when something new breaks.

![Scan history](docs/images/server-project.png)

```bash
npm ci && npm run build                     # the scanner the service runs
cd server && go build -o tagproof-server ./cmd/tagproof-server
TAGPROOF_API_TOKEN=change-me ./tagproof-server -cli ../dist/cli.js -data ./tagproof-data
# or: docker build -t tagproof . && docker run -p 8080:8080 -e TAGPROOF_API_TOKEN=change-me -v tagproof-data:/data tagproof
```

Open `http://localhost:8080`, sign in with the token (tick *keep me signed in* to stay signed in for 30 days on that device) and click **New project**: name, site URL, devices, the two YAML files (paste, upload, or start from the built-in starter), a schedule and where alerts go (email, Slack or any webhook). Both files are checked when you save, and errors point to the line to fix.

![Projects overview](docs/images/server-overview.png)

![Sign in](docs/images/server-login.png)

**Which check do I need?** *New* (`/start`) offers four: a website audit, a test run before a release, real orders against what a tool recorded, and a daily check. Each says what you have to give, what it checks and what it leaves out. A daily check starts only after you tick that you have read the audit it will be compared with.

**Say what must be tracked, without writing files.** From a finished audit, *Set requirements* asks four things: which GA4 property, which actions GA4 must report and with what, what may happen before a visitor accepts cookies, and whether the purchase may be tested. Nothing is ticked for you: what the audit saw is shown next to each action, but a site that sends the wrong thing is not a requirement. You read the result in plain words, change it, and approve it; only then a project exists. A purchase is included only after you write down who allowed it and how to get from the checkout to the thank-you page. An order is placed only when you press *Run and place one test order*, never by a schedule, a deploy or a change of the site, and such a project has no daily schedule. You also choose the devices. A requirement no visit can get to is named before you approve, and keeps every scan at *Not fully checked* until it can be checked. Card fields inside a payment provider's frame cannot be filled in.

**Audits in the service.** Type an address on the first page and watch the audit run. The audit looks for a product in stock by itself; *Choose the product yourself* takes the address of another one on the same site. The result page lists what to fix in order, and offers three things: a PDF, a **share link** that shows only that report (it works for 7, 30 or 90 days, and you can turn it off any time), and **Check daily**, which makes a project from the audit so its visits (cookie choice, other tools and tracking cookies included, product, cart, checkout, contact page and phone tap) are repeated every morning with history and alerts. It asks who to tell when something breaks: an email address or a Slack link, with a button to send a test. No order is placed in the daily check, so mistakes in the purchase itself need [a journey with a test order](#the-two-files). The look at the site's other pages is not part of it either; run the audit again, or `tagproof crawl`, for that. Put your own name and logo on the reports under *Audits*. For your own site, tick *send one test enquiry* to have the contact form tried for real.

**A demo without an account.** `/demo` walks a visitor through all three parts on a sample shop: the audit report, the daily check with its alert, and real orders against GA4 and Meta. It says what each part needs and what it cannot see. It is read-only, shows nothing of your projects and works on every server. The report and scans in it are real runs on the demo shop; the dates and the orders are made up and labelled so (`node scripts/demo-data.mjs` makes them again).

**A public audit page.** Start the server with `-public-audit` and anyone can type an address at `/audit`, without an account, and gets a private link to the report. Meant for agencies that offer a free check. Each visitor can start 5 audits an hour, 20 can wait at once, private network addresses are always refused, and these reports are deleted after 30 days. Under the report, a visitor can **ask for daily checks**: they leave an email address, you see the request under *Audits* (and get a message if `TAGPROOF_NOTIFY` is set) and start the checks with one click. Nothing starts without you, and TagProof does not check that the visitor owns the site. Behind a reverse proxy add `-trust-proxy` so the limit counts visitors and not the proxy.

**Hosting it for strangers.** People will type addresses of slow, broken and hostile sites. What the service does about it:

- A page that never stops its scripts, opens window after window, sends requests without end or eats memory is closed, and the visitor reads why. A slow site gets a report about what was seen within about 5 minutes; after 8 minutes an audit is stopped in any case.
- Browsers reach the internet only through a proxy that refuses private addresses, also after a redirect or a DNS change, in audits and in scheduled scans alike. They get none of the settings of the server: no token, no mail password, no other variable of the host.
- An audit or scan interrupted by a restart runs again by itself, once. The audit sends no second test enquiry, and a scan that was allowed to place a test order is not repeated.
- Audits wait in a queue, so many visitors make the wait longer, not the pages slower. The visitor sees the place in the queue and about how long it takes, then what is known so far. A site that was checked in the last 30 minutes is not visited again: the next visitor gets a private copy of that report, with a link to ask for a new check. The size of a shop hardly matters, because a sample of pages is visited.

What is left to you: put a reverse proxy with HTTPS in front, and give the container limits. In our tests one audit used 0.5 to 1 GB of memory, and a page made to be huge up to 3 GB, so plan about 3 GB for each `-audit-workers`:

```bash
docker run -d --init --memory 4g --pids-limit 2048 --shm-size 1g --cap-drop ALL --security-opt no-new-privileges \
  --restart unless-stopped -p 127.0.0.1:8080:8080 \
  -e TAGPROOF_API_TOKEN=change-me -e TAGPROOF_PUBLIC_AUDIT=1 -e TAGPROOF_TRUST_PROXY=1 \
  -v tagproof-data:/data tagproof tagproof-server -public-url https://audit.example.com
```

Does your host give the server an address nobody can remember? `deploy/front` is a Cloudflare Worker (free plan) that shows it under another one. Give both the same `TAGPROOF_FRONT_SECRET` (32 characters or more) and set `-public-url` to the new address; people with the old address are sent there.

Audits also turn on Chromium's own sandbox where the system allows it. Docker's default rules do not; add `--security-opt seccomp=seccomp_profile.json` with the [profile from Playwright](https://playwright.dev/docs/docker) to allow it.

Or create projects from scripts with the API, from the same two YAML files:

```bash
curl -X POST localhost:8080/api/projects -H "Authorization: Bearer change-me" -H "Content-Type: application/json" -d @- <<JSON
{ "name": "Shop (production)",
  "base_url": "https://shop.example.com",
  "journeys": $(jq -Rs . < journeys.yaml),
  "plan": $(jq -Rs . < tracking-plan.yaml),
  "schedule": "0 6 * * *",
  "timezone": "Europe/Berlin",
  "webhook_url": "https://hooks.slack.com/services/..." }
JSON
```

The response includes a `deploy_url`. Call it from your deploy pipeline (`curl -X POST <deploy_url> -d '{"ref":"v1.4.2"}'`) to scan right after each release. That URL carries its own secret, so CI never needs the admin token.

What the service does:

- **Queue and workers.** Each worker runs one scan at a time, with real browsers. A scan that has to wait says how many come first and about how long that takes. How many workers a machine can take: [speed and memory](docs/performance.md). Deploy bursts are coalesced: if a scan is already waiting, a second webhook joins it instead of queueing a duplicate.
- **Schedules in your time zone.** Every hour, every six hours, daily, on weekdays or weekly at a time you choose, or a cron expression, read in the time zone of the project. Six in the morning stays six when summer time begins or ends; a time that the change skips runs right after it, one that comes twice runs once. What fell due while the server was down runs once when it is back. The project page shows the next three runs.
- **Wait, pause, cancel.** A project can wait some minutes after a deploy, for caches; more deploys in that time give one scan. *Pause* stops everything that starts by itself (schedule, deploys, changes on the site, reconciliation) until you press *Resume*, and what was missed is not made up for. A scan that waits or runs can be cancelled: its browsers are closed, no alert is sent, and the next scan is compared with the last one that finished.
- **Progress and recovery.** While an audit or a scan runs, its page shows what is done, what runs now and what comes next, and moves on without a reload. Close it, reload it or open it on another device: it is the same check. Pressing the button twice gives one check, not two. When the server restarts, an interrupted check begins again by itself, once; when a check stops, the page says where, why and how to try again. On the command line, `tagproof run --progress-json` prints the same parts as JSON lines.
- **Keyboard and small screens.** Every page can be used without a mouse, at 200% zoom and on a phone. `scripts/test-access-ui.mjs` checks that on each change; a test with a screen reader is still to be done.
- **Check again.** After a repair, press *Check again* on an audit, or run `tagproof audit shop.example.com --compare old/audit.json`. The same product and pages are visited, and the report says what is fixed, still there, new, or cannot be compared, and why. Gone is not the same as fixed: when a step was blocked, another product was used, or the tool sent nothing at all, the ticket stays open. Scans of a project follow the same rule, also when its website, devices, journeys or plan were changed in between. Visitors of the public page get it through *Check this site again* under their report.
- **Tickets.** *Copy issue* on any finding of an audit or a scan gives a text that stands alone: expected, actual, where, steps to repeat, how to fix, and when to close it. Email addresses, phone numbers and keys are masked. The same text is in `audit.json` (`ticket`).
- **Is the server itself well?** *This server* (from *About*, or `GET /api/health` for your own monitoring) shows how many scans, audits and reconciliations came to a result, how long they waited in the queue and took (middle and p95), the processor time and the most memory of a run with its browsers, and what is running and waiting. Each way to fail (took too long, the scanner broke off, not stored, the server stopped, settings not usable, site not reached) comes with what to do. What the scans found on the websites is counted apart: a scan with ten tracking errors is a run that worked. A run that never comes back is given up after its time limit, so that it does not keep a project from being checked, and the first page warns when the server does not do its work.
- **What a report does not show.** Email addresses, phone numbers, passwords, keys, login cookies, everything typed into forms, and fields that name a person (`first_name`, `user.email`, `ud[em]`) are masked in reports, tickets, logs and alerts, and covered in screenshots when detected. Public visitor audits omit screenshots. Shared audit HTML leaves out visit images, including in old reports. For local audits use `--no-screenshots` to omit them too. Other captures hide media such as images and canvases. Review them before sharing. Revoke old links and rerun if earlier reports contain sensitive images. The finding still says that the data was sent, to which tool and in which field. `journeys.yaml` keeps what the visits need, so keep that file to yourself; it says so when an address in it contains a key. What is not recognised is listed in [docs/verification.md](docs/verification.md).
- **History and diff.** Every finding has a stable fingerprint (journey, device, rule and what it is about, never values), so each scan shows what is **new**, **fixed** and **still open** since the previous one.
- **Scan when GTM or the theme changes.** One switch per project (`watch_changes` in the API; on for projects made from an audit). The service reads the public page every 15 minutes. When a new Google Tag Manager version or another Shopify theme is live in two checks in a row, it scans and the alert names the change. No access to Google or Shopify is needed. Edits inside the same theme and changes in other tools are not seen, and a site that refuses automated visits cannot be watched.
- **What is checked, approved by a person.** Each project has a page that says in words what the site must send: every event, with which values, to which id, on which devices, after which cookie choice, and what is *not* checked. Somebody reads it and approves it. Any change of the site, devices, plan or journeys makes a new version that needs a new approval; the page shows what changed since the approved one, in words and line by line, and an earlier version can be restored. A scan names the version it was compared with. Scans also run without an approval: it is a record, not a lock. On the command line: `tagproof describe -p tracking-plan.yaml -j journeys.yaml`.
- **Plan upgrades.** *Look for new checks* on a project audits the site again and proposes the checks its plan does not have yet, line by line. It only adds: your own rules, comments and steps stay, and so does everything you took out. Project, schedule, recipients and history are not touched, nothing is written before you agree, and the earlier files can be restored. On the command line: `tagproof upgrade-plan -j journeys.yaml -p tracking-plan.yaml --from new-audit/` (`--write` to apply).
- **Problems over time.** The *Problems* page of a project lists what is open, since which scan and in how many it was seen, and what is gone. A problem is one rule in one step of one journey on one device. It counts as *fixed* only when a later scan with the same settings did the same visit to the end and no longer saw it. A scan that stopped before that step, left out the test order or got no event at all proves nothing, so the problem stays open and says why. When the settings of the project were changed in between, it is *closed*, not fixed.
- **Alerts on change, not on every run.** A message goes out when a problem opens, when it is fixed, or when a scan cannot run: once each, not every hour while a known bug stays open, and not again after a scan that could not look. A problem that comes back within a week is told once more; after that it needs three clean scans in a row to end, so an unsteady one does not fill your channel. After a deploy or another named change, the alert says which one the scan followed. The JSON payload has a `text` field, so Slack incoming webhooks work as they are.
- **Alerts that arrive.** A message is stored together with the result of the scan before it is sent, one for each recipient. When a recipient refuses it or does not answer, it is tried six times within nine hours, in order, and the others get theirs meanwhile. After that the project page says who is not reached and why, and *Messages* has a button to send it again. A restart in between loses nothing. In rare cases (the server is killed after a webhook took the message and before that was noted) one arrives twice: both carry the same `delivery_id`, and emails the same Message-ID.
- **Who is told.** The *Alerts* page of a project lists the recipients with the state of the last message to each. Add one, put another webhook in its place, take one off, or send a test to a single one. The test goes the way a real alert goes, and the page says *on its way*, *accepted* or *not delivered* with the answer of the other side. Accepted is not read: look in the mailbox or channel once. Each email has a link (and the header for the button of the mail program) with which its reader ends the messages of that project without an account; you see it on the page, and only they can start them again.
- **Alerts by email.** Give the server an outgoing mail account (`TAGPROOF_SMTP_HOST`, see the settings below) and each project can send its alerts to up to five addresses, next to or instead of the webhook (`alert_email` in the API). A password is only sent over an encrypted connection.
- **Event volumes per scan** are stored for trends (`GET /api/projects/{id}/trend`).
- **Web UI** to create and edit projects without touching the API: an overview with each project's gate and history, a project page that says in one sentence whether the release is blocked and what to open, with the latest real-data coverage, and a scan page that answers first: the verdict, the three kinds of problem to **fix first** with a plain *how to fix*, a sheet with a square for each step on each device, black when every tool was told once and in colour when a tool was told too early, twice or not at all, the release checks as a list, then every problem as a collapsed row (plain title, tools, count) that opens on the examples and the fix. The per-journey × tool matrix and the change per check since the baseline scan sit under *More detail*. New projects start from a working template (no YAML to write first) and can be created and scanned in one click. Light and dark themes (follows the system, or pick one with the switch in the header; the choice is kept in a cookie), works on a phone, fonts self-hosted, no external scripts (strict CSP), and form posts are protected against cross-site requests. The design system is described in [docs/ui/DESIGN.md](docs/ui/DESIGN.md), and the research behind it in [docs/ui/research.md](docs/ui/research.md).
- **Clients and teams.** Each client or team gets a workspace: its own shops, reports, keys, people and history, with the roles viewer, analyst and owner. A viewer, usually the client, reads in plain words what is wrong with the shop and what that means; *See it as your client* on a project shows you the same page first. Nobody sees anything of another one. Optional: alone, you sign in with the token of the server and need no account. How it works, what it does not protect against, and when to use a second server: [docs/workspaces.md](docs/workspaces.md).
- **Create an account.** Start the server with `-signup` and people make their own account at `/signup`: email, website, a link in the mail, a password. They get a workspace of their own and the first report. Off by default; [what strangers can and cannot do](docs/workspaces.md#let-people-sign-up-by-themselves).
- **Sign in and out.** With an account (email and password, an HttpOnly session that ends on the server too) or with the token of the server, which is never stored in the browser. 12 hours, or 30 days with *keep me signed in*. Five wrong tries lock the sign-in for a minute. Scripts use an API token of a workspace, or the token of the server, as Bearer header.
- **What needs you first.** The list of projects begins with new problems, then checks that do not run, shops nobody has checked, and problems you know about. The API says the same in `attention`.
- **A second shop with the same rules.** *Another shop like this* takes over what must be tracked, not what belongs to the first shop: its address, GA4 and ad accounts, what is typed into forms, alert addresses, keys and the permission to order stay behind, and the page lists each of them.
- **On a server of your own.** One command sets up Ubuntu with HTTPS and a backup every night: [docs/hosting.md](docs/hosting.md), with the steps for Google Cloud.
- **Backup, upgrade and the way back.** `tagproof-server backup`, `check-backup`, `restore` and `upgrade -dry-run`. A new version tries the change of the database on a copy, counts every row before and after, and keeps the copy: [docs/pilots.md](docs/pilots.md#back-up-restore-upgrade-go-back). What to do when something breaks, and how to end the service for a client: [docs/operations.md](docs/operations.md).

![Diff against the previous scan](docs/images/server-scan-diff.png)

What a viewer, usually the client, sees of the same shop:

![A project as the client sees it](docs/images/server-client.png)

| Endpoint | |
|---|---|
| `POST /api/audits` `{"url": "shop.example.com"}` | start an audit; `"product": "shop.example.com/products/shirt"` picks the product for the cart; `"test_lead": true` sends one test enquiry through the contact form (your own site only) |
| `POST /api/audits/{id}/recheck` | audit the site again and compare; `compared` in the new audit has `fixed`, `open`, `fresh` and `unsure` (with `why`). 409 while the audit has not finished; asked twice, it is one audit |
| `GET/POST /api/workspaces` `{"name": "Acme"}` | list or make workspaces, with the token of the server. That token works in the first workspace unless the header `X-TagProof-Workspace: 2` names another one; an API token of a workspace works in its own only |
| `GET /api/audits`, `GET/DELETE /api/audits/{id}` | list; progress, areas and findings of one. `parts` lists what the audit is doing, what is done, what comes next and where it stopped. In a finding, `seen` lists the steps where it was seen |
| `GET /api/audits/{id}/files/{file}` | `audit.html`, `summary.pdf`, `audit.pdf`, `audit.json`, `audit.md`, `journeys.yaml`, `tracking-plan.yaml` |
| `PUT /api/audits/{id}/share` `{"shared": true, "days": 7}` | turn the share link on (1 to 90 days, 30 when `days` is left out) or off. With `days` a link that works gets a new end; one that has ended is replaced |
| `POST /api/audits/{id}/monitor` `{"approved": true}` | make a project that repeats the audit's checks daily, starting with a scan now. `approved` says that a person has read the report, which later checks are compared with (400 without it); `"alert_to": "you@example.com"` (or a webhook URL) says who is told, `"timezone"` where 06:00 is |
| `GET/POST /api/projects`, `GET/PUT/DELETE /api/projects/{id}` | manage projects (plan and journeys are validated on save). Deleting one also deletes its reports, pictures and order files; `?audits=1` also the audits it was made from |
| `GET/POST/DELETE /api/projects/{id}/plan-upgrade` | the proposed new checks; audit the site again to get some; forget them |
| `POST /api/projects/{id}/plan-upgrade/apply` `{"reviewed": "…"}` | use the proposal you read (`reviewed` comes with it; 409 when the plan has changed since) |
| `GET /api/projects/{id}/baseline`, `POST …/baseline/approve` `{"reviewed": "…", "approved_by": "…"}` | what is checked, in words, with the changes since the last approval; approve exactly that list |
| `GET /api/projects/{id}/plan-versions`, `POST …/plan-versions/{version}/restore` `{"reviewed": "…"}` | the earlier versions of what is checked; go back to one |
| `POST /api/projects/{id}/scans` | queue a scan now; `{"ref": "GTM version 42"}` names the change it follows, `{"allow_orders": true}` lets this one scan place one test order. It needs an `Idempotency-Key` header with a new value for each order you allow; the same value sent again returns the same scan |
| `GET /api/projects/{id}/scans`, `GET /api/scans/{id}[?against={id}]` | history, findings and diff; `where` names the step, the cookie choice, the page and the time of a finding |
| `GET /api/health?days=7` | how the server is doing (1, 7 or 30 days): `ok`, numbers for each kind of run, what is `running` and `waiting`, and `advice` |
| `GET /api/incidents` | the open problems of all projects |
| `PUT …/incidents/{incident}/assignee`, `POST …/incidents/{incident}/notes`, `DELETE …/notes/{note}`, the same under `/api/audits/{id}` | who looks after it: `{"email":"…"}`, or `{}` for nobody. A private note: `{"text":"…"}`. [Only the team sees them](docs/workspaces.md#share-the-work) |
| `PUT /api/audits/{id}/approval` | `{"approved":true}`: somebody read the report and it can go out |
| `GET /api/projects/{id}/incidents` | the problems that are `open` and the last 100 that `ended` (`fixed` or `closed`), with the scan that saw each first and last |
| `POST /api/projects/{id}/alerts/test` | queue a test message to each recipient (202); its outcome is in `messages` (409 when nobody is told) |
| `GET /api/projects/{id}/messages` | the last 200 alerts: to whom, `state` (`queued`, `sending`, `sent`, `failed`, `dropped`), `attempts`, the last `error`. `sent` means that the mail server or webhook accepted it |
| `POST /api/projects/{id}/messages/{message}/resend` | send a `failed` one again (409 for any other) |
| `GET /api/projects/{id}/preset?site=https://second.example` | the files of a project as the start for another shop, with `left_out` and `look_at`. Send them to `POST /api/projects` when they fit |
| `GET /api/projects/{id}/trend` | errors, warnings, hits and event volumes per scan |
| `POST /api/scans/{id}/cancel` | stop a scan that waits or runs; its `status` becomes `cancelled`. 409 when it has ended |
| `POST /api/projects/{id}/pause`, `POST …/resume` | stop and start what runs by itself; `paused_at` and `next_run_at` say how it stands |
| `POST /hooks/deploy/{token}` | deploy webhook (per-project secret). With `deploy_delay` (minutes, in the project) the scan has a `not_before`. While the project is paused the answer is 200 with `"paused": true` and no scan |
| `GET/PUT /api/projects/{id}/recon` | reconciliation sources (file or URL per slot), exclusions, ratios, window and schedule |
| `PUT /api/projects/{id}/recon/files/{slot}[?filename=…&run=1]` | upload a source file (`orders`, `daily`, `tracked-<tool>`) and optionally queue a run |
| `POST /api/projects/{id}/recon/runs`, `GET /api/projects/{id}/recon/runs`, `GET /api/recon-runs/{id}` | queue a reconciliation, history, one run with its findings and incidents |

Settings: `-addr` (default `127.0.0.1:8080`), `-data`, `-cli`, `-workers`, `-scan-timeout`, `-public-url` (for links in alerts), `-signup` (let people make accounts), `-recon-allow-private` (let reconciliation fetch source URLs on private addresses), `-audit-workers`, `-audit-allow-private` (signed-in users may audit, scan and watch sites on localhost and private networks; without it every browser of the server is kept to public addresses, also after a redirect), `-public-audit`, `-trust-proxy`, `-keep-days` (or `TAGPROOF_KEEP_DAYS`: delete results and uploaded order files after this many days; 0, the default, keeps them), and `TAGPROOF_API_TOKEN` (Bearer for the API, the sign-in token for the UI). The server refuses to listen on a non-local address without a token. Storage is a single SQLite file, and only one server can use a data directory at a time. Working for several clients? Give each a [workspace](docs/workspaces.md) or a [server of its own](docs/pilots.md).

For email alerts, set these environment variables (any provider with SMTP works; use an app password, not your own):

| Variable | |
|---|---|
| `TAGPROOF_SMTP_HOST` | mail server, for example `smtp.example.com`; without it, email is off |
| `TAGPROOF_SMTP_PORT` | `587` (default, STARTTLS) or `465` (TLS) |
| `TAGPROOF_SMTP_USER`, `TAGPROOF_SMTP_PASSWORD` | sign-in |
| `TAGPROOF_SMTP_FROM` | sender, for example `TagProof <alerts@example.com>`; default is the user |

Some hosts close the mail ports. There a message can leave over HTTPS, through a script in a Gmail account of its own (free, 100 recipients a day; the steps are in `deploy/gmail-relay.gs`):

| Variable | Meaning |
| --- | --- |
| `TAGPROOF_MAIL_URL` | the https address of the script; used in place of `TAGPROOF_SMTP_HOST` |
| `TAGPROOF_MAIL_SECRET` | the same secret as in the script, 16 characters or more |
| `TAGPROOF_NOTIFY` | who is told when a visitor asks for daily checks: email addresses or a webhook URL |

`TAGPROOF_SECRET_KEY` (at least 32 random characters) encrypts the keys of connected shops and GA4 properties. Without it the server makes `secret.key` in the data directory: [docs/connections.md](docs/connections.md#keys).

To let people sign in to TagProof itself with **Continue with Google**, make an OAuth client of the type *Web application* with the redirect address `https://your-server/login/google/back` and set `TAGPROOF_LOGIN_GOOGLE_ID` and `TAGPROOF_LOGIN_GOOGLE_SECRET`. Google proves the address, so with `-signup` no mail server is needed. It asks only for the address of the account; keep it in another Google project than the one for Google Analytics below, which asks for more.

To let people connect with *Sign in with Google* and a Shopify app instead of keys they make, register both once and set `TAGPROOF_GOOGLE_CLIENT_ID`, `TAGPROOF_GOOGLE_CLIENT_SECRET`, `TAGPROOF_SHOPIFY_CLIENT_ID`, `TAGPROOF_SHOPIFY_CLIENT_SECRET` and `TAGPROOF_CONTACT`: [docs/connections.md](docs/connections.md#set-it-up-on-your-server). TagProof has no reviewed app of its own yet: [what a review needs](docs/platform-review.md). What a server stores is on its page `/privacy`.

## How much data does tracking lose? Reconciliation

Test journeys prove the tags work for one scripted customer. Real customers use Safari with tracking protection, ad blockers, cookie banners, and the occasional broken deploy. `tagproof-recon` measures the loss on real data: it joins your orders with the purchases each tool recorded, and finds unusual days in event volumes.

```bash
cd server && go build -o tagproof-recon ./cmd/tagproof-recon
# orders.csv: Shopify / WooCommerce export, or any CSV with id, date, total
# ga4_export.jsonl: GA4 BigQuery export; other tools: CSV with transaction_id, value, currency, timestamp;
# GA4 Data API rows work too: transactionId, date, ecommercePurchases, purchaseRevenue (without the count, repeats cannot be told)
./tagproof-recon report --orders orders.csv \
  --tracked ga4=ga4_export.jsonl --tracked meta=meta_purchases.csv --out recon-report
./tagproof-recon demo --out recon-demo   # sample shop with known problems, no data needed
```

![Reconciliation summary](docs/images/recon-summary.png)

What it reports, per tool:

- **Coverage:** the share of orders the tool has a purchase for, and how its denominator came about: orders in the file, less cancelled, refunded and test orders, less orders not placed on the website, less orders so recent that the tool may still be working on them (48 hours for GA4 reports, 72 for the BigQuery export), less days the file does not cover. An order without a purchase is a gap in tracking, never "lost revenue": the shop has the money.
- **Order by order:** every number leads to its orders: the shortened id, the line in your own file, and the reason. They are sorted into *to look at*, *not clear* (the data does not say enough) and *explained*.
- **Since the last run:** in the service, orders are followed from one run to the next: received after all, waited then and judged now, cancelled since, or no longer in the data.
- **Repeats:** orders received more than once, and what they add if the tool counts them again. The GA4 BigQuery export holds every event; GA4's own reports normally keep one purchase per `transaction_id` and user.
- **Wrong amounts:** GA4 defines `value` without shipping and tax, ad tools usually get the order total, so with a *Subtotal* column in the orders file each tool is compared with the amount most of its purchases agree with, and the report says which. If most agree with none (a report converted to another currency, cents instead of dollars), that is said once instead of calling every order wrong. Partly refunded orders are explained as such.
- **Unknown and missing ids:** purchases matching no order, and purchases without an id. If a file has no usable ids, the comparison per order is locked and says what to change; amounts and times are never used to guess.
- **Currencies and time zones:** sums are kept per currency. If the times of the two files are hours apart, the report says so and compares days with that difference taken out.
- **Where:** the same by device, browser, channel and day. A segment is flagged only when its 95% Wilson interval lies entirely below the tool's overall rate, and a low segment is marked *explained by* another dimension when its mix there predicts its rate (mobile is low only because most mobile orders come from Safari). So the report names the cause, not every symptom.
- **Where to look first:** the runs of days and the places with more missing orders than elsewhere, the largest first: how many orders, their value, since when, on which device most of them are, and which lines of your file to follow. In the service the deploys and new problems that TagProof saw around the first day stand next to it. That is a hint, not a proof.

![Coverage by browser](docs/images/recon-segments.png)

**Unusual days.** Daily event counts (from the GA4 export, or a `date,event,count` CSV) and funnel ratios such as `purchase / begin_checkout` are compared with the same weekday of the previous four weeks. The expected value is corrected for growth, and the spread comes from out-of-sample errors. A day is flagged alone beyond 5 robust standard deviations; three days in a row outside the usual range (±2.5) are flagged together. Ratios matter: a purchase tag broken on mobile for three days barely shows in daily purchases (daily noise is ~15%), but is obvious in purchases per checkout.

![Incident](docs/images/recon-incident.png)

**Connected.** On the *Real data* tab a project can also read the orders of Shopify and the purchases of GA4 by itself, every six hours, with a key that can only read. Days that are not loaded are listed as such and never count as lost orders. This is tested against simulated answers and has not been used with a real shop yet: [docs/connections.md](docs/connections.md).

**Do not take our word for it.** `python scripts/check-recon.py orders.csv ga4.csv recon-report/report.json` works the same numbers out again in SQL, without any code of TagProof, and names every line where the two disagree.

What each field means in Shopify, GA4 and Meta, and the rules of the comparison, are in [docs/reconciliation-data.md](docs/reconciliation-data.md).

Column names are matched loosely (`Name`/`order_id`/`id`, `Total`/`revenue`/`value`, `Created at`/`date`...). Shopify's one-row-per-line-item exports, `#1001` vs `1001` ids, tags that send Shopify's long `Id` instead of the order name, reports downloaded from GA4 with their heading and total row, files saved by a spreadsheet program (semicolons, tabs, UTF-16), `1.234,50` amounts and BigQuery's string-encoded integers are handled. A line that cannot be read is named with its number and column, and the file is refused rather than counted without it. The demo generator plants known problems: Safari loss, a three-day mobile outage, shipping included in the GA4 value of email orders, 3% repeated purchases, test purchases and a bot spike. Tests require every one of them to be found, and, across 40 generated shops, no more than 3 false alarms in ~10,000 judged days.

**Step by step.** *Import the two files* on the *Real data* tab of a project says where to get each file (Shopify, WooCommerce, GA4, others), shows which column was taken for what and the first rows as they are read, and lists lines that cannot be read with their number. You can choose other columns, and the time zone if the file does not name one. Before anything is compared it says whether the files share the same days. Names, emails, phone numbers and addresses in the export are not stored; the preview lists what is kept.

**Inside the service.** The same tab takes one orders file and one file per tool without the steps, or URLs the service fetches on each run (a signed BigQuery export link, a shop API endpoint; only http(s), redirects limited, private and loopback addresses refused unless `-recon-allow-private`, query strings hidden in logs and errors). Runs are scheduled like scans (or queued from the page, the API, or a pipeline after the nightly export) and keep the full HTML/JSON report. The page shows the share of orders each tool received with its confidence interval, and the problems in the real data, marked *new* against the previous run. Every finding and unusual period has a fingerprint, so the webhook fires only for what is new: an incident that is still recent, or a serious finding that appears or gets worse. A failing source alerts once, not on every run.

```bash
# after the nightly export: replace the orders file and queue a run
curl -X PUT "localhost:8080/api/projects/1/recon/files/orders?filename=orders.csv&run=1" \
  -H "Authorization: Bearer change-me" --data-binary @orders.csv
```

## How it works

![Journey timeline](docs/images/report-timeline.png)

1. **Capture.** Playwright intercepts requests to GA4 (`/g/collect`, including server-side GTM on custom domains), the Meta Pixel (`facebook.com/tr`), the TikTok Pixel (`analytics.tiktok.com/api/v2/pixel`, JSON, batched or single) and Google Ads (`/pagead/conversion/<id>/` and remarketing pings). For Google Ads the plan's `event` is the conversion label from `send_to: AW-<id>/<label>`. An init script wraps `dataLayer.push` before any page script runs, even if the page replaces `window.dataLayer`.
2. **Decode.** GA4's wire format is unpacked: batched POST bodies (one event per line), `ep.`/`epn.` params, `pr1…` item strings (with custom item params), and the Consent Mode signal `gcs`. Meta's `cd[...]` custom data, `eid` and hashed user data are read the same way.
3. **Attribute.** Every hit is tied to the journey step that caused it and to the cookie choice the user had made at that moment.
4. **Server side** (with `--server-sink`). Backend calls to the Conversions API, Measurement Protocol and Events API are received by a local sink, attached to the step that was running, and paired with the browser hits by event name and id.
5. **Check.** Rules run per step (expectations, page values, cross-tool agreement), per hit (schema, PII, consent) and per run (duplicate orders, coverage). Repeats of one problem are merged into a single finding with a count.

## Project layout

```
src/parsers/   GA4, Meta, TikTok and Google Ads wire-format decoders
src/runner.ts  Playwright journeys, request capture, dataLayer hook
src/rules/     journey, schema, privacy/consent and consistency checks
src/report/    HTML, Markdown and JUnit output
src/gtm/       GTM container model, tag classifier, static analysis, data model + trigger simulator, root cause
src/server/    sink for server-side events (Meta CAPI, GA4 MP, TikTok Events API)
src/audit/     zero-setup audit: consent banner and shop discovery, findings in plain words, report, monitoring files
src/crawl/     site crawl: sitemap + link discovery, template sampling, tag library detection, site-wide checks
server/        Go: tagproof-server (API, queue, workers, scheduler, diff, alerts, web UI, SQLite)
               and tagproof-recon (orders vs tracking reconciliation, anomaly detection, demo data)
extension/     Chrome extension (its code: src/extension/, built by scripts/build-extension.mjs)
wordpress/     WordPress / WooCommerce plugin (scripts/test-wordpress.mjs runs it in a real WordPress)
n8n/           workflows for n8n (scripts/test-n8n.mjs runs them in a real n8n, outside services simulated)
action.yml     GitHub Action
demo-shop/     offline demo store with twelve switchable tracking bugs, and a GTM mode (minigtm.js runs a container)
examples/      tracking plan, journeys and GTM containers (broken / fixed) for the demo store
test/          unit tests and end-to-end tests against the demo store
               test/control: pages with answers written first (scripts/control-set.mjs)
               (server: go test ./... ; TAGPROOF_E2E=1 runs the Go worker against the real scanner)
docs/          design notes, roadmap, and what is verified (scripts/docs-images.mjs takes the pictures again)
```

## Roadmap

See [docs/design.md](docs/design.md). Done: scanner (GA4, Meta, TikTok, Google Ads, dataLayer), GTM container audit, GTM trigger simulation with root cause for failed journeys, site-wide crawl audit, browser vs server (CAPI / Measurement Protocol / Events API) deduplication in the CLI and the service, GitHub Action, service with history and alerts, reconciliation and anomaly detection. Done too: reconciliation and incidents inside the service (uploads or URL sources, schedules, alerts on new problems), audit from an address in the CLI and the service with an optional public page, Chrome extension, WordPress plugin. Done as well: orders from Shopify and figures from GA4 through their APIs ([connections](docs/connections.md)). Next: the reviews by Google and Shopify that this needs for the public, coverage per segment over time, and more vendors (LinkedIn Insight, Pinterest, Snap).

## License

MIT
