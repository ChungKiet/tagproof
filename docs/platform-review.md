# What a review by Google and Shopify needs

For whoever registers the apps and sends them in. Google and Shopify decide separately, about different things: a yes from
one says nothing about the other. Requirements were read on 27 December 2026. Read them again on the day you submit.

| | Google sign-in | Shopify app |
|---|---|---|
| Code | written, tested against a simulation | written, tested against a simulation |
| Used with a real account | no | no |
| Submitted | no | no |
| Decision | none | none |

**Until there is a decision**, `TAGPROOF_GOOGLE_APP` stays `testing` or `unverified`, and nothing calls TagProof verified,
approved or a partner. Both ways to connect with a key of your own work without any review.

## What both need first

| | State |
|---|---|
| a domain of your own, with HTTPS, and a server on it that stays up | missing |
| a homepage that says what TagProof does, open without a sign-in: start the server with `-public-audit`, then it is `/audit` | built |
| a privacy policy on the same domain: `/privacy`, linked from the homepage and the sign-in page | built. **It describes the software. Whoever runs the server is responsible for it and should have it read by somebody who knows the law of their country** |
| an address for support: `TAGPROOF_CONTACT` | built; the address is missing |
| proof that deletion works | tests below; still to be repeated with real accounts |

## Google

### What it asks for, and why

| Scope | What TagProof does with it | Why less is not enough |
|---|---|---|
| `https://www.googleapis.com/auth/analytics.readonly` | lists the properties the person can see (Admin API, `accountSummaries.list`), so that they can choose one. Reads one report from it (Data API, `runReport`): transaction ID, day, purchases and revenue | it is the narrower of the two scopes `runReport` accepts; the other one can also change things |

No sign-in name, email or profile is asked for: signing in with Google does not open an account in TagProof.

### Its data

| | |
|---|---|
| Stored | the lasting key, encrypted (AES-256-GCM) and bound to its project; the report by day; the name, time zone and currency of the property |
| Stored for a short time | the list of properties: 30 minutes to choose, deleted within the hour |
| Shown to | members of the workspace |
| Sent on | to nobody. Not sold, no advertising, no training of models |
| Deleted | with *Disconnect*, with the project or the workspace, or after `TAGPROOF_KEEP_DAYS` |
| Access ended at Google | with *Disconnect*, unless another project of the server was connected with a Google sign-in |

### Steps

1. In a Google Cloud project enable the *Google Analytics Data API* and the *Google Analytics Admin API*.
2. *Branding*: name, logo, support address, homepage and privacy policy, all on your domain. The domain must be yours in
   Search Console, with an account that is owner or editor of the project.
3. *Data access*: add the one scope. **Look at what the console calls it: non-sensitive, sensitive or restricted.** The pages we
   read do not say, and what follows depends on it. The steps below are those for a sensitive scope.
