# TagProof design notes

## Problem

Marketing teams make budget decisions on GA4 and Meta numbers, but nobody tests the tracking that produces them. Typical failures:

- events missing on one device or browser (a new mobile button nobody wired up)
- purchases sent twice: two triggers, or re-sent on reload or back navigation
- revenue mapped from the wrong field (order total instead of the goods, or the other way round)
- personal data in URLs or parameters (email in a confirmation URL)
- tags ignoring the consent banner, or Consent Mode never updated
- the browser pixel and the Conversions API sending the same event without a shared `eventID`

Commercial tag-auditing tools exist, but they are expensive and closed. Nothing open source and code-first covers journeys, a tracking plan and consent together.

## Phase 1: scanner (done)

```
journeys.yaml ─┐
               ├─> runner (Playwright) ──hits──> rules ──issues──> report.html / report.json / junit.xml
plan.yaml ─────┘     │  route(): GA4 /g/collect, facebook.com/tr
                     └  init script: dataLayer.push hook
```

**Hit model** (`src/types.ts`): destination, event name, normalised params, items, tracking id, Meta `eventID`, decoded GA4 consent signal, raw request, page URL, step index, and the user's consent choice at capture time.

**Attribution.** One context per journey × device. Hits are tagged with the step that is running. After each action the runner waits for `load` plus `settle_ms`, so late beacons land on the step that caused them. If an event the step expects is still absent, the runner waits up to `late_events_ms` (5 s) more before it is called missing; an unexpected event that comes that late can still be seen in the next step, or not at all after the last one. A step that names an order event always stays the full time, because the second copy of an order often comes late. A step marked `consent:` updates the user's choice *before* its action, because the click on the banner is the choice.

**Leaving a page.** GA4 queues events for up to five seconds and sends the rest while the page closes, where Playwright can neither see nor stop a request. `src/leaving.ts` therefore holds the next document back until five seconds after the last click or push, on pages that load Google's tag; the queue then goes out by itself. Events that were still waiting when a `goto` or `reload` starts belong to the step before. From `pagehide` on the functions that send, wrapped when the page starts, note a request to a tracking tool in `localStorage` and stop it; the visit reads the notes once the next page is there.

**Vendor isolation.** Tracking requests are answered locally (204) by default, to keep test runs out of production analytics. `--passthrough` disables this. The vendors' libraries themselves do load: without gtm.js no tag managed in GTM would ever fire. `vendor_scripts: stub` (or `--stub-libraries`) answers them with an empty file, for sites that send hits without them.

**Rules.**

| Scope | Rules |
|---|---|
| per step | `missing_event`, `duplicate_event`, `unexpected_event`, `value_mismatch`, `value_unreadable`, `cross_tool_mismatch`, `step_failed` |
| per hit | `missing_param`, `wrong_type`, `invalid_value`, `missing_items`, `item_missing_field`, `item_wrong_type`, `missing_event_id`, `pii_leak`, `consent_violation`, `consent_not_updated`, `unplanned_event` |
| per run / scan | `duplicate_transaction`, `never_observed` |

Repeats of the same problem in one run (same rule, event, param) are merged into one issue with an occurrence count and the list of hit ids.

**Self-test.** `demo-shop/` serves the same store in two modes. *Broken* plants twelve bugs; *fixed* has none. The integration test asserts that every bug is found on the right device and that the fixed shop yields zero issues, which guards against false positives.

## Phase 2: service (done)

Goal: continuous monitoring instead of one-off scans.

```
deploy webhook ─┐                      ┌─> node dist/cli.js run ... (Phase 1 scanner)
API / UI button ─┼─> scans (queue) ─> worker ─┤
scheduler (cron)─┘      SQLite          └─> report.json ─> issues, event_counts ─> diff ─> alert
```

