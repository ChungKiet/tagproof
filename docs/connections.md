# Connect Shopify and GA4

Reconciliation compares the orders of a shop with the purchases GA4 has. Both can come as files. With a connection
TagProof fetches them itself, every six hours, and the comparison can run every day without anybody exporting anything.

**State of this feature.** It was written after the documentation of Shopify and Google and is tested against simulated
answers. It has not been used with a real shop or property yet. If a connection says something that is not true, use the
file import and report it.

## Shopify

Done by whoever owns the shop, on *Real data → Connect Shopify*:

1. In the [Dev Dashboard](https://dev.shopify.com/dashboard), in the organization that owns the shop: *Apps → Create app
   → Start from Dev Dashboard*.
2. On the *Versions* page write `read_orders` under *Scopes* and nothing else. Click *Release*.
3. *Settings → Access requests → Protected customer data access → Manage*: ask for customer data, and leave name, email,
   phone and address out. Orders count as customer data even without them.
4. *Install app*, and choose the shop.
5. Type the address of the shop, the client ID and the client secret into TagProof.

- **App and shop must belong to the same organization.** An agency cannot use one app of its own for the shops of its
  clients: each client makes one, or invites you to theirs.
- **60 days.** With `read_orders` alone Shopify shows the orders of the last 60 days, and leaves older ones out without
  saying so. TagProof therefore asks for 59 days. Days that were loaded once stay. For older orders add
  `read_all_orders`.
- If the app may do more than read orders, the preview lists what else it may do. TagProof uses none of it.

TagProof asks for the ids, times, status, payment method, amounts, currency and sales channel of each order, and for the name, time zone
and currency of the shop. It does not ask for
the customer, the address, the email or the products.

## GA4

Needs an administrator of the property, on *Real data → Connect GA4*:

1. In a [Google Cloud](https://console.cloud.google.com/) project enable the *Google Analytics Data API*.
2. *IAM and admin → Service accounts*: create one. It needs no role in the project.
3. *Keys → Add key → Create new key → JSON*. Some organizations do not allow such keys. Use the file import then.
4. In Google Analytics, *Admin → Property access management*: add the address of the service account as a **Viewer**.
5. Give TagProof the property ID (a number, not the `G-` measurement ID) and the key file.

**This is a report, not a list of events.** The Data API gives totals for each transaction id and day: how many
purchases and how much revenue. So it cannot say at what second a purchase came, from which browser, or whether it was
sent twice by the page or by the server. GA4 may also hold back small numbers, put rows together as `(other)` or answer
from a sample. TagProof refuses a day for which GA4 says so, or marks it, and never fills the gap by guessing. For single
events use the BigQuery export.

## What the page tells

| State | Meaning |
|---|---|
| up to date | every day that is over is here |
| loading | it is being fetched; days appear one by one |
| waiting | the source is busy, down, or gave a day that cannot be used. TagProof tries again by itself |
| needs you | the key, a permission or the bill of the shop. Nothing is asked again until you press *Load now* or give a new key |
| not used | a file or an address is compared instead. *Use it again* brings the connection back |

**A day that is not here is never a lost order.** Its orders are listed as *not compared*, and the comparison names the
days. If a source is two days behind, or needs you, the comparison reports that once, as a problem of the source.

## How it is loaded

- By whole days in the time zone of the source. A day is stored when all its pages are there, or not at all.
- What failed or was cut off is fetched next time. Loading twice changes nothing: a day replaces itself.
- A GA4 day is loaded again until three days have passed, because Google may still change it. A Shopify day is loaded
  again when one of its orders was changed: paid, cancelled or refunded. An order that is *deleted* in Shopify leaves no
  such trace and stays until its day is loaded again.
- An answer that suddenly says less (nothing, or fewer rows than before) does not replace a good day. If the source says
  so for a week, it is believed.
- If a source asks to wait, TagProof waits. It tries a request three times and then leaves it for the next load.
- Loading has nothing to do with scans of the website. The comparison runs when you say, or on its own schedule, and
  takes what is there.

## Keys

- They are encrypted in the database (AES-256-GCM) and bound to their project. They are not shown again, not in the API,
  not in the log and not in a report.
- They are sent only to `<shop>.myshopify.com` and to Google. Addresses inside a key file are ignored.
- The key that opens them is made at the first start, in `secret.key` in the data directory. **Whoever has the database
  and this file can read them.** To keep them apart, set `TAGPROOF_SECRET_KEY` (at least 32 random characters) and keep
  it outside the data directory. If it is lost, connect again; nothing else depends on it.
- Before you confirm that it is the right shop, nothing is loaded. A key that is not confirmed is deleted after an hour.
- *Disconnect* deletes the key and everything loaded with it. Finished comparisons stay. Then uninstall the app, or
  delete the service account: only that makes the key worthless.

## Try it without a shop

```bash
cd server && go run ./internal/pull/fakeapi/run -addr 127.0.0.1:4730 -keys /tmp    # writes shopify.json and ga4-key.json
TAGPROOF_TEST_SHOPIFY=http://127.0.0.1:4730 TAGPROOF_TEST_GOOGLE=http://127.0.0.1:4730 ./tagproof-server ...
```

With these two settings the server talks to the simulation and warns about it in its log. Do not set them otherwise.

## Sources

Read on 26 December 2026. Shopify's API version `2026-10` is supported until October 2027.

- Shopify: [client credentials grant](https://shopify.dev/docs/apps/build/authentication-authorization/access-tokens/client-credentials-grant),
  [access scopes](https://shopify.dev/docs/api/usage/access-scopes),
  [protected customer data](https://shopify.dev/docs/apps/launch/protected-customer-data),
  [limits](https://shopify.dev/docs/api/usage/limits)
- Google: [runReport](https://developers.google.com/analytics/devguides/reporting/data/v1/rest/v1beta/properties/runReport),
  [quotas](https://developers.google.com/analytics/devguides/reporting/data/v1/quotas),
  [data freshness](https://support.google.com/analytics/answer/11198161)
