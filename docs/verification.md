# What is verified, and what is not

This page is for people who want to check TagProof before they trust it. It says what it is built for, which test stands
behind each promise, and where it is known to be wrong or blind. Last updated: 26 December 2026.

- [Scope](#scope)
- [Control set: answers written first](#control-set-answers-written-first)
- [Every claim and its test](#every-claim-and-its-test)
- [Known limits](#known-limits)
- [Test runs](#test-runs)
- [Repeat it yourself](#repeat-it-yourself)

## Scope

The first version is about **one job: does a web shop tell GA4 the truth about its orders?** Meta, TikTok and Google Ads
are decoded and compared on the way.

| | Audit from an address | Journey with a test order | Orders against exports |
|---|---|---|---|
| **What it needs** | the address | two files written once, and a shop where a test order is allowed | an orders export and the purchases a tool recorded |
| **Cookie choice: refuse, accept, not answered** | yes | yes, as written in the journey | no |
| **Product, cart, start of checkout** | yes | yes | no |
| **Purchase: sent, once, right value** | **no**, it never buys | yes | no: it says what arrived, not why |
| **Real customers** | no | no | yes |
| **Computer** | Chromium | Chromium, WebKit, Firefox | any, from the export |
| **Phone** | emulated Android (Chromium); emulated iPhone (WebKit) with `-d` | the same | any, from the export |

Phones are emulated: screen, touch and browser engine, not a real device, and not iOS itself.

| Platform | Audit up to the checkout | Purchase |
|---|---|---|
| Shopify | tested on test sites that copy its pages, and on public storefronts | two test orders on our own development store, see [below](#shopify-what-two-test-orders-show); no merchant's store yet |
| WooCommerce | tested on test sites and, for the plugin, in a real WordPress; no real WooCommerce order yet | not yet tested |
| Haravan, headless and custom shops | tested on test sites and public storefronts | only where a journey is written |
| Apps, tills, marketplaces | out of scope | out of scope |

### Shopify: what two test orders show

Two orders placed by hand on 25 and 26 December 2026, on our own development store with a GA4 custom pixel: one with
*Buy now*, one through *Add to cart*.

| Layer | State |
|---|---|
| Custom pixel in Shopify's sandbox, up to the cart | checked with TagProof, desktop and emulated Android |
| From product to purchase in the browser | second order: `view_item`, `add_to_cart`, `begin_checkout` and `purchase`, each once, with the same value |
| Purchase request in the browser | seen once per order: order id, value without shipping, shipping, tax, currency and item as expected. Noted by a small recorder, not by a TagProof journey |
| Same orders in the Shopify admin | id, goods, shipping and total compared by hand; they agree |
| Reloading the thank-you page | second order: no other purchase in the 75 seconds after it. Shopify moved on to its order page after three seconds |
| Google's answer to the request | the HTTP response was not recorded. The separate Transactions export below confirms both purchases |
| What GA4 reports | 29 December: its *Transactions* report, downloaded as a file for 1 to 28 December, lists both orders once each, with the value the browser sent |
| The same orders three ways | the file, the GA4 Data API and the orders from the Shopify Admin API agree: two of two received, none missing, repeated or with another value (table below) |
| Whether GA4 removes repeats | not checked: no purchase was sent twice |
| Sign-in with Google, Shopify app | built, tried only against simulated answers |
| Google & YouTube app | not tested |
| A merchant's live store | not tested |

The two orders, with their numbers left out:

| Order | Goods in the shop | Purchase in the browser | GA4 Data API | GA4 report as a file |
|---|---|---|---|---|
| A, 25 December | 750.00 USD | 750 | received once, same value | 1 purchase, 750 |
| B, 26 December | 730.00 USD | 730 | received once, same value | 1 purchase, 730 |

Shipping (7.38 USD each) is not in the value, as Google asks. Two orders show that the way works; they say nothing about how
much is lost in a busy shop. The file was in Vietnamese, and TagProof could not read it until then: see
[the data page](reconciliation-data.md#reports-in-another-language).

## Control set: answers written first

[test/control/cases.mjs](../test/control/cases.mjs) holds 35 small order pages. For each one the right answer (what leaves
the browser, what should be reported, passed or not) was written down before TagProof ran on it. The answers follow what
the vendors document: for example, [Google](https://developers.google.com/analytics/devguides/collection/protocol/ga4/reference/events#purchase)
defines the value of a purchase without shipping and tax.

[scripts/control-set.mjs](../scripts/control-set.mjs) then does two things for each page. A recorder that shares no code
with TagProof notes what is really sent, so a wrong answer sheet is noticed. After that TagProof runs, and its complete
report is compared with the answer: anything missing and anything extra counts as wrong.

| Group | Cases right | Problems found | Missed | False alarms | Not run |
|---|---|---|---|---|---|
| Order value | 6 of 6 | 4 | 0 | 0 | 0 |
| Repeated orders | 5 of 5 | 6 | 0 | 0 | 0 |
| Missing or late | 8 of 8 | 8 | 0 | 0 | 0 |
| Not checked | 2 of 2 | 2 | 0 | 0 | 0 |
| Cookie choice | 6 of 6 | 4 | 0 | 0 | 0 |
| Personal data | 3 of 3 | 2 | 0 | 0 | 0 |
| Tools compared | 3 of 3 | 2 | 0 | 0 | 0 |
| dataLayer | 2 of 2 | 0 | 0 | 0 | 0 |
| **All** | **35 of 35** | **28** | **0** | **0** | **0** |

**The first run was worse.** A purchase sent three seconds after the page, as a slow tag manager does, was reported as
missing: a false alarm. Expected events now get up to five more seconds before they are called missing. The opposite case
was wrong too: a purchase sent at once and *repeated* three seconds later was passed, because the visit had moved on. A
five-second window caught the repeat at three seconds but missed the one at nine. Order steps now watch for ten
seconds by default. The nine-second case must detect both the repeated event and the repeated transaction.

**Orders against exports** has sets of its own, [110 orders](../server/internal/recon/testdata/orders110/README.md) and
[edge cases](../server/internal/recon/testdata/edges/README.md) among them. One is small enough to follow by hand: [ten orders worked out by hand](../server/internal/recon/testdata/control/README.md)
against a GA4 and a Meta export, with a refund, a repeat, a wrong value, a foreign currency and a test purchase in them.

What this does not prove: the pages are ours and small. Both recorders use the same browser. It says that the rules are
applied right, not that every real shop is read right.

## Every claim and its test

| Claim | Test | Limit |
|---|---|---|
| Finds the twelve planted mistakes of the demo shop, and reports nothing on the repaired one | `test/integration/demo-shop.test.ts` | our own shop |
| Purchase sent twice, or again on reload | control set *Repeated orders* and *Missing or late*; `rules.test.ts` | a step naming an order watches for ten seconds by default after settling. A later repeat may be missed. It reports what was **sent**. What GA4, Meta or Google Ads counted is not visible in a browser |
| An event of a click that opens the next page is seen, counts for the right step and does not reach the vendor | `test/integration/leaving.test.ts` (a tag that queues like GA4, and ten ways to send only while the page closes; Chromium and WebKit; requests are counted where they would arrive) | not read: closing frames of another site, and binary data, which is reported as *not proven*. GA4's own `user_engagement` is stopped but not listed |
| Purchase value differs from the page or includes shipping | control set *Order value*; `rules.test.ts` | the page comparison needs a selector in the journey |
| Works on desktop and on phone | `demo-shop.test.ts` (Chromium and WebKit) | emulated phones |
| Ignored cookie choice | control set *Cookie choice*; `audit.test.ts` | technical check, not legal advice. How the banner behaves in other countries is not seen |
| Personal data in requests | control set *Personal data*; `rules.test.ts` | finds typed values and email addresses in clear text, not names or phone numbers it was never told about |
| A check that could not run is not a pass | control set *Not checked*; `demo-shop.test.ts`; `TestIncompleteScanIsNoPassAndNoTrackingError`; `alert_test.go` | |
| A required event that no visit gets to is *not checked*, for each device, and the scan does not pass | `requirements.test.ts` (unit and integration); `TestRequirementNotCheckedInTheUI` | only for events with `required_on`. Projects made from the form before 26 December 2026 do not have it: set the requirements again |
| A test order is placed only when a person allows it for that run | `requirements.test.ts`; `TestOrdersNeedPermission`; `TestOrderPermissionReachesTheScanner`; `TestCompareOrderLeftOut` | a journey that expects a purchase, or clicks words like *Place order*, and is not marked is not run. One that buys behind other words and expects no purchase is not recognised |
| One permission is one order: for the whole run, and for a button pressed twice or a request sent twice, also while the scan runs or after it ended | `requirements.test.ts`; `TestOneConfirmationIsOneOrder`; `TestOrdersNeedPermission`; `TestBrokenOrderScanSaysSo` | the count is of what TagProof does. A shop that turns one click into two orders is a fault of the shop |
| The result page gives one conclusion, what to do first and next, and what was not checked; each finding names step, device, cookie choice, page, time and rule | `audit.test.ts` (every finding of every test site points to a step the audit did); `result_test.go`; `demo-shop.test.ts`; `scripts/test-audit-ui.mjs` | up to twelve places per finding. That a person understands it within a minute is not proven by a test |
| A ticket has expected, actual, steps to repeat and a condition to close it, for every rule; the summary is one page | `audit.test.ts` (every finding of every test site); `TestTicketForEveryRule`, `TestScanTicket`; `one-page.test.ts` (also with forty long findings; links lead to files and places that exist) | the summary shows the five most important findings and counts the rest |
| Checked again: a problem is called fixed only when the same step was done on the same device and the tool still sends. A blocked step, another product, a silent tool or changed project settings give *cannot be compared*, with the reason | `compare.test.ts`; `recheck.test.ts` (a shop audited broken, repaired, half repaired, sold out and without tags); `diff_test.go`; `recheck_test.go`; `audit_test.go` (end to end) | an audit compares its findings, not every number in them: a problem that changes its form keeps its name. A scan is compared with the last complete one only |
| Every page works with the keyboard alone, shows where the focus is, keeps its actions at 200% zoom and on a 360 px screen, and says how bad a problem is in words | `scripts/test-access-ui.mjs`: a whole audit without a mouse, then every kind of page in four views, with the WCAG 2.2 A and AA rules of axe-core | Chromium only. Zoom is tested as a window of half the size. Automatic rules find only part of what can be wrong; nobody has tried it with a screen reader yet |
| Personal data, keys and what was typed into forms are not in reports, tickets, pictures, logs or alerts | thirteen made-up values (email, phone, names, street, password, cookie, keys, ...) are put in addresses, cookies, payloads, page titles, error texts and on the page, then searched for in everything that comes out: `leaks.test.ts` (scan, audit, crawl, GTM), `leaks_test.go` (files, server log, stored findings, webhook), `hide.test.ts` | a name or street is recognised when it was typed by the visit or when its field is called so (`first_name`, `user.*`), not in a field with another name. Encoded values (Base64) are not opened. Public audits no longer take screenshots. Shared audit HTML omits visit images even for previously generated reports. Other captures hide media, CSS images and frames, and mask detected text. This is not OCR. Review any private capture before sharing. Order numbers and visitor IDs may remain. Earlier reports are unchanged. Revoke old share links and generate fresh reports before sending them |
| Clients do not see each other, share links end, and what is deleted is gone | `pilot_test.go`, `gone_test.go`: two servers, where the token, session, share link, owner cookie and deploy link of one are tried on the other; a link after its end and after it was turned off; a project deleted while a scan runs, then a search for its data in every file of the data directory, database and its log included; results older than `-keep-days` | two servers here; for workspaces on one server see the next line. Whoever has a link can read the report, and can save it. Backups, the logs of your host and alerts that were already sent are not reached. On an SSD, erased blocks can survive until the drive reuses them |
| Workspaces on one server do not see each other, and each role can do what its table says and no more | `access_test.go` goes through the tables of all addresses, pages and API: a stranger with an account, an API token and the other workspace named in cookie and header gets *not found* and changes nothing; every role is refused what it may not do; no page offers what is refused; a removed person, a deleted token and a share link that was turned off stop with the next request. `workspace_test.go`: the same for the database without the gate, turns and limits of the queue. `auditsvc_test.go`: name and logo on reports | the browsers of all workspaces run as one user of one machine. The operator sees everything. No outside security review yet |
| A second shop gets the rules of the first and nothing that opens it | `preset.test.ts`: passwords, keys, accounts, addresses, comments and notes are put in every place of the files and searched for in what comes out; `like_test.go`: alert addresses and the deploy address in the form; a project of another workspace cannot be used; what still has to be filled in cannot be saved | names of steps and buttons are copied. A secret in one of those is only found when it looks like one |
| An upgrade changes nothing that was there, and there is a way back | `upgrade_test.go`: a database of the earlier version with every kind of row, tried on a copy, counted before and after; a broken one is refused and stays as it was. `backup_test.go`: backup of a running server, a file with a missing or changed part, restore into an empty directory only | the way back loses what happened since the upgrade. Tested from the version of 26 December 2026 |
| Browsers of the service stay out of its network, get no secrets, and a page cannot tie them up | `public-only.test.ts`: scans with Chromium, WebKit and Firefox of a site that redirects, links and calls to private addresses by number, name and DNS; `command_test.go`: nine secrets in the environment, none arrives; `neighbours_linux_test.go`: `/proc` of the server is closed to its browsers; `hostile.test.ts`: endless windows, requests, scripts and data; `reconsvc_test.go`, `watch_test.go`: the same address rule for downloads and for watching | a browser that a page broke out of is not bound by the proxy and runs as the user of the server. Sandbox and memory limit depend on how the container is started ([pilots.md](pilots.md)). Alerts go to the address the owner typed, private or not |
| Progress, a reload, a second press and a stopped server lose nothing and start nothing twice | `scripts/test-progress-ui.mjs` (real browser, the server is stopped in the middle); `progress_test.go` | an audit cut off by a second server stop is not started a third time. A reconciliation pressed twice joins only one that still waits |
| Projects from the form before `places_order` existed do not order by themselves | `requirements.test.ts`; `TestOldOrderProjectsAreMarked` | |
| Audit from an address, no setup | `test/integration/audit.test.ts` (ten test sites with known mistakes, complete lists compared) | 23 public sites were compared by hand in December 2026; six more could not be audited. New sites can still bring new false alarms |
| Never buys and leaves no enquiry | `audit.test.ts`, *tries phone, chat and the empty form without leaving a lead behind* | |
| "Proven" findings are shown by recorded requests | `audit.test.ts`; second look at what is missing on one device only | |
| Files for daily checks from an audit | `monitor.test.ts`; `audit.test.ts`, *writes a report and monitoring files that run*; `TestAuditToDailyProject` | up to the checkout. Files made before 25 December 2026 miss page views and late cart events: upgrade them (next line) |
| A newer audit adds its checks to a plan in use, and removes nothing | `upgrade.test.ts`; `TestPlanUpgrade` (same project, schedule, recipients and history; cancelling writes nothing; restoring gives back the exact files) | events, expected events, journeys and settings are added. Stricter rules for an event you already have are not proposed |
| A product you choose is the one put in the cart; one of another site is refused | `plan-draft.test.ts` and `audit_test.go` (end to end) | |
| Requirements from a form: nothing is assumed from what the audit saw, and nothing is saved before approval | `plan-draft.test.ts` (unit and integration), `planform_test.go` | our demo shop only. A test order is described by hand; card fields inside a payment provider's frame cannot be filled in. Nobody outside the project has tried the form yet |
| GTM container audit and root cause | `gtm.test.ts`, `simulate.test.ts`, `gtm-mode.test.ts` | one demo container, broken and repaired; server containers are not read |
| Two visits at the same time find what one after the other finds; a visit with an order is alone; far too much work at once is refused or said, never lost | `visits.test.ts`; `scripts/measure.mjs`: 96 checks and 24 audits of four shops, the same findings before and after; `scripts/overload.mjs` in every CI run ([numbers](performance.md)) | four demo shops on the same machine; a shop that limits visitors may answer two at once more slowly (`--visits-at-once 1`) |
| Whole-site crawl | `crawl.test.ts` (unit and integration) | a sample of pages of each kind |
| Browser against server events | `server.test.ts`, `server-events.test.ts` | needs a test system whose server events can be pointed at TagProof |
| A known problem is told once, also after a scan that could not look at it; it is called fixed only by a scan that did the same thing to the end; one that comes and goes does not repeat its message | `incident_test.go` (journey stopped early, order left out, event missing, other settings, newer TagProof, two workers, a database from before), `worker_test.go`, *TestAlertsFollowIncidents*: 17 scans of an unsteady shop with the message of each | steps are known by their number: a step put in between changes the settings, and what is gone after that is *closed*. Reconciliation still compares with its last run only |
| An alert that cannot be delivered is tried again, shown and sent again by hand; one recipient that fails or hangs stops nobody else; a stop of the server loses none | `deliver_test.go` (six tries and no more, order, the same id on each try, removed recipient, one that hangs next to two that answer, HTTP 500 then 200), `restart_test.go`: the real program is started on the data of a killed one and sends the three messages that were left, once | "accepted" is what the mail server or webhook said, not that somebody read it. Killed between the answer and writing it down, a message goes out twice with the same id. News for the owner about a request by a visitor is not queued; the request itself is stored |
| Nobody is called told before it is so; a test shows what became of it; a reader ends the messages to themselves | `alerts_test.go` (queued, accepted and refused are three different pages; a test is tried once; adding, replacing and taking off while a message waits; opening the link in an email changes nothing, the button does; the owner cannot undo it), `mail_test.go` (headers) | the server cannot know that a mail was read or went to spam |
| The server says when it does not do its work, why, and what to do, and does not take a broken website for a broken server | `health_test.go` (both packages: median and p95 of known numbers, each cause of failure with its advice, stuck, waiting with and without a free worker, full disk), `runlog_test.go` (a stuck scan, audit and reconciliation are given up), `worker_test.go` (four scans that end in four ways; a result that cannot be stored), `usage_test.go`: memory and processor time include started programs, `e2e_test.go` with real browsers | memory on Linux is looked at once a second, so a short peak can be missed; on macOS only processor time is known. On Windows it is what was reserved, which is more than what is in use |
| Schedules keep their time in the project's time zone, also when the clocks change; a restart, two ticks or a deploy reported twice start one scan; pause and cancel stop what they say | `schedule_test.go` (Berlin, New York, Santiago, Lord Howe; every day of 2026 once), `queue_test.go`, `automatic_test.go`; `cancel_test.go` closes real browsers | the clock is looked at every 30 seconds, and a scan waits for a free worker. A cancelled scan may have placed its test order already: the page says so |
| Alerts on change, scans after a GTM or theme change | `alert_test.go`, `watch_test.go`, `e2e` | sees published containers and Shopify themes only |
| Orders and a tool's file cover different dates: *not compared*, never *missing* | `TestDifferentPeriods` (eleven cases, worked out by hand) | until 26 December 2026 such orders were reported as lost. A file with purchases only cannot tell an export that ends early from tracking that stopped: the report names both. |
| Orders against exports: the right orders are joined, the denominator adds up, nothing is guessed | three sets with answers fixed beforehand: [10 orders](../server/internal/recon/testdata/control/README.md), [110 orders](../server/internal/recon/testdata/orders110/README.md), [edge cases](../server/internal/recon/testdata/edges/README.md); `rules_test.go` (which id column, files without ids, recent orders, time zones, currencies, cents, downloaded GA4 reports, spreadsheet files); `reconrun_test.go` (from each number to its orders, no whole id on the page) | the fixtures are synthetic. Two lab orders also matched a Shopify export, a GA4 Transactions CSV in Vietnamese and the saved API comparison. No merchant data was used |
| A shop owner gets two files in without help from the code: what is wrong is named by line, the columns can be chosen, and names and addresses of customers are not stored | `import_test.go` (the whole way in the pages; every file on the disk is searched for the customers; unknown column names, broken lines, no order numbers, other days, a file nobody saves, a made-up file name in the address); `keep_test.go`, `check_test.go` (what is stored reads the same as the original, down to the line; the report is identical) | no shop owner has tried it yet. The steps for Shopify, WooCommerce and GA4 come from the help pages, and menus change; the WooCommerce file was not tried. A column with names in it is stored if somebody chooses it |
| Days without data are not taken for lost orders, and lost orders not for days without data | `period_test.go`: ten days missing at the start, at the end and in the middle of thirty; the same with a file that is known to cover them, with a test purchase in them, and with ordinary loss around them; days that were not loaded | made-up orders. If a file does not say what it covers, a real outage of the whole tool is reported as "either the export or the tool", not as missing orders |
| The same transactions give the same result from files and from the answers of Shopify and GA4 | `api_test.go`: the 110 orders and the ambiguous ids both ways, compared field by field and as a whole report; missing pages, refused and throttled requests, `(other)`, cut-off, sampled and withheld reports | the answers were written after the reference pages. One real development store and its property were asked, with two test orders ([connections](connections.md)) |
| The numbers of a comparison come out the same when somebody else adds them up | `scripts/check-recon.py`: reads the two files into SQLite and works out counts, sums per currency and the lines of the orders in SQL, without any code of TagProof. In CI: three made-up months (long ids, two currencies, a report that begins late and carries order numbers), and one purchase taken away, which has to show. It also runs on your own files | the months are made up. It does not repeat the harder rules: ids that differ in leading zeros, days a file does not mention, which amount a tool means |
| Each order is followed from one comparison to the next: what came late, what was cancelled, what is gone | `since_test.go`: 300 orders of which it is known what changes, ten days that come later, the same data again, another kind of ids | an order whose id stands twice in the file is not followed |
| Shopify and GA4 are loaded by themselves; a day that was not loaded is never a lost order; a source that fails, waits or takes back its permission loses nothing that was there | `pull_test.go`: ten days missing in the middle of the period, a failure between two pages, HTTP 429 and `THROTTLED`, access taken back and given again, an empty answer after a good one, a load cut off and repeated, a refund that comes later; `connect_test.go`: from the key to the comparison and to *Disconnect* in the pages, with no key on a page, in the API or readable in the database | two orders from one development store and one GA4 test property were checked with read-only credentials. Pagination and service failures were simulated. Public OAuth and app installation remain unverified with live accounts |
| A shop or property can be connected without a key made by hand, and only by the person who began it, to the workspace they own; what is taken back, removed or asked to be deleted is gone | `apps_test.go`: refused, box left empty, property of somebody else, a used or old answer, another browser, another person, another workspace; the app removed with and without a message, installed again, paused for a hundred days; wrong signatures; a customer to be told about and one to be forgotten, looked for in the database afterwards | simulated answers only; no app is registered, submitted or reviewed: [what a review needs](platform-review.md) |
| Where to look first: days, places, amounts | `TestFocusByHand` (an answer worked out by hand); `TestFocusAcrossSeeds` (40 generated shops, with limits for what is missed and what is named wrongly) | generated data |
| What the checks saw around the first day, and nothing from other days, devices or tools | `TestWhereToLookFirst` | generated data |
| Segments, unusual days | `TestReconcileFindsPlantedProblems`; `TestCalibrationAcrossSeeds` (40 generated shops) | generated data |
| Slow, broken and hostile sites are survived | `test/integration/hostile.test.ts`; `TestHangingAuditIsStopped` | |
| Chrome extension, WordPress plugin, GitHub Action, Docker image, n8n workflows | `extension.test.ts`; CI jobs `wordpress`, `action`, `docker`; `scripts/test-n8n.mjs` (outside services simulated; run by hand, not in CI) | not published in a store yet |

Found with the first test order on our own Shopify store, 25 December 2026: GA4 holds events for up to five seconds and
sends the rest while the page closes. Until then TagProof did not see those: a button that sent `add_to_cart` and opened
the next page at once could be reported as *not sent*, and that request reached Google although hits are answered
locally. Results of earlier versions about such buttons and forms are worth running again. The first repair still missed
events that only come into being while the page closes, and let them out when a library had kept its own reference to
`sendBeacon`. An independent review found that; both are covered now.

Taken back while this table was written: that a repeated purchase multiplies revenue, that a purchase sent by gtag and by
the Measurement Protocol always counts as two, and that a shop of 50,000 pages is audited in minutes (never measured).

## Known limits

- Hits are answered locally in every way we know a page to send them, and the tests count what arrives at a server. That is
  not a guarantee: a tool may find another way, for example through a form or a service worker. Where not a single request may
  reach production analytics, test on a staging site or block the tools' addresses in the network as well.
- On pages that load Google's tag a page change waits up to 5.3 seconds for GA4's queue. A visit with ten such changes can take
  53 seconds longer.
- If the only page view of a site breaks the cookie choice, the daily checks written by an audit do not insist on it. Should
  the tag disappear later, that is a warning, not an error. Run a new audit once the consent problem is repaired.
- An event nobody expects that is sent seconds after the last step is not seen. Orders are the exception: a page where a
  step names one in `expect` or `expect_none` is watched for ten seconds after settling. Later repeats may be missed.
- Other steps wait up to five seconds for missing events. An explicit `late_events_ms` overrides both defaults.
  Set it to zero only if you want to skip both waits.
- A browser shows what was sent. Whether the tool accepted, filtered or deduplicated it can only be seen in the tool.
- Sites that turn automated visitors away are reported as *not checked*. TagProof does not try to get around that.
- A tool's file that does not say which days it covers can lack days without anybody knowing. Whole days with at least five
  orders and no purchase are then listed as *not clear*, and a finding names them. Shorter gaps count as missing orders.
  Check that the export is complete before you act on a gap.
- The connections to Shopify and GA4 have read one real development store with two test orders and its property. Both apps
  have only met simulated answers ([docs/connections.md](connections.md)).
- With prices that include tax, Shopify's subtotal contains the tax; the comparison of GA4 values then does too.

## Test runs

Baseline before the changes of 25 December 2026: commit `374a106`, all jobs green,
[nightly run](https://github.com/ChungKiet/tagproof/actions/runs/51765099355) on `ubuntu-latest`, Node 22, Playwright 1.66.1.

| Job | Duration |
|---|---|
| Scanner: build, unit and integration tests, demo reports | 346 s (tests 221 s) |
| Service: vet, tests, end-to-end with real browsers | 282 s (end-to-end 257 s) |
| Docker image builds and audits the demo shop | 160 s |
| WordPress plugin, PHP 7.4 and 8.3 | 68 s and 93 s |
| GitHub Action on the repaired shop | 60 s |

Nothing in the test suite hangs. Its length is one file: on a Windows laptop the whole run takes 240 s and
`audit.test.ts` alone 234 s of it, because it audits one test site after another and waits for late events as a real
audit does.

## Repeat it yourself

Node.js 20 or newer, and Go for the parts marked with it.

```bash
git clone https://github.com/ChungKiet/tagproof && cd tagproof
npm ci && npx playwright install chromium webkit
npm run demo:report                 # one broken and one repaired shop, scanned
node scripts/control-set.mjs        # the control set above
npm test                            # unit and integration tests
(cd server && go test ./...)        # Go: service, ten orders by hand
(cd server && TAGPROOF_E2E=1 go test ./internal/e2e/ -count=1)   # Go: with real browsers
node scripts/drill.mjs dist/tagproof-server   # Go: kill, restore, delete (docs/operations.md)
node scripts/overload.mjs dist/tagproof-server   # Go: 40 checks at once, sites that never answer (docs/performance.md)
node scripts/demo-data.mjs          # Go: the data of /demo and /audit/example
node scripts/docs-images.mjs        # Go: the pictures in the README
```

Check an ordinary purchase and the nine-second regression separately: `node scripts/control-set.mjs value-goods` and
`node scripts/control-set.mjs late-repeat-nine`.