- **Go API + workers** (`server/`). Projects (plan + journeys YAML, base URL, devices, schedule, webhook) and scans live in **SQLite**: one file, no extra services to run. Workers claim work with a single `UPDATE … WHERE id = (SELECT … LIMIT 1) RETURNING`, so two workers never take the same scan. Storage sits behind one package, so PostgreSQL (`FOR UPDATE SKIP LOCKED`) can be added for multi-host setups without touching the worker.
- **The scanner is not reimplemented.** Workers run the Node CLI with `--fail-on never` and read `report.json`. Rules live in one place; the CLI's exit code 2 (invalid config) becomes a scan *error*, distinct from a *failed* scan.
- **Scheduler.** Cron expressions or `@every`, minimum interval 5 minutes. The next run time is stored on the project, so restarts neither skip nor repeat runs. Scans left `running` by a crash are marked `error` on start.
- **Coalescing.** A project has at most one *queued* scan; extra deploy webhooks join it. A deploy during a *running* scan queues a new one, since the site changed after that scan started.
- **History and diffing.** Each issue carries a `fingerprint` built from journey, device, rule and subject (event, param, field), never from values or counts. Scans are compared by fingerprint: new, fixed, still open; a warning that becomes an error counts as new. The end-to-end test re-scans the same broken site and requires zero new findings, which guards fingerprint stability.
- **Alerts on state change.** New errors, recovery, or "could not scan" (once, not on every run). The payload is JSON with a Slack-compatible `text` field.
- **Event volumes** per scan, journey, device and event are stored for trend views and Phase 3 anomaly detection.
- **Security.** Bearer token for the API, Basic auth for the UI, per-project secret in the deploy URL, constant-time comparison, same-origin check (Sec-Fetch-Site / Origin) on every UI form post, strict CSP with no inline scripts, report files served from the scan folder only, server paths stripped from error messages, refusal to bind a public address without a token.
- **GitHub Action** (`action.yml`). Composite action: installs the scanner, runs it, writes the Markdown summary, keeps one PR comment updated (found by a hidden marker), sets outputs, and fails by `fail-on`.

## Phase 3: reconciliation and analytics (done)

Goal: measure how much data is actually lost, not only whether a test journey works. `server/cmd/tagproof-recon`, packages `internal/recon`, `internal/anomaly`, `internal/reconreport`.

**Inputs.** Orders CSV (loose column matching; Shopify line-item rows merged; `#` and case ignored in ids; cancelled/voided/refunded/test excluded). Tracked purchases per tool: GA4 BigQuery export as JSONL (transaction id from `ecommerce` or `event_params`, string-encoded numbers) or a generic CSV. Daily counts from the export or a CSV.

**Reconciliation.** Join on the order id only. An orders file can have several id columns (Shopify: `Name` and `Id`); per tool the column with the most ids in common is used. Ids that become equal only after normalisation, ids that differ in leading zeros, and orders whose lines contradict each other are *undecided*: in no share and no sum. Every order and purchase that is not a plain match lands in exactly one group of a class (*check*, *unclear*, *explained*); the steps from the orders in the file to the denominator add up, and tests hold every fixture to that. Definitions per source: [reconciliation-data.md](reconciliation-data.md).

**Amounts.** Sums are kept per currency. The amount of the order a tool reports (goods, total, goods with tax or shipping) is the one most of its purchases agree with. If fewer than half agree with the best of them, judged per currency from five orders on, the values are not compared one by one; a steady ratio is named (another currency, cents).

**Clock.** A purchase is sent seconds after its order. If at least 80% of the pairs differ by the same hours, the files are in different time zones: that is said, and days are compared with the difference taken out.

**Same period.** Orders outside the days a file covers are counted as *not compared*, not as missing. A GA4 export tells its days by its other events. For a purchases-only file the days are inferred: unmatched orders at the start or the end count as outside when there are at least five of them and the loss in between makes such a run less likely than 1 in 1,000. That looks the same as tracking that stopped, so the finding is *serious* and names both explanations. A hole in the middle of a file is still counted as missing.

**Segment flags without false alarms.** A segment is flagged only when its 95% interval excludes the overall rate (and it has at least 30 orders). Confounding is handled by direct standardisation: for a low segment, the expected rate given its mix on each other dimension is computed; if that lies inside the segment's interval, the segment is marked *explained by* that dimension and is not reported as a separate finding. In the demo, Safari loses GA4 purchases; mobile and tablet look low too, but only through their Safari share, and the report says so.

**Anomaly detection.** Per event and per funnel ratio:

- expected = median of the same weekday over the previous 4 weeks (robust to the outliers being looked for), corrected by the median recent out-of-sample error (growth or decline);
- spread = 1.4826 × MAD of the out-of-sample errors over the last 28 days, with floors (Poisson √n for counts, 5% of level);
- flagged: one day beyond 5σ, or three consecutive days beyond 2.5σ in the same direction;
- flagged days are replaced by their expected value before serving as history, so an outage does not create a "spike" one week later;
- missing days count as zero (a dead tag sends nothing).

The thresholds were set by measurement, not taste: across 100 generated shops, a single-day threshold of 4σ caught every planted incident with 43 false alarms in 24,500 judged series-days; 5σ caught all of them with 5. Three earlier versions of the spread estimate (same-weekday MAD only; pooled residuals against a median that included the day; leave-one-out) underestimated the prediction error and produced 20–58 false alarms on 40–60 shops. `TestCalibrationAcrossSeeds` keeps this from drifting.

**Report.** One self-contained HTML file (inline SVG, hover tooltips, data tables, light and dark palettes validated for colour-vision deficiency) plus JSON. Findings are written as sentences with the numbers a client needs.

**In the service (done).** `internal/reconrun` holds the build step shared by the CLI and the service; `internal/reconsvc` runs it per project.

- *Sources.* Per slot (orders, daily, `tracked-<tool>`) either an uploaded file (stored under `data/recon/<project>/files`, written to a temp file then renamed, 200 MB cap) or a URL fetched on each run. The fetcher only speaks http(s), follows at most 5 redirects, and refuses loopback, private, link-local, CGNAT and multicast addresses at dial time (so a DNS name that resolves inside the network is refused too); `-recon-allow-private` lifts that for self-hosted setups. URLs are shown and logged with user info and query values masked, since signed links carry credentials there.
- *Runs.* `recon_runs` is a small queue like scans (queued runs coalesce, interrupted runs are failed on start). Each run keeps its report folder, a summary (coverage with Wilson bounds per tool, duplicates, mismatches) and its issues.
- *Fingerprints.* Findings: `finding|tool|kind|subject` where subject is `dimension=value` for segment findings (without it, every low segment of a tool collided on one fingerprint). Incidents: `incident|series|direction|start`.
- *Alerts.* A new incident alerts only if it ends within the last 3 days of data (an old outage found by a first import is history, not news). Findings alert only from the second run on, only when serious, and only when new or more severe than before, so the first import does not page anyone with ten known problems. A run that fails alerts once per failure streak.

**Next.** The GA4 Data API and shop APIs as native sources (no export step), and coverage per segment over time.

## Phase 4: audit platform (done)

Goal: go from "does this journey send the right hits" to a full tracking audit that explains *why* something is wrong and how to fix it. Four modules, each usable alone:

1. **GTM container analysis** (`tagproof gtm`, done). Static analysis of a Google Tag Manager export: broken references, tags that can never fire, duplicate conversions, conversions on page-view triggers, missing transaction / event ids, ad tags that ignore consent, consent defaults set too late, personal data mapped into GA4, legacy Universal Analytics, and a cross-check against the tracking plan (plan events no tag sends, required params no tag maps).
2. **Trigger simulation and root cause** (`tagproof run --gtm`, done). A GTM data-model and trigger evaluator with three-valued logic (true / false / unknown when a condition depends on the DOM or custom JavaScript). Given the dataLayer pushes captured during a journey, it predicts which tags should fire at each step and compares that with the hits actually seen, so a `missing_event` comes with a cause: "trigger *CE - add_to_cart* waits for `add_to_cart`, but the page pushed `addToCart`".
3. **Site-wide crawl audit** (`tagproof crawl`, done). Crawl every page (sitemap + links, bounded), check that the right container and IDs load once per page, consent before and after the banner, PII in URLs, and tags missing from templates nobody tested.
4. **Server-side verification** (`tagproof run --server-sink`, done). A local sink speaks the Meta Conversions API, GA4 Measurement Protocol and TikTok Events API; the site's backend (staging) points its vendor base URL at it. Every server event is attached to the journey run and step it happened in, then paired with the browser hits of that run to check deduplication: shared event ids, same names, same values, the browser ids the server forwards, timestamps, hashing and consent.

