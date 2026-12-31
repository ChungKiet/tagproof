# Connect Shopify and GA4

Reconciliation compares the orders of a shop with the purchases GA4 has. Both can come as files. With a connection
TagProof fetches them itself, every six hours, and the comparison can run every day without anybody exporting anything.

There are two ways to connect. Whoever runs the server can register **an app** at Google and Shopify once; then the people
who use it sign in and agree, without making a key. Without an app, or if you prefer, **a key of your own** does the same.

**State of this feature.** It was written after the documentation of Shopify and Google and is tested against simulated
answers. With a key of your own TagProof has read one real development store and its GA4
property (27 December 2026): both test orders were in GA4, with the same number, the same minute and the same value of the
goods. That day they were still *too recent* to judge. On 28 December, with GA4 done, a new comparison settled them: two of two
received, none missing, repeated or with another value. Two orders show that the way works, not how exact it is with many. The two apps have not been used with a real shop or property yet, and neither has been
reviewed by Google or Shopify: [what a review needs](platform-review.md). If a connection says something that is not true, use the
file import and report it.

## With an app

### Sign in with Google

*Real data → Connect GA4 → Sign in with Google*. Google asks whether TagProof may see your Analytics data. Then you choose
the property from a list, see its name, time zone, currency and the purchases of the last seven days, and confirm.

- **You say no, or leave the box empty:** nothing is connected, and the page says so.
- **You took the wrong property:** *No, choose another property*, up to 30 minutes after the sign-in. Later, sign in again.
- **The access ends**, because you took it back at Google, changed your password or the app is in its test phase (7 days):
  the connection says *needs you*. Sign in again. What was loaded stays, as long as it is the same property.
