# Case: GA4 has 92 of 100 orders. Which 8 are missing?

**A lab case.** Both files are made up, with the answers written down first. No shop and no person is in them.

[Film, 51 seconds](orders.mp4)

![Every order is one square](orders.png)

## The two files

- [`orders.csv`](../../server/internal/recon/testdata/orders110/orders.csv): what the shop exports. 110 orders on 146 lines, because
  an order with three products has three lines.
- [`ga4.csv`](../../server/internal/recon/testdata/orders110/ga4.csv): what GA4 recorded. 102 purchases.

Comparing totals would say "110 against 102", and that is wrong three times over.

## The sum

| | |
|---|---|
| Orders in the file | 110 |
| cancelled 4, refunded 3, voided 1, paid with the test gateway 2 | − 10 |
| **Orders to compare** | **100** |
| found in GA4 by their id | **92** |
| **without a purchase** | **8**, order value 397.44 USD |

| | |
|---|---|
| Purchases in GA4 | 102 |
| first purchase of an order that is compared | 92 |
| the same order a second time | 2 |
| orders that were left out above | 5 |
| ids that are no order of the shop, one of them a test | 3 |
| 92 + 2 + 5 + 3 | 102 |

Every order and every purchase has its place, and both sums end where the file does. The two repeated purchases carry 61.74 USD
of goods; the orders they belong to are worth 76.68 USD with shipping and tax. The page and the report name which one they mean.

The eight are 2009, 2020, 2033, 2041, 2056, 2069, 2080 and 2097. The report shows only the end of an id and the line in your own
file, so it can be passed on.

## What the 8 % means

The shop **has** these eight orders and their money. GA4 does not know about them, so its reports and the ads that learn from them
are short. The files cannot say why: a visitor who refused cookies, a blocker, a payment page that does not lead back, a tag that
did not fire. The next step is to look up the eight and see what they share.

## Do it yourself

Node 24 and Go 1.26, no account. From the folder `server` of a clone:

```sh
go run ./cmd/tagproof-recon report -orders internal/recon/testdata/orders110/orders.csv \
  -tracked ga4=internal/recon/testdata/orders110/ga4.csv -out ../orders-report
```

Then have it worked out again by a program that shares no code with it: Python reads the files into SQLite and adds up in SQL.

```sh
cd .. && python scripts/check-recon.py server/internal/recon/testdata/orders110/orders.csv \
  server/internal/recon/testdata/orders110/ga4.csv orders-report/report.json
```

`node scripts/case-orders.mjs --check` does it in the browser: upload both files, compare, and stop if the page says anything else.

## What this does not show

- A real shop. Real exports have other time zones, ids and gaps. What is done about each is in
  [reconciliation-data.md](../reconciliation-data.md).
- Two files with 92 of 100 are small. One order more or less is one per cent.

## Who did what

The files, the answers, the tool and this page were made by the author of TagProof, with AI assistance. No client was involved.