Then: an audit report that merges all modules into one deliverable for a client.

**GTM analysis design notes.** The export is a typed parameter tree; `src/gtm/container.ts` flattens it and extracts `{{Variable}}` references from every string. `classify.ts` maps each tag to *what it does* (vendor, kind, events, ids, parameters, event id, consent defaults) regardless of implementation: built-in types (`googtag`, `gaawe`, `awct`, ...), community templates (recognised from the template's gallery reference and code) and Custom HTML (balanced-brace parsing of `fbq` / `ttq` / `gtag` call arguments; `{{...}}` masked so variables inside objects don't confuse it). Rules then work on that model, so "the same purchase sent twice" is found whether the two tags are a template and a Custom HTML snippet or two built-in tags. Ids are compared after resolving Constant variables; a tag with no readable id (Custom HTML relying on an already loaded gtag) is compatible with any id. Findings are fingerprinted by rule and names, never by tag ids, which change on re-import. False-positive guard: the fixed demo container must produce zero findings, including notes.

**Root cause design notes.** The runner records a per-run timeline in page order: main-frame lifecycle (page start, DOMContentLoaded, load) and every main-frame `dataLayer.push`, each tagged with its journey step and the user's banner choice. `rootcause.ts` turns it into the visit GTM saw: if the page has no real GTM events it synthesizes `gtm.init_consent` / `gtm.init` / `gtm.js` at page start and `gtm.dom` / `gtm.load` at the lifecycle moments, and if the page sends no `gtag('consent')` commands while the plan requires consent, the banner choice stands in for Consent Mode. `simulate.ts` replays the visit:

- *Data model*: data-layer-helper semantics. Dotted keys expand, objects merge recursively, arrays merge index by index, everything else overwrites. That is why a stale `items` array survives into the next event unless the site pushes `{ ecommerce: null }` first; the simulator reproduces this.
- *Variables*: Data Layer, Constant, URL parts, Lookup and RegEx tables, built-ins. Custom JavaScript, DOM and cookie values are UNKNOWN, and UNKNOWN propagates through conditions (three-valued AND / OR / NOT), so a tag is said to fire only when that is certain. Uncertain tags are reported as "may have fired", never as a definite cause.
- *Triggers*: each trigger type maps to the GTM event it listens to (`PAGEVIEW` → `gtm.js`, `DOM_READY` → `gtm.dom`, ...), then filters and custom-event filters are evaluated with the value each side had at that moment. Every evaluation keeps a sentence: *"CE - Purchase (Meta)" waits for event "Purchase", this was "purchase"*.
- *Tags*: paused, no trigger, exceptions, once per page, tag sequences, and additional consent checks. Consent Mode keeps defaults and updates apart; an update wins whatever the order (a CMP restoring an earlier choice before the container loads), and a type never set counts as granted, which is exactly why a defaults tag on All Pages lets ad tags through.

The predicted (step, vendor, event) set is compared with the observed hits. Missing events, duplicates, events sent where they should not be and consent violations get causes naming the tag, the event it fired on, the trigger condition and the consent state at that moment. Two new findings cover the rest: `gtm_tag_not_sent` (the container fired a tag, no request left the browser: script error, blocked request, or a different container version live) and `hit_outside_gtm` (hits no tag explains: hard-coded pixels, plugins, a second container).

The demo shop has a GTM mode (`--gtm broken|fixed`) in which the page only pushes dataLayer events and `demo-shop/public/minigtm.js`, a small independent GTM runtime, executes the container: Custom HTML runs as injected scripts with `{{variables}}` as literals, `fbq` / `ttq` / `gtag('event')` are shims over the real wire formats, consent comes from `gtag('consent')`. The end-to-end test asserts that the fixed container passes clean and that every failure of the broken one carries the right cause. Known gaps: auto-event triggers (click, form, scroll, visibility) are evaluated but not recorded by the runner yet, so their DOM conditions stay UNKNOWN; custom template code is not executed.

**Server-side design notes.**