- **Disconnect** deletes the key and the loaded purchases, and ends the access at Google. Google can only end all that one
  person allowed at once. If another project of this server was connected with a Google sign-in, TagProof leaves the access
  as it is and says where you can remove it: [myaccount.google.com/connections](https://myaccount.google.com/connections).

### Install the app in Shopify

Begin in TagProof (*Real data → Connect Shopify → Install in Shopify*) or in the shop (*Apps → TagProof*). From the shop you
choose the project afterwards; you have an hour, then open the app again.

- **A shop belongs to one workspace.** Several projects there can use it. In another workspace the page says that it is
  taken, and not by whom. Disconnect it there, or remove the app and install it again.
- **You remove the app:** the key ends at once, the connection says *needs you* and the owners of the workspace get an
  email, if the server sends any. The orders, and the comparisons made with them, are deleted when Shopify asks for it (it
  does after 48 hours), and after 28 days at the latest. Install it again before that and everything goes on.
- **A customer wants to know what is stored:** the page of the connection shows which of their orders are here, for 90 days.
  You answer the customer.
- **A customer wants to be forgotten:** their orders are deleted, with the purchases of the same number in GA4's data here.
  Comparisons that name them are deleted and one is made again. They are not loaded again: a keyed fingerprint of the
  number is kept for that, not the number. **Not covered:** files you uploaded yourself, reports you already sent, and your
  backups.

### Set it up on your server

The server needs a public address with HTTPS, given as `-public-url`.

| Variable | |
|---|---|
| `TAGPROOF_GOOGLE_CLIENT_ID`, `TAGPROOF_GOOGLE_CLIENT_SECRET` | an OAuth client of the type *Web application*, with the redirect address `https://your-server/oauth/google/back`, in a project with the *Google Analytics Data API* and the *Google Analytics Admin API* enabled |
| `TAGPROOF_GOOGLE_APP` | what Google says about your app: `testing` (default), `unverified` or `verified`. The page tells people what to expect. Do not write `verified` before Google does |
| `TAGPROOF_SHOPIFY_CLIENT_ID`, `TAGPROOF_SHOPIFY_CLIENT_SECRET` | an app in the Dev Dashboard, set up like [shopify.app.toml](shopify.app.toml) |
| `TAGPROOF_SHOPIFY_ALL_ORDERS` | `1` also asks for `read_all_orders`. Only after Shopify allowed it for your app |
| `TAGPROOF_CONTACT` | the email address on the page `/privacy` |

How it is kept safe: what comes back from Google or a shop counts once, for ten minutes, in the browser and for the person
that began it. Answers and messages of Shopify are taken only with its signature. The keys to a shop last an hour and are
replaced by themselves; a shop whose projects are paused is renewed as well.

## With a key of your own

### Shopify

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

### GA4

Needs an administrator of the property, on *Real data → Connect GA4*:

1. In a [Google Cloud](https://console.cloud.google.com/) project enable the *Google Analytics Data API*.
2. *IAM and admin → Service accounts*: create one. It needs no role in the project.
3. *Keys → Add key → Create new key → JSON*. Some organizations do not allow such keys. Use the file import then.
4. In Google Analytics, *Admin → Property access management*: add the address of the service account as a **Viewer**.
   *This email doesn't match a Google Account* comes for some new service accounts although the address is right. Try again
   after a few hours, or let the administrator add it with Google's own form for
   [accessBindings.create](https://developers.google.com/analytics/devguides/config/admin/v1/rest/v1alpha/properties.accessBindings/create):
   parent `properties/PROPERTY_ID`, body `{"user": "ADDRESS", "roles": ["predefinedRoles/viewer"]}`.
5. Give TagProof the property ID (a number, not the `G-` measurement ID) and the key file.

**This is a report, not a list of events.** The Data API gives totals for each transaction id and day: how many
purchases and how much revenue. So it cannot say at what second a purchase came, from which browser, or whether it was
sent twice by the page or by the server. GA4 may also hold back small numbers, put rows together as `(other)` or answer
from a sample. TagProof refuses a day for which GA4 says so, or marks it, and never fills the gap by guessing. For single
events use the BigQuery export.

**Two months.** A new property keeps events for two months, and Google marks a report about earlier days as cut off.
TagProof then says how many days there are and stops asking for older ones; what it loaded before stays. For longer periods
let an administrator choose 14 months under *Admin → Data retention*, before the first load.

**A shop you are still testing.** Orders paid with the test gateway are left out. To compare them, take `test` out of the
statuses that are left out, on *Real data → Data sources*.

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

### Interface or file

Both ways were tried on our development store and its GA4 property for 1 to 28 December 2026, with the two test orders
described in [verification](verification.md). Measured on 31 December 2026 from a home connection in Vietnam.

| | Shopify Admin API | Shopify file | GA4 Data API | GA4 file |
|---|---|---|---|---|
| Orders found by their full id | 2 of 2 | 2 of 2 | 2 of 2 | 2 of 2 |
| Difference in value | none | none | none | none |
| First load | 59 days in 25 to 26 s | read in under 1 ms | 61 days in 27 to 45 s | read in under 1 ms |
| Later loads | 1.3 to 1.4 s, nothing new | a person exports it again | 2.6 to 2.9 s, the last 3 days again | a person exports it again |
| Says which days it covers | yes, day by day | no | yes, day by day | yes, in its first lines |
| Reaches back | about 60 days with the usual permission | what you choose | what the property keeps | what you choose |

First loads ask for one day at a time, so the time grows with the days. A shop with many orders needs more pages for each
day: that was not measured. The time a person needs to export a file was not measured either. The server writes the days and the
time of each load to its log (`source loaded`).

## Keys

These hold for keys you made and for the access an app was given.

- They are encrypted in the database (AES-256-GCM) and bound to their project. They are not shown again, not in the API,
  not in the log and not in a report.
- They are sent only to `<shop>.myshopify.com` and to Google. Addresses inside a key file are ignored.
- The key that opens them is made at the first start, in `secret.key` in the data directory. **Whoever has the database
  and this file can read them.** To keep them apart, set `TAGPROOF_SECRET_KEY` (at least 32 random characters) and keep
  it outside the data directory. If it is lost, connect again; nothing else depends on it.
- Before you confirm that it is the right shop, nothing is loaded. A key that is not confirmed is deleted after an hour.
- *Disconnect* deletes the key and everything loaded with it. Finished comparisons stay. Then uninstall the app, or
  delete the service account: only that makes a key you made worthless.
- **After a restore from a backup, install the Shopify app again.** Its keys change every hour, and the one in the backup
  has been replaced since. Google sign-ins and keys you made go on working.

## Try it without a shop

```bash
cd server && go run ./internal/pull/fakeapi/run -addr 127.0.0.1:4730 -keys /tmp    # writes shopify.json and ga4-key.json
TAGPROOF_TEST_SHOPIFY=http://127.0.0.1:4730 TAGPROOF_TEST_GOOGLE=http://127.0.0.1:4730 ./tagproof-server ...
```

For the app and the sign-in as well, set `TAGPROOF_GOOGLE_CLIENT_ID` and `TAGPROOF_SHOPIFY_CLIENT_ID` to `fake-app` and both
secrets to `fake-app-secret`. The simulated consent page offers *allow*, *untick* and *deny*. To begin in the shop, open
`http://127.0.0.1:4730/-/open?to=http://127.0.0.1:8080`. To remove the app: `curl -X POST` to `/-/remove?to=…`.

With these settings the server talks to the simulation and warns about it in its log. Do not set them otherwise.

## Sources

Read on 26 and 27 December 2026. Shopify's API version `2026-10` is supported until October 2027.

- Shopify: [client credentials grant](https://shopify.dev/docs/apps/build/authentication-authorization/access-tokens/client-credentials-grant),
  [access scopes](https://shopify.dev/docs/api/usage/access-scopes),
  [protected customer data](https://shopify.dev/docs/apps/launch/protected-customer-data),
  [limits](https://shopify.dev/docs/api/usage/limits)
- Google: [runReport](https://developers.google.com/analytics/devguides/reporting/data/v1/rest/v1beta/properties/runReport),
  [quotas](https://developers.google.com/analytics/devguides/reporting/data/v1/quotas),
  [data freshness](https://support.google.com/analytics/answer/11198161)
- The apps: see [platform-review.md](platform-review.md#sources)
