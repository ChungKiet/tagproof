# Stitch prompts for the TagProof service UI

> Kept as history: these prompts and the files in `stitch/` belong to the first version of the interface. The current one is described in [DESIGN.md](DESIGN.md).

Paste the **design brief** first in a new Stitch project, then each **screen prompt** one at a time in the same project, so every screen shares one style.
All the data in the prompts is real output from the demo shop. Real data keeps Stitch from inventing generic dashboard filler.

---

## 0. Design brief (paste first)

```
Design a web app called TagProof. It is a QA tool for marketing analytics tracking: it opens a shop website in real browsers, clicks through journeys (view product, add to cart, checkout, purchase, accept/reject cookies), records what Google Analytics 4, Meta Pixel, TikTok Pixel and Google Ads actually received, and compares it with a tracking plan. It runs on a schedule and tells the team what broke since the last scan.

Users: analytics engineers, marketing ops and QA people at e-commerce companies. They open it when an alert says "12 new problems", they want to know in 10 seconds what broke, where (which journey, which device, which tool) and whether it is new. They are technical and like dense, precise information, not marketing visuals.

Visual direction: a precise measuring instrument or a lab notebook, NOT a generic SaaS dashboard.
- Warm paper background (#F5F3EE), ink text (#1B1B18), secondary text #6B6A63, hairline rules #DAD6CC.
- Structure comes from typography, alignment and 1px rules, not from floating cards with shadows. Few or no cards; no drop shadows; corner radius 3px max.
- Type: IBM Plex Sans for UI text, IBM Plex Mono for every number, event name, parameter, URL and id. Tabular numbers. Sizes 12-14px for data, one large size only for the page title and key numbers.
- Color is reserved for meaning only: failing/error = vermilion #D2401F, warning = ochre #B7791F, passing/fixed = deep green #2F7D4F. Everything else is ink on paper. One accent for links and the primary button: ink-blue #1F4FBF.
- Status is shown as a small square marker + word ("■ Failing"), never as pastel pill badges.
- Dense tables with right-aligned mono numbers, row hover only, column headers in small caps.
- Icons: thin 1.5px line icons, used sparingly.
- Layout: narrow left rail (logo, Projects, New project, list of projects with status markers), content max width 1200px, generous left alignment, a top breadcrumb line.

Avoid: purple/indigo gradients, glassmorphism, big rounded cards with shadows, pastel badges everywhere, emoji, stock illustrations, hero sections, decorative charts, "AI sparkle" icons, centered marketing layouts.

Also design a dark variant later: background #151513, text #E8E6E0, same reserved status colors slightly lighter.
```

---

## 1. Projects overview

```
Screen: Projects overview (home).
Top: page title "Projects", a summary line in mono: "2 projects · 1 passing · 1 failing", primary button "New project" at the right.

A table (not cards), one row per project, columns:
Status | Project | Site | Last scan | Errors | Warnings | Trend (last 10 scans, tiny inline bar strip) | Schedule
Rows:
1. ■ Failing | Demo shop · production | shop.example.com | 2 min ago | 66 | 2 | strip: 66,0,0,66,66,66 | Every hour
2. ■ Passing | Demo shop · staging | staging.shop.example.com | 5 min ago | 0 | 0 | strip: 0,0 | Every day 06:00

Below the table, quiet help text: "A project = one site + journeys + tracking plan. Add one per environment (production, staging)."

Also show the empty state of this screen as a second frame: no table, a short three-step explanation in a numbered list: 1 Describe the journeys to click through, 2 Describe what each tool must receive (tracking plan), 3 Choose a schedule and where to send alerts. Button "Create your first project".
```

## 2. Project detail

```
Screen: Project detail for "Demo shop · production".
Header: title, status "■ Failing", a mono meta line: "shop.example.com · every hour, next in 59 min · alerts: Slack · devices: desktop-chrome, iphone". Right side: secondary button "Settings", primary button "Run scan now".

A row of 4 key figures separated by vertical hairlines (no cards):
Errors in last scan 66 (same as previous) | Warnings 2 (same as previous) | Hits captured 92 (4 journey runs) | Pass rate 33% (last 6 scans)

Chart: "Errors and warnings per scan", thin stacked bars per scan number (#1 66/2, #3 0/0, #4 0/0, #5 66/2, #6 66/2, #8 66/2), errors vermilion, warnings ochre, baseline and 3 faint gridlines, mono axis labels. Clicking a bar opens that scan.

Scan history table: Scan | Status | Trigger | Errors | Warnings | Hits | Started | Duration
#8 ■ Failing | Scheduled | 66 | 2 | 92 | just now | 20s
#6 ■ Failing | Manual | 66 | 2 | 92 | 5 min ago | 19s
#5 ■ Failing | Manual | 66 | 2 | 92 | 6 min ago | 19s
#4 ■ Passing | Deploy v1.4.2 | 0 | 0 | 74 | 6 min ago | 19s
#3 ■ Passing | Manual | 0 | 0 | 74 | 8 min ago | 18s
#1 ■ Failing | Manual | 66 | 2 | 92 | 12 min ago | 21s
```