- *Capture*: `src/server/sink.ts` decodes `POST /v{n}/{pixel}/events` (JSON or form `data=`), `POST (/debug)/mp/collect?measurement_id=` and `POST /open_api/v1.x/event/track/` (2.0 `data` batches and 1.x single events), and answers like each vendor (`events_received`, 204, `code: 0`) so the backend takes its normal success path. Requests to other paths are listed in the report: a wrong base URL shows up instead of silently producing "no server events".
- *Attribution*: scans with a sink run their visits one at a time (others two at once: most of a visit is waiting for late events). The sink is drained before each run and after it (plus `--server-wait` for queued backends); every event lands on the last step that started before it arrived and inherits the consent choice at that step. This needs no change to the backend: no correlation header, no test ids.
- *Pairing*: Meta and TikTok deduplicate on (event name, event id). A server event is paired first by id (an id match under another name is `server_event_name_mismatch`), then by name with the closest unpaired browser hit, same step first. Each browser hit pairs at most once, so a reload that re-sends both sides gives two pairs, not one pair and a "missing" twin. GA4 has no event id: a gtag hit and an MP event with the same name (and the same `transaction_id`, if both carry one) are `server_double_count`, and the MP `client_id` must be one the browser used (`cid`), otherwise GA4 sees a new user without a session.
- *Payload checks*: required fields (CAPI `event_time`, `action_source`, `client_user_agent` + `event_source_url` for website events, at least one match key; MP `client_id`; Events API `event_time`), timestamps in the wrong unit (ms where seconds or µs are expected) or out of the accepted window (7 days CAPI, 72 h MP), match keys that are not SHA-256 hashes, typed form values in parameters, a leftover `test_event_code`, and server events sent while the user had not consented (GA4 MP passes when it forwards `consent.ad_user_data: DENIED`).
- *Service*: a project with server-side events gets an ingest token; `/ingest/<token>/<vendor path>` answers like the vendor and hands the raw call to an in-memory hub. The hub keeps calls only while a scan of the project runs (capped at 2,000 per scan, 256 KB per call) and otherwise only counts them for the settings page, so a production backend pointed at it by mistake cannot fill memory. The worker serves the pending calls on a loopback relay with a random path; the CLI (`--server-relay`) drains it before and after each journey and decodes them, so the vendor formats are parsed in one place. Claiming skips queued scans of such a project while one is running, because attribution is by time. Credentials (`api_secret`, `access_token`) are masked when decoded, and the report names the ingest URL by its last four characters only.
- *Plan*: `server: required` on a Meta / TikTok event makes a missing server twin an error; `allowed` documents that one may come. Rules run only when the scan used a sink, so plans with `server:` stay valid for browser-only scans. False-positive guard: the fixed demo backend must produce zero findings.

**Crawl design notes.**

- *Discovery*: robots.txt `Sitemap:` lines, otherwise `/sitemap.xml`. Sitemap indexes are followed (bounded). Then breadth-first links from visited pages, same origin only. URLs are normalised before de-duplication: no fragment, campaign and click-id parameters dropped, query sorted, file links ignored.
- *Templates*: a URL's template replaces id-like path segments (numbers, hex, long mixed tokens) with `:id`, a final multi-word slug with `:slug`, and query values with `*`. The frontier hands out at most `--per-template` URLs per template and counts the rest as "not visited", so findings can say "3 of 3 visited pages of /blog/:slug (120 more not visited)". This is what makes large sites tractable: tracking is a property of templates, not of individual pages.
- *Visit*: one fresh browser context per page, so every page is a first visit. Hits are answered locally; vendor libraries load unless `--stub-libraries` is given. Libraries are detected from requests (including server-side GTM on a first-party domain, by path) and from `<script src>` elements, because a library included twice is usually fetched once and served from cache the second time. With `--consent-click` the banner is accepted and hits after it are recorded as a second phase.
- *Baseline*: the ids used by at least half of the tracked pages (containers, gtag ids, GA4 properties, pixels). Deviations are findings, so the audit needs no configuration and does not assume a vendor setup.
- *Merging*: per-page problems are keyed by rule and subject and merged per template; a problem present on at least 80% of tracked templates (and at least three) becomes one site-wide finding, since its cause is shared. Broken links and URL leaks stay per URL. Fingerprints use redacted paths, never raw URLs, so they are stable across runs and contain no personal data.