4. *Clients*: a *Web application* with the redirect address `https://your-server/oauth/google/back`.
5. Publishing status *Testing*: up to 100 people you name, and access ends after 7 days. Go through the table
   [Test it with real accounts](#test-it-with-real-accounts) now.
6. Publish, then send it in for verification with the justification and the video. Google says up to 10 days; plan for
   questions. An app that is published and not verified shows a warning, and 100 new people can use it in total.

### Justification, to paste

> TagProof checks whether a web shop's purchases arrive in Google Analytics. The user picks one of their GA4 properties
> (accountSummaries.list), and TagProof reads one report from it with runReport: transaction ID, date, purchases and
> revenue. It compares these with the shop's own orders and lists orders that Google Analytics did not record.
> analytics.readonly is the narrowest scope runReport accepts. TagProof never writes to Google Analytics, and it does not
> request the user's profile or email address.

### Video

Unlisted on YouTube, in English, with the language of the consent page set to English:

1. The homepage on your domain, and the privacy policy it links to.
2. Sign in to TagProof, open a project, *Real data → Connect GA4*.
3. *Sign in with Google*. Stop on the consent page: the name of the app, the permission, and the client ID in the address bar
   must be readable.
4. Agree. Choose the property. Show name, time zone, currency and the purchases of seven days. Confirm.
5. The comparison: an order that is in the shop and not in Google Analytics. Say that this is what the scope is for.
6. *Disconnect*, and show at myaccount.google.com/connections that the access is gone.

Use a test shop and a test property. No real customer, no key and no password may be in the picture.

### Not checked yet

- The category of the scope (step 3).
- The *Sign in with Google* button uses Google's logo, colours and words. It does not use the font Google asks for, because
  TagProof loads no fonts from Google. Replace it with an image from Google's
  [branding page](https://developers.google.com/identity/branding-guidelines) if the review objects.

## Shopify

### Public or custom

An app for one shop, or for the shops of one organization, needs no review; it still has to ask for customer data in the
Dev Dashboard. An app that shops of strangers install is **public** and goes through the review below.

### What it asks for, and why

| Access | What TagProof does with it | Why less is not enough |
|---|---|---|
| `read_orders` | reads id, number, time, status, payment method, amounts, currency and sales channel of orders of the last 60 days | there is no scope for fewer fields of an order |
| `read_all_orders` | the same for older orders. **Off by default; do not ask for it in the first submission** | needs a reason of its own, and Shopify's yes before |
| Protected customer data, level 1 | orders count as customer data, also without names | |
| Level 2: name, address, phone, email | **not asked for, not read** | |

### Its data

| | |
|---|---|
| Stored | the fields above by day; the name, time zone and currency of the shop; the keys, encrypted. The access key lasts an hour and is renewed |
| Shown to | members of the one workspace the shop belongs to |
| Sent on | to nobody |
| App removed | the key is deleted at once, the orders and the comparisons made with them with `shop/redact`, at the latest after 28 days. Shopify allows 30 |
| Customer asks what is stored | shown on the page of the connection; the owners of the workspace get an email |
| Customer wants to be forgotten | their orders and the comparisons that name them are deleted, and they are not loaded again |

### Requirements, and what stands behind them

Tests are in `server/internal/api/apps_test.go` and run on every push, against the simulation.

| Requirement | Evidence |
|---|---|
| consent page right after installing and after installing again, nothing before it | `TestInstallBeginsInTheShop` |
| a shop ends up in the workspace that connected it, and in no other | `TestInstallInTheShop`, `TestSignInsCannotBeStolen` |
| the three compliance topics and `app/uninstalled`; a wrong signature gets 401 | `TestShopifyAsksForData` |
| answers within five seconds | the message is only written down; the work is done afterwards |
| a shop that left is deleted in time; one that came back is not | `TestShopsThatLeft` |
| expiring keys for public apps | asked for with `expiring=1`, renewed and stored before use |
| GraphQL only | `server/internal/pull/shopify.go` |
| only the scopes that are needed | the table above |

### Steps

1. A partner account and an app in the Dev Dashboard, set up like [shopify.app.toml](shopify.app.toml).
2. *Protected customer data access*: level 1, with the reason *compare orders with web analytics*. No level 2 field.
3. Install it in a development store and go through the table below.
4. The listing: name, icon, pictures, what it does and does not do, prices. **If you charge shops for it, that has to go
   through Shopify's billing. TagProof has none; submit it as free or build that first.**
5. An address for emergencies, a screencast, and a sign-in for the reviewer without a second factor.
6. Send it in. Write each answer into the table [Decisions](#decisions).

### Text for the reviewer, to paste

> TagProof finds orders that web analytics did not record. After installing, the merchant picks a project, sees the shop's
> name, currency and number of recent orders, and confirms. TagProof then reads orders (no names, emails, phones or
> addresses) every six hours and lists the ones Google Analytics does not have. It changes nothing in the store.
> To test: open the app from Apps, sign in with the credentials below, press Connect next to "Review shop", then Yes, use it.

### Screencast

Install from the shop → consent page → sign in → choose the project → confirm → the comparison with one missing order →
remove the app in the shop → the connection says *needs you* and why.

### Not checked yet

- That Shopify opens the consent page this way with `use_legacy_install_flow = true`. It is supported, and Shopify recommends
  its own installation instead. If the review asks for that, the way an app gets its first key has to be rebuilt.
- What Shopify sends if an app is removed and installed again within 48 hours. If a
  `shop/redact` still comes, TagProof keeps what the workspace has that uses the shop now, and deletes the rest.

## Test it with real accounts

Before anything is submitted, with a development store and a test property. Write the date and what you saw, and no key.

| | What must happen | Google | Shopify |
|---|---|---|---|
| Say no | nothing is connected, the page says why | | |
| Leave the box of the permission empty | the same, and which box | | – |
| Take the wrong property, then the right one | the second is used, nothing of the first is loaded | | – |
| Use the back button, or the address a second time | *This sign-in cannot go on* | | |
| Take the access back, or remove the app | *needs you* at the next load, the reason, no order called missing | | |
| Connect again | works, and the days that were here still are | | |
| Leave it for 8 days (test phase of Google) | *needs you*, sign in again | | – |
| Leave it for two hours | the key was renewed, loading goes on | | |
| Ask for a customer's data, then to forget them | shown, then gone | – | |
| Disconnect | the loaded data is gone. At Google the access too; in the shop you remove the app | | |

## Decisions

| Date | Platform | Sent in | Answer | What was changed |
|---|---|---|---|---|
| | | nothing yet | | |

## Sources

- Google: [sensitive scopes](https://developers.google.com/identity/protocols/oauth2/production-readiness/sensitive-scope-verification),
  [verification](https://support.google.com/cloud/answer/13463073),
  [requirements](https://support.google.com/cloud/answer/13464321),
  [testing and publishing](https://support.google.com/cloud/answer/15549945),
  [user data policy](https://developers.google.com/terms/api-services-user-data-policy),
  [sign-in on a web server](https://developers.google.com/identity/protocols/oauth2/web-server)
- Shopify: [requirements of the store](https://shopify.dev/docs/apps/launch/shopify-app-store/app-store-requirements),
  [privacy webhooks](https://shopify.dev/docs/apps/build/compliance/privacy-law-compliance),
  [protected customer data](https://shopify.dev/docs/apps/launch/protected-customer-data),
  [authorization code grant](https://shopify.dev/docs/apps/build/authentication-authorization/authenticate-standalone-apps),
  [configuration](https://shopify.dev/docs/apps/build/cli-for-apps/app-configuration)