## 3. Scan result (most important screen)

```
Screen: Scan result "Scan #5" of project "Demo shop · production". This is where users land from an alert.

Header: "Scan #5", "■ Failing", mono meta: "manual · finished 1 min ago · took 19s". Buttons: "Open full report" (secondary), "Run again" (primary).

A change banner, full width, left vermilion rule, no background fill: "68 new problems since scan #4 — something changed on the site or in the tag manager between the two scans." Link "Compare with #4".

Key figures in one line: Errors 66 · Warnings 2 · Hits 92 · New 68 · Fixed 0.

Tabs: New 68 | Still open 0 | Fixed 0 | All 68.
Toolbar: search field "Filter by text, event, journey", toggles Errors / Warnings, filter by tool (GA4, Meta, TikTok, Google Ads), filter by device (desktop-chrome, iphone), "Expand all".

Findings grouped by rule, each group is a collapsible section with a header line: severity marker, rule name, rule id in mono, count.
Group 1: ■ ERROR  Ignores cookie consent  consent_violation  16 findings. Rows (message | journey | device):
- GA4 sent "page_view" before the user answered the cookie banner without Consent Mode (no gcs signal) | Browse with cookies rejected | desktop-chrome
- Meta Pixel sent "PageView" after the user rejected cookies | Browse with cookies rejected | iphone
- GA4 sent "view_item" after the user rejected cookies without Consent Mode | Browse with cookies rejected | desktop-chrome
Group 2: ■ ERROR  Missing event  missing_event  12 findings:
- Step "Pay" expected ga4.purchase, nothing was sent | Purchase with cookies accepted | iphone
Group 3: ■ ERROR  Wrong parameter  param_mismatch  9 findings:
- ga4.purchase "value" is a string "49.90", the plan says number | Purchase with cookies accepted | desktop-chrome
Group 4: ■ ERROR  Duplicate event  duplicate_event  4 findings:
- Meta Pixel "Purchase" sent twice in the same step, without event_id for deduplication | Purchase with cookies accepted | desktop-chrome
Group 5: ■ WARNING  Personal data in hit  pii_in_hit  2 findings:
- GA4 page_location contains an email address (j***@example.com) | Newsletter sign-up | iphone

One finding expanded shows details in mono: the expected vs received parameters side by side (expected: value number, currency "EUR", transaction_id string / received: value "49.90", currency "EUR", transaction_id missing), the request URL truncated, and a "Root cause" note: "GTM tag 'GA4 – purchase' reads {{DLV – value}} which is pushed as text by the checkout page."

Also design the "running" state of the same screen: header with a small progress indicator "Scanning… journey 2 of 4 on iphone", the list replaced by a step log that grows.
```

## 4. New project / settings form

```
Screen: "New project" form, a single long page with sections separated by hairlines, section title + short explanation in a left column, fields on the right.

Section "Site": Project name (Demo shop · production), Site URL (https://shop.example.com, helper: overrides base_url in the journeys file), Devices as toggle chips: Desktop Chrome (on), Desktop Safari, Desktop Firefox, iPhone (on), Android, iPad.

Section "Journeys": a code editor (mono, line numbers, file name tab "journeys.yaml", buttons "Insert starter" and "Upload file") with this content:
base_url: https://shop.example.com
devices: [desktop-chrome, iphone]
journeys:
  - name: Purchase with cookies accepted
    steps:
      - name: Open home page
        goto: /
        expect: [ga4.page_view]
      - name: Accept cookies
        click: "#accept-cookies"

Section "Tracking plan": same editor for "tracking-plan.yaml", with an inline validation error under it in vermilion: "line 14: events[2].params.value: unknown type 'numbr' (use number, string, boolean, array)".

Section "Schedule and alerts": select "Run automatically" (Every hour / Every day at 06:00 / After each deploy only / Custom cron), Alert webhook URL, Deploy hook URL read-only with Copy button and helper "POST to this URL from CI after a deploy".

Footer: Cancel, primary "Create project".
Also show a "Danger zone" section at the bottom for the settings variant: "Delete project — type the project name to confirm", with a red outline button.
```

---

## After generating

For each screen, export the HTML (code view) and save it as `docs/ui/stitch/<screen>.html`, for example `scan.html`. I convert it into the Go templates and the CSS; no Tailwind CDN or external fonts at runtime, because the service has a strict CSP.
