# One shop, twice

The orders and purchases of [edges](../edges/README.md) that an interface can answer with (one entry per order, so no
contradicting lines), once as files and once as the answers of the Shopify GraphQL Admin API and the GA4 Data API in
`api/`. `orders110/api/` has the same for the 110 orders. All made up, after the reference pages of both interfaces; the
answers were written by another program than the one under test. `api_test.go` holds both ways to the same result.
