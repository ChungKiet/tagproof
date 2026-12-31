# Changelog

What changes for somebody who uses TagProof. No version has been released yet: everything below is on `main`.

## Unreleased (0.1.0)

### What it does

- **Audit** a shop from its address: cookie choice, shop events up to the checkout, data quality, on desktop and phone.
  It never buys and leaves no enquiry.
- **Check** journeys against a tracking plan, by hand, in CI or on a schedule. Alerts by email or webhook when something
  new breaks, and *fixed* only when the same step was done again.
- **Compare** the orders of a shop with what GA4 and other tools recorded, from files or loaded from Shopify and GA4.
- **Explain** why an event is missing from the Tag Manager container.
- A service with workspaces, roles, share links, one-page summaries and tickets for a developer. Also a Chrome extension, a
  WordPress plugin, a GitHub Action and n8n workflows.

What was tested, and what was not, is in [docs/verification.md](docs/verification.md).

### Changed lately

- **New:** *Where to look first* in a comparison: the days, devices, browsers and channels in which more orders are missing than
  elsewhere, with the number of orders, what they were worth, when it began and which order to follow. The page of the
  comparison adds what the checks of the site saw around then: a deploy, a new container version, a new problem
  ([how it is worked out](docs/reconciliation-data.md#where-to-look-first)).
- **New:** *Trace one order* on the page of a comparison, or `tagproof-recon report --trace-order`: one order in the shop, in
  the browser and in GA4, side by side, with what to check next. The files are read once and not kept.
- **New:** *Download fix verification* after *Check again*: a sheet for each finding with what was seen before and after, and
  room for a person to accept the fix. It can only be accepted when both checks can be compared.
- **New:** free audits for approved websites, with a limit for each visitor and links that end after 24 hours. Off unless
  you turn it on ([docs/demo-preview.md](docs/demo-preview.md#optional-free-checks-for-approved-sites)).
- **Changed:** a step that names an order event is watched for 10 seconds instead of 5, to see an order sent again. Such steps
  take longer. `late_events_ms` still sets the time for all steps.
- **Changed:** a report opened with a share link has no pictures of the pages, and an audit by a visitor takes none. Pictures
  in other reports cover images, video and canvas. `tagproof audit --no-screenshots` leaves them out.
- **Changed:** a finding of an audit is only *fixed* when the new visit made the same cookie choice on the same website and saw
  the event once.
- **Fixed:** a GA4 report downloaded in Vietnamese was refused, and the days that a report in any language but English
  covers were not seen ([details](docs/reconciliation-data.md#reports-in-another-language)).
- **Fixed:** a script that closes its connection after each call could lose the answer of an API call that was carried out,
  and would then send it again. Python's `urllib` does this. Calls without a use for their body were affected, such as
  starting a scan or a comparison.
- **Fixed:** a journey could open files of the machine it runs on (`goto: file:///...`). Only http and https now.
- **Fixed:** orders outside the days of a tool's file were reported as lost. They are *not compared*, with the reason.
- **Fixed:** events that a page sends only while it closes were not seen, and could reach the vendor.
- **New:** people can make an account by themselves, if the server is started with `-signup`.
- **New:** a server with HTTPS and a backup every night, set up with one script ([docs/hosting.md](docs/hosting.md)).

### Before you upgrade

- The database is brought up to date at the first start. It is tried on a copy first, and a copy of the old one is left for
  the way back ([docs/pilots.md](docs/pilots.md#back-up-restore-upgrade-go-back)). Results found after the upgrade are not in it.
- Daily checks written by an audit before 25 December 2026 miss page views and late cart events. Upgrade their plan.
- Projects made in the form before 26 December 2026 do not insist on their required events. Set the requirements again.
