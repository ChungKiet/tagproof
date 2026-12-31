# What the numbers mean when orders are compared with analytics

Two systems can both be right and still disagree: one counts shipping, the other does not; one closes its day at
midnight in Hanoi, the other in Los Angeles. This page fixes what every field means in every source, so that a
difference in definition is never reported as a tracking error.

Sources were read on 26 December 2026; links are at the end. "Not stated" means the vendor's page does not say it, and
then TagProof measures it in the files or leaves the comparison out. It does not guess.

## The fields, source by source

| Field | Shopify orders export | GA4 report or Data API | GA4 BigQuery export | Meta, TikTok, others (CSV) |
| --- | --- | --- | --- | --- |
| **Order id** | `Name` (`#1001`, what the shop shows) and `Id` (a long number). Both are kept, because either may have been sent | `Transaction ID` / `transactionId`: whatever the website sent. `(not set)` means no id came with the purchase | `ecommerce.transaction_id`, else the event parameter `transaction_id` | The column with the order id. Meta calls it `order_id`; an event id is not an order id unless the site uses the same value |
| **Time** | `Created at`: when the customer completed the order, with the offset of the shop's time zone in the files seen so far (the help page does not state it) | A day (`date`) in the time zone of the property. The Transactions report has no time at all, only the dates in its heading | `event_timestamp`: microseconds, UTC. `event_date`: the day in the time zone of the property | As exported. Without an offset, nobody can tell the time zone from the file alone |
| **Currency** | `Currency`: the shop's own currency at the time of the order | Every amount is converted to the currency of the property, at the rate of the day before. The file does not name it | The currency the website sent, not converted | As sent |
| **Goods** | `Subtotal`: before shipping and taxes. The help page of the export does not say more; the Admin API describes the same amount as after discounts and before returns | `value` should be the sum of price × quantity, with the price after discounts | `purchase_revenue`, the same `value` | Not stated by Meta: `value` is whatever the site chooses to send |
| **Tax** | `Taxes`, an amount of its own. Where prices include tax, the subtotal does too | Google: do not include it in `value`. Has its own field, `tax` | `tax_value` | Not stated |
| **Shipping** | `Shipping`, an amount of its own | Google: do not include it in `value`. Has its own field, `shipping` | `shipping_value` | Not stated |
| **Discount** | `Discount Amount`; `Discount Code` leaves out automatic discounts | No field for the whole order: the item price is sent after the discount | Same as sent | Not stated |
| **Order total** | `Total`: what the customer pays | Not a field of GA4. If `value` equals it, the site sends shipping and tax along | Same | Often sent as `value` |
| **Refund** | `Refunded Amount`; status `partially_refunded` or `refunded` | `Purchase revenue` is **after** refunds that were sent to GA4; `grossPurchaseRevenue` is before | A separate `refund` event; the purchase keeps its first value | Not part of the purchase |
| **Cancelled order** | `Cancelled at` is filled in. The status can still say `paid` or `refunded` | Unknown to GA4: the purchase stays | Same | Same |
| **Repeats** | One order can take several lines, one per product; most fields are filled in on the first line only | Purchases with one transaction id are counted once. Rows are totals: `Ecommerce purchases` says how many | Every event that arrived, repeats included | One line per event; Meta drops a copy with the same event id and name within 48 hours |
| **Delay** | None | Google: processing can take 24 to 48 hours, and numbers may change until then | A day's table is updated for up to three days | Not stated |

## One shape for files and interfaces

A purchase has to mean the same whether it came in a file or was asked for over an interface. Both are read into the same
fields, and two sets of made-up transactions, each written down both ways, are held to the same result
(`server/internal/recon/api_test.go`). The [connections guide](connections.md) distinguishes the private credentials
tested on a development store and a GA4 property from the public sign-in flows tested with simulated services.

