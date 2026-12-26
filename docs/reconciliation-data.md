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
| **Goods** | `Subtotal`: before shipping and taxes. Whether discounts are already taken off is not stated | `value` should be the sum of price × quantity, with the price after discounts | `purchase_revenue`, the same `value` | Not stated by Meta: `value` is whatever the site chooses to send |
| **Tax** | `Taxes`, an amount of its own. Where prices include tax, the subtotal does too | Google: do not include it in `value`. Has its own field, `tax` | `tax_value` | Not stated |
| **Shipping** | `Shipping`, an amount of its own | Google: do not include it in `value`. Has its own field, `shipping` | `shipping_value` | Not stated |
| **Discount** | `Discount Amount`; `Discount Code` leaves out automatic discounts | No field for the whole order: the item price is sent after the discount | Same as sent | Not stated |
| **Order total** | `Total`: what the customer pays | Not a field of GA4. If `value` equals it, the site sends shipping and tax along | Same | Often sent as `value` |
| **Refund** | `Refunded Amount`; status `partially_refunded` or `refunded` | `Purchase revenue` is **after** refunds that were sent to GA4; `grossPurchaseRevenue` is before | A separate `refund` event; the purchase keeps its first value | Not part of the purchase |
| **Cancelled order** | `Cancelled at` is filled in. The status can still say `paid` or `refunded` | Unknown to GA4: the purchase stays | Same | Same |
| **Repeats** | One order can take several lines, one per product; most fields are filled in on the first line only | Purchases with one transaction id are counted once. Rows are totals: `Ecommerce purchases` says how many | Every event that arrived, repeats included | One line per event; Meta drops a copy with the same event id and name within 48 hours |
| **Delay** | None | Google: processing can take 24 to 48 hours, and numbers may change until then | A day's table is updated for up to three days | Not stated |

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

## How long a tool may take

An order is not judged while its tool may still be working on it, counted back from the moment the file was made:
48 hours for GA4 reports (Google's figure), 72 hours for the BigQuery export (its tables are updated for up to three
days) and 48 hours for other tools (our choice; their pages give no figure). That period is left out whole: counting
only the purchases that did arrive would flatter the tool.

## Personal data

The comparison needs the id, the time, the amounts, the currency and the status. It does not need a name, an email, a
phone number or an address. A Shopify export has them anyway, so an uploaded file is not stored as it came:

- Only the columns the comparison reads are kept, with the line numbers of the original. An email address inside one of
  them is left out. Of a BigQuery export only the name and time of each event and the id, value and currency of
  purchases are kept, and nothing about the visitor.
- In the import with preview the original waits until you save it. It is deleted then, or when it is an hour old (the
  server looks once an hour). Files sent through the API are reduced at once.
- A file that is downloaded from an address is read as it is and deleted after the run.
- TagProof goes by columns. If you choose a column with names in it, those are stored: the preview shows what is kept.

## What makes a file incomplete

A file that lacks rows makes orders look missing. These are refused, with the advice to export a shorter period: a GA4
report with a row `(other)`, where GA4 put many ids together, and one with exactly 100,000 rows, the most that GA4 writes
into a file. A file that does not say which days it covers is accepted with a warning, because nothing in it shows a gap.

## Sources

- Shopify: [Exporting orders](https://help.shopify.com/en/manual/orders/export-orders)
- Google: [purchase event](https://developers.google.com/analytics/devguides/collection/ga4/reference/events?client_type=gtag#purchase),
  [Data API fields](https://developers.google.com/analytics/devguides/reporting/data/v1/api-schema),
  [Transactions report](https://support.google.com/analytics/answer/15227167),
  [BigQuery export schema](https://support.google.com/analytics/answer/7029846),
  [BigQuery export](https://support.google.com/analytics/answer/9358801),
  [how many rows a downloaded report has](https://support.google.com/analytics/answer/9317657),
  [data freshness](https://support.google.com/analytics/answer/11198161),
  [currencies](https://support.google.com/analytics/answer/9796179),
  [transaction ids and repeats](https://support.google.com/analytics/answer/12313109)
- Meta: [custom data](https://developers.facebook.com/docs/marketing-api/conversions-api/parameters/custom-data),
  [repeats](https://developers.facebook.com/docs/marketing-api/conversions-api/deduplicate-pixel-and-server-events)
