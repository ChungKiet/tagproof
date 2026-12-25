# TagProof with n8n

Three ready-made [n8n](https://n8n.io) workflows. TagProof finds what is wrong with your tracking; n8n connects it to the tools around it. TagProof works without them.

| File | What it does | Accounts needed |
|---|---|---|
| [1-orders-vs-ga4.json](1-orders-vs-ga4.json) | Every morning, compares the online orders of a Shopify shop with the purchases GA4 recorded: missing, counted twice, wrong value | Shopify app, Google service account |
| [2-scan-after-change.json](2-scan-after-change.json) | Scans as soon as a new Google Tag Manager version or another Shopify theme goes live, and names it in the alert. **The service does this itself now**: turn on *Scan when GTM or the theme changes* in the project. Use the workflow only as a base for your own version, not together with the switch | none |
| [3-errors-to-google-sheets.json](3-errors-to-google-sheets.json) | Keeps every tracking error as a row in Google Sheets: *To fix*, *Fixed*, *Broken again* | Google service account |

## Set up

You need a running [TagProof service](../README.md#as-a-service-scheduled-scans-history-and-alerts) with a project, and n8n (tested with 2.17.8, self-hosted).

1. In n8n, create a workflow and choose **Import from file** in its menu.
2. Open the **Settings** node and fill in your values. `project_id` is the number in the address of the project page (`/projects/1`).
3. Create the credentials below and choose them in the nodes that ask for one.
4. Run it once by hand (workflows 1 and 3), then publish it so that the schedule starts.

Keep keys in n8n credentials only. The Settings node is part of the workflow file, so never put a key there.

If n8n runs in Docker or in the cloud, `127.0.0.1` is not your TagProof server: use an address n8n can reach.

### TagProof token (all three)

Credential type **Header Auth**. Name: `Authorization`. Value: `Bearer ` followed by the token you started the TagProof service with.

### Shopify app (workflow 1)

1. In the Shopify Dev Dashboard, create an app with the scope `read_orders` and install it on the shop. The app and the shop must belong to the same organization; a development store has to be created in the Dev Dashboard too.
2. Orders count as protected customer data. In the app, open Settings > Access requests > Protected customer data access, and request access to the data itself. The workflow reads no name, address, email or phone.
3. In n8n, create a credential of type **Custom Auth** with this JSON:

```json
{ "body": { "client_id": "your client id", "client_secret": "your client secret" } }
```

The workflow asks Shopify for a fresh access token on every run, because these tokens last 24 hours. That token is stored with the run in the n8n execution history, so limit who can open it.

### Google service account (workflows 1 and 3)

1. In a Google Cloud project, turn on the **Google Analytics Data API** and, for workflow 3, the **Google Sheets API** and **Google Drive API**. Create a service account and a JSON key for it.
2. In n8n, create a credential of type **Google Service Account API** with the email and private key from that file. Turn on *Set up for use in HTTP Request node* and enter the scope `https://www.googleapis.com/auth/analytics.readonly`.
3. In GA4, open Admin > Property access management and add the service account's email as a viewer.
4. Share the Google Sheet with the same email as an editor.

## Good to know

**1. Orders vs GA4**

- Orders of the last two days are left out, because GA4 can need 48 hours to finish a day. The period can be up to 55 days: Shopify shows apps the last 60 days of orders.
- Only orders with the source `web` are compared. Orders from the till, drafts and subscriptions never pass the website. If your shop is headless, add its source to `sources`; `*` takes all.
- The transaction id may be the order name (`#1001`), the long order id or the confirmation number.
- `order_value` is `auto`: Google defines the GA4 value as the goods without shipping and tax, but many shops send the order total. TagProof compares with the amount most purchases agree with and reports the ones that differ. Set `total` or `subtotal` to decide it yourself.
- A few percent of missing orders is normal: some visitors refuse cookies or block tracking. Look for a jump, not for zero.
- On a development store every order is a test order: set `include_test_orders` to true there.

**2. Scan after a change**

- It reads the public page only. Edits inside the same theme are not seen, and neither are changes in other tools.
- A change counts after two checks in a row, so a scan starts 15 to 30 minutes after it.
- The alert says *First scan after: …*. That is the first suspect, not a proof.

**3. Errors to Google Sheets**

- The first row of the sheet must be: `Key`, `Status`, `Site`, `Problem`, `Where`, `Found`, `Fixed`, `Report`. Your own columns can follow.
- An error is set to *Fixed* only when the same visit ran again without it, not when the visit broke off.
- It updates every morning. To update at once, enter the production address of the *TagProof alert* node as the webhook of the TagProof project. A project has one webhook, so this replaces a Slack address there. Alerts by email can go out next to it.

**When a workflow itself fails**, for example because a key expired, n8n shows it under Executions. To get a message, choose an error workflow in the workflow's settings in n8n.

## Tested how

`node scripts/test-n8n.mjs` runs the three files in a real n8n against a real TagProof server and the demo shop. Shopify, Google Analytics, Google Sheets and Google Tag Manager are simulated on the same machine, so signing in to the real services is not covered by that test.