| Field | Shopify CSV | Shopify Admin API (GraphQL `Order`) | GA4 CSV | GA4 Data API |
| --- | --- | --- | --- | --- |
| Order id | `Id`, `Name` | `legacyResourceId`, `name`, `confirmationNumber` | `Transaction ID` | `transactionId` |
| Time | `Created at` | `createdAt` (UTC, told in the shop's zone) | a time or day column, if there is one | `dateHourMinute` in `metadata.timeZone` |
| Currency | `Currency` | `shopMoney.currencyCode` | not named | `metadata.currencyCode` |
| Total | `Total` | `totalPriceSet` | | |
| Goods, or value | `Subtotal` | `subtotalPriceSet` | `Purchase revenue` (after refunds) | `grossPurchaseRevenue` (before refunds) |
| Tax, shipping, refunded | `Taxes`, `Shipping`, `Refunded Amount` | `totalTaxSet`, `totalShippingPriceSet`, `totalRefundedSet` | | |
| Status | `Financial Status`, `Cancelled at` | `displayFinancialStatus`, `cancelledAt` | | |
| Test order | the test gateway in `Payment Method` | `test` | | |
| Where it was placed | `Source` | `sourceName` | | |
| How often | | | `Ecommerce purchases` | `ecommercePurchases` |
| Covered days | first to last order | the days asked for | the dates in the heading | the days asked for |

An answer that is not whole is an error and not a smaller result: a page that is missing, a refused or throttled
request, rows under `(other)`, a report that was cut off or changed between two pages. If GA4 says that it withholds rows
with few users, or answers from a sample, orders without a purchase are listed as not clear.

## The rules of the comparison

1. **Only the order id joins an order with a purchase.** Never the amount, the time or the customer. Without ids the
   comparison per order is locked.
2. **An id is compared without spaces around it, a leading `#` and letter case.** Everything else counts: `00123` and
   `123` are two ids. If they differ only in leading zeros, that is said (a spreadsheet program removes them), but they
   are not joined.
3. **Two orders whose ids become equal that way are ambiguous.** A purchase is given to one of them only if it carries
   exactly the id written in the orders file.
4. **Lines with one id are one order.** If they contradict each other on an amount or on the currency, the value of that
   order is not judged. If they contradict each other on whether it counts, the order is unclear.
5. **The share received has a visible denominator:** orders in the file, less cancelled, refunded and test orders, less
   orders that never passed the website (point of sale), less orders outside the days of the tool's file, less orders the
   tool may still be processing, less unclear ones.
6. **A partly refunded order still counts.** Its purchase may carry the amount before or after the refund.
7. **A value is compared with the goods or with the order total,** whichever most purchases of that tool agree with.
   GA4 that agrees with the total is told so: Google's definition leaves shipping and tax out. If most purchases agree
   with neither, the definitions do not fit together, and no order is called wrong for it.
8. **Amounts in different currencies are never added.** Every sum is per currency.
9. **A gap is a gap in tracking.** The value of orders without a purchase is never called lost revenue: the shop has
   the money.
10. **What cannot be decided is shown as undecided,** apart from what is explained and what needs a look.

## Where to look first

A rate says that orders are missing, not where to start. For each tool the comparison looks for places that stand out:

- **Days.** Every run of days is compared with all other days. The run is kept that explains the missing orders best, if two
  different rates explain them much better than one rate (a likelihood ratio of 10 on the log scale; it is high because every
  run is tried), and if at least 5 orders more are missing than at the rate of the other days. If one device, browser or
  channel holds most of the missing orders of these days, it is named.
- **Devices, browsers, channels.** Those whose 95% interval lies below the rate of the tool and that no other place explains.
  A tool has about a dozen places, and one of them falls below that interval by chance now and then, so a likelihood ratio of 5
  is asked for as well. In 80 generated shops nothing that was broken was missed, and 3 places were named for GA4 where chance
  alone was at work.
  If the missing orders of such a place are packed into some days, the days are named.

"About 15 more than usual" is the number of missing orders less what would be missing at the rate of the other orders. The
places overlap: an order from a phone with Safari is in both. Nothing is said if fewer than 5 orders are missing, or if the
data of the tool is known to be incomplete.

On the page of the comparison, the service adds what it knows from its own checks of the site: scans started by a deploy or by
a new version of a container or theme from three days before the first day to the day after it, and problems of the same tool
first seen since then, on a device that visits the shop the way these customers do. **Two things that happen close to each
other need not have to do with each other.** If no such check exists, the page says that instead of "nothing found".

## How long a tool may take

An order is not judged while its tool may still be working on it, counted back from the moment the file was made:
48 hours for GA4 reports (Google's figure), 72 hours for the BigQuery export (its tables are updated for up to three
days) and 48 hours for other tools (our choice; their pages give no figure). That period is left out whole: counting
only the purchases that did arrive would flatter the tool.

## Days a file holds nothing from

An order can only be missing if the file covers its day.

- If the file says which days it covers, or another event of a day is in it, the day counts, and an order without a
  purchase is reported. A tool that answered "none" is no excuse.
- A day that was not loaded is not compared, and the reason is given ([connections](connections.md)).
- If nobody can tell, a run of orders without a single purchase, at the start, at the end or in the middle, is listed as
  not clear, and a serious finding names the days: either the export lacks them, or the tool recorded nothing. That needs
  at least five orders, a whole day, and so little loss on other days that chance cannot explain it. Shorter gaps count
  as ordinary loss.

## Reports in another language

GA4 writes the names of the columns in the language of the person who downloads the report. TagProof knows the English and
the Vietnamese names. For any other language, choose the columns once in the import with preview; the order number and the
number of purchases matter most. Without the number of purchases a repeated order looks like a single one. The days the
report covers are found in every language: the two dates below each other in its heading.

GA4 may also translate `(other)` and `(not set)`. TagProof only knows the English words, so a translated one is listed as a
purchase that matches no order.

## Personal data

The comparison needs the id, the time, the amounts, the currency and the status. It does not need a name, an email, a
phone number or an address. A Shopify export has them anyway, so an uploaded file is not stored as it came:

- Only the columns the comparison reads are kept, with the line numbers of the original. An email address inside one of
  them is left out. Of a BigQuery export only the name and time of each event and the id, value and currency of
  purchases are kept, and nothing about the visitor.
- To follow orders from one run to the next, the last run keeps a list of how each order stood: the hash and the last
  characters of its id, its day and its state. The next run replaces it.
- In the import with preview the original waits until you save it. It is deleted then, or when it is an hour old (the
  server looks once an hour). Files sent through the API are reduced at once.
- A file that is downloaded from an address is read as it is and deleted after the run.
- TagProof goes by columns. If you choose a column with names in it, those are stored: the preview shows what is kept.

## What makes a file incomplete

A file that lacks rows makes orders look missing. These are refused, with the advice to export a shorter period: a GA4
report with a row `(other)`, where GA4 put many ids together, and one with exactly 100,000 rows, the most that GA4 writes
into a file. A file that does not say which days it covers is accepted with a warning, because nothing in it shows a gap.

## Sources

- Shopify: [Exporting orders](https://help.shopify.com/en/manual/orders/export-orders),
  [Order in the GraphQL Admin API](https://shopify.dev/docs/api/admin-graphql/latest/objects/Order)
- Google: [purchase event](https://developers.google.com/analytics/devguides/collection/ga4/reference/events?client_type=gtag#purchase),
  [Data API fields](https://developers.google.com/analytics/devguides/reporting/data/v1/api-schema),
  [Data API answers](https://developers.google.com/analytics/devguides/reporting/data/v1/rest/v1beta/ResponseMetaData),
  [Transactions report](https://support.google.com/analytics/answer/15227167),
  [BigQuery export schema](https://support.google.com/analytics/answer/7029846),
  [BigQuery export](https://support.google.com/analytics/answer/9358801),
  [how many rows a downloaded report has](https://support.google.com/analytics/answer/9317657),
  [data freshness](https://support.google.com/analytics/answer/11198161),
  [currencies](https://support.google.com/analytics/answer/9796179),
  [transaction ids and repeats](https://support.google.com/analytics/answer/12313109)
- Meta: [custom data](https://developers.facebook.com/docs/marketing-api/conversions-api/parameters/custom-data),
  [repeats](https://developers.facebook.com/docs/marketing-api/conversions-api/deduplicate-pixel-and-server-events)
