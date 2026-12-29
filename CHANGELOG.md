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