## Known limits

- Server-side events are checked when the backend can be pointed at the sink (staging, a server-side GTM container with a configurable endpoint). Production backends that call the vendors directly are covered by Phase 3 reconciliation only. Server events are attributed by time, so journeys must run one at a time against a backend that sends nothing else meanwhile (shared staging with other traffic shows extra, unpaired events).
- GA4, Meta Pixel, TikTok Pixel, Google Ads and the dataLayer are decoded. Each vendor is one parser returning the same `ParsedEvent` shape, so rules (schema, duplicates, value, PII, consent) apply to all of them unchanged. LinkedIn, Pinterest and Snap are not decoded yet.
- Consent is judged per vendor family: Google tags (GA4, Google Ads) carry Consent Mode (`gcs`) and may send cookieless pings while storage is denied; pixels without a consent signal (Meta, TikTok) must not fire at all before the user agrees.
- The PII check reads URL params, url-encoded bodies and JSON bodies (flattened to dotted paths such as `context.user.email`). Hashed match keys pass because a SHA-256 hash never matches the typed value.
- Journeys must be able to complete checkout. Production scans need a test payment method or a staging environment.
- Only scan sites you own or are authorised to test.

## Zero-setup audit (`tagproof audit`)

The audit replaces the two files a scan needs (journeys and plan) with exploration, and turns what it did into those files.

- *Visits.* One visitor refuses cookies on a computer; one accepts them on a computer and one on a phone, each finding its own way with its own selectors, because phone layouts have their own buttons. A scout session looks for a product first, so failed tries never appear in the evidence. A crawl samples the remaining templates in parallel. Every step waits 5.5 s: gtag sends events in batches up to 5 s late, and an event that arrives in the next step would be blamed on the wrong one.
- *Upgrading a plan in use.* `src/upgrade.ts` merges the files of a newer audit into the ones a project uses, on the YAML document, so comments survive. It is additive on purpose: an event the new audit did not see may be the one that broke. Events are matched by tool and name, steps by action, then by name; the files of the first audit tell what somebody took out since. After merging it checks that everything there was is still there, or refuses. The service shows the lines, and applies them only with the hash of exactly what was shown; the replaced files stay in `plan_versions`.
- *Selectors.* In-page code looks for known platform selectors, then button texts, across open shadow roots, and returns a selector that works again later: a stable id, test id or class; hashed class names are not used.
- *Consent.* Judged on facts only: requests sent while the banner is open, and requests of pages opened after refusing (not requests already on their way at the click). Google hits count as tracking unless `gcs` says denied. Sites without a banner get a warning, not an error, because the banner may be shown in other countries only.
- *Never a false "missing".* An event is missing only if its step provably happened. For add-to-cart the proof is the platform's cart count or a checkout button. Pages that seem to lack a tag most pages have are visited a second time, alone and slower.
- *Certainty.* A finding is `confirmed` when the recorded requests alone prove it, else `check`, with a sentence on how to find out. Something missing on one device only is looked at a second time before it counts as proven.
- *Leads.* The empty form is pressed only after the page has been cut off from the network; tracking requests are still recorded. The test enquiry exists in the owner's form and API only, never on the public page.
- *Private network guard.* An address typed by a stranger must not turn the browser into a window to the server's network. The browser's only way out is a local proxy that resolves each host, refuses non-public addresses and connects to the address it checked, which covers redirects, sub-resources, WebSockets and DNS answers that change between check and use. Scans of the service go through it as well (`run --public-only`): the owner typed that address, but the site decides where it leads. The CLI gets an environment made of a short list of allowed names, so a setting added later is private by default.
- *In the service.* Audits have their own table, queue and runner, so a long scan queue does not hold up a visitor, and the owner's audits go before public ones. The CLI prints progress as JSON lines; a problem with the site is a sentence for the person who typed the address, any other failure stays in the server log for public audits. A share link is a random token that ends after a set time and can be revoked, and gives only the HTML and PDF. The visitor who starts a public audit also gets a cookie with a second key; without it the link cannot ask for daily checks or show the address that was left. Turning an audit into a project copies its two files; nothing else links them.
