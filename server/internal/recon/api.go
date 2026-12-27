package recon

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// What the interfaces of Shopify and GA4 answer, in the same shape as what their files hold, so that a purchase means
// the same whichever way it came. docs/reconciliation-data.md has the fields side by side.

// ShopifyOrdersQuery asks the GraphQL Admin API for orders, oldest first, at most 250 on a
// page. It asks for nothing about the customer.
const ShopifyOrdersQuery = `query($search: String, $cursor: String, $first: Int!) {
  orders(first: $first, after: $cursor, query: $search, sortKey: CREATED_AT) {
    pageInfo { hasNextPage endCursor }
    nodes {
      legacyResourceId name confirmationNumber createdAt cancelledAt test sourceName displayFinancialStatus paymentGatewayNames
      totalPriceSet { shopMoney { amount currencyCode } }
      subtotalPriceSet { shopMoney { amount currencyCode } }
      totalTaxSet { shopMoney { amount currencyCode } }
      totalShippingPriceSet { shopMoney { amount currencyCode } }
      totalRefundedSet { shopMoney { amount currencyCode } }
    }
  }
}`

type moneyBag struct {
	Shop struct {
		Amount   string `json:"amount"`
		Currency string `json:"currencyCode"`
	} `json:"shopMoney"`
}

func (m *moneyBag) value() (float64, bool, error) {
	if m == nil {
		return 0, false, nil
	}
	return ParseMoney(m.Shop.Amount)
}

type shopifyAnswer struct {
	Data struct {
		Orders *struct {
			PageInfo struct {
				More   bool   `json:"hasNextPage"`
				Cursor string `json:"endCursor"`
			} `json:"pageInfo"`
			Nodes []struct {
				ID           string    `json:"legacyResourceId"`
				Name         string    `json:"name"`
				Confirmation string    `json:"confirmationNumber"`
				Created      string    `json:"createdAt"`
				Cancelled    string    `json:"cancelledAt"`
				Test         bool      `json:"test"`
				Source       string    `json:"sourceName"`
				Status       string    `json:"displayFinancialStatus"`
				Gateways     []string  `json:"paymentGatewayNames"`
				Total        *moneyBag `json:"totalPriceSet"`
				Goods        *moneyBag `json:"subtotalPriceSet"`
				Tax          *moneyBag `json:"totalTaxSet"`
				Shipping     *moneyBag `json:"totalShippingPriceSet"`
				Refunded     *moneyBag `json:"totalRefundedSet"`
			} `json:"nodes"`
		} `json:"orders"`
	} `json:"data"`
	Errors []struct {
		Message    string `json:"message"`
		Extensions struct {
			Code string `json:"code"`
		} `json:"extensions"`
	} `json:"errors"`
}

// FromShopify reads the pages of answers to ShopifyOrdersQuery. All pages have to be there: with one missing, its orders
// would be missing from the comparison without a word. zone is that of the shop; nil: UTC.
func FromShopify(pages [][]byte, zone *time.Location) (*Orders, error) {
	if zone == nil {
		zone = time.UTC
	}
	out := &Orders{IDColumns: []string{"Id", "Name", "Confirmation number"}}
	seen := map[string]bool{}
	more, cursor := true, ""
	for i, b := range pages {
		if !more {
			return nil, fmt.Errorf("shopify: page %d comes after the last one", i+1)
		}
		var a shopifyAnswer
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, fmt.Errorf("shopify: page %d: %w", i+1, err)
		}
		if len(a.Errors) > 0 { // there can be data as well, but not all of it
			return nil, fmt.Errorf("shopify: page %d: %s", i+1, strings.TrimSpace(a.Errors[0].Extensions.Code+" "+a.Errors[0].Message))
		}
		if a.Data.Orders == nil {
			return nil, fmt.Errorf("shopify: page %d has no orders field", i+1)
		}
		more = a.Data.Orders.PageInfo.More
		if next := a.Data.Orders.PageInfo.Cursor; more && (next == "" || next == cursor) {
			return nil, fmt.Errorf("shopify: page %d does not lead on", i+1)
		} else {
			cursor = next
		}
		for _, n := range a.Data.Orders.Nodes {
			if n.ID == "" || n.Name == "" || n.Total == nil {
				return nil, fmt.Errorf("shopify: page %d has an order without id, name or total", i+1)
			}
			if seen[n.ID] { // an order can move to the next page while the pages are read
				continue
			}
			seen[n.ID] = true
			t, err := time.Parse(time.RFC3339, n.Created)
			if err != nil {
				return nil, fmt.Errorf("shopify: page %d has an order without a time", i+1)
			}
			o := Order{RawID: n.ID, ID: NormID(n.ID), OtherIDs: []string{n.Name, n.Confirmation}, Created: t.In(zone), Precision: Exact,
				Currency: n.Total.Shop.Currency, Channel: n.Source, Source: strings.ToLower(n.Source), Status: strings.ToLower(n.Status), Cancelled: n.Cancelled != "",
				Test: n.Test || slices.ContainsFunc(n.Gateways, func(g string) bool { return strings.Contains(strings.ToLower(g), "bogus") })}
			var has bool
			var errs [5]error
			o.Revenue, has, errs[0] = n.Total.value()
			if !has {
				o.AmountNote = noTotal
			}
			o.Goods, o.HasGoods, errs[1] = n.Goods.value()
			o.Tax, _, errs[2] = n.Tax.value()
			o.Shipping, _, errs[3] = n.Shipping.value()
			o.Refunded, _, errs[4] = n.Refunded.value()
			if err := errors.Join(errs[:]...); err != nil {
				return nil, fmt.Errorf("shopify: page %d: %w", i+1, err)
			}
			out.List = append(out.List, o)
		}
	}
	if more {
		return nil, errors.New("shopify: the last page is missing")
	}
	out.Lines = len(out.List)
	return out, nil
}

// GA4Dimensions and GA4Metrics are what a report has to be asked for: totals per transaction id and minute.
var (
	GA4Dimensions = []string{"transactionId", "dateHourMinute"}
	GA4Metrics    = []string{"ecommercePurchases", "grossPurchaseRevenue"}
)

type ga4Answer struct {
	Dimensions []struct {
		Name string `json:"name"`
	} `json:"dimensionHeaders"`
	Metrics []struct {
		Name string `json:"name"`
	} `json:"metricHeaders"`
	Rows []struct {
		Dimensions []struct {
			Value string `json:"value"`
		} `json:"dimensionValues"`
		Metrics []struct {
			Value string `json:"value"`
		} `json:"metricValues"`
	} `json:"rows"`
	RowCount int `json:"rowCount"`
	Metadata struct {
		OtherRow  bool              `json:"dataLossFromOtherRow"`
		Threshold bool              `json:"subjectToThresholding"`
		Sampling  []json.RawMessage `json:"samplingMetadatas"`
		Truncated []struct {
			Type    string `json:"dataTruncationType"`
			Message string `json:"dataTruncationMessage"`
			Date    string `json:"dataTruncationDate"`
		} `json:"dataTruncationReasons"`
		Currency string `json:"currencyCode"`
		Zone     string `json:"timeZone"`
	} `json:"metadata"`
	Error *struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
}

// TooOld says that GA4 no longer has the events of these days, or not all. It is not a bad answer: there will be no other.
type TooOld struct{ Reason string }

func (e *TooOld) Error() string {
	return "ga4: the property does not have all events of that day any more (" + e.Reason + ")"
}

// FromGA4 reads the pages of a report of the GA4 Data API over the days from and to, both included (2026-12-01). A row
// is a total, not an event: two purchases with one id become two hits that share the value. The amounts are in the
// currency of the property, converted by Google.
func FromGA4(pages [][]byte, from, to string) (*Purchases, error) {
	out := &Purchases{Delay: ReportDelay, Columns: map[string]int{}}
	rows, count := 0, 0
	for i, b := range pages {
		var a ga4Answer
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, fmt.Errorf("ga4: page %d: %w", i+1, err)
		}
		if a.Error != nil {
			return nil, fmt.Errorf("ga4: %s %s", a.Error.Status, a.Error.Message)
		}
		if a.Metadata.OtherRow {
			return nil, errors.New("ga4: purchases were put together under (other), so their ids are missing; ask for a shorter period")
		}
		for _, t := range a.Metadata.Truncated {
			why := strings.Join(strings.Fields(t.Type+" "+t.Date+" "+t.Message), " ")
			// The first is what a real property with two months of retention answered, the second what the documentation says.
			if t.Type == "DATA_TRUNCATION_TYPE_DATE_RANGE" || t.Type == "DATA_TRUNCATION_TYPE_PROPERTY" {
				return nil, &TooOld{why}
			}
			return nil, fmt.Errorf("ga4: the report was cut off (%s)", why)
		}
		switch {
		case len(a.Metadata.Sampling) > 0:
			out.Incomplete = "GA4 answered from a sample of the events"
		case a.Metadata.Threshold && out.Incomplete == "":
			out.Incomplete = "GA4 withholds rows with few users"
		}
		zone, err := time.LoadLocation(a.Metadata.Zone)
		if err != nil || a.Metadata.Zone == "" {
			return nil, fmt.Errorf("ga4: page %d does not name the time zone of the property", i+1)
		}
		if i == 0 {
			count = a.RowCount
			for d, day := range []string{from, to} {
				t, err := time.ParseInLocation(time.DateOnly, day, zone)
				if err != nil {
					return nil, fmt.Errorf("ga4: %q is not a day", day)
				}
				if d == 0 {
					out.Covers.From = t
				} else {
					out.Covers.To = t.AddDate(0, 0, 1).Add(-time.Nanosecond)
				}
			}
		} else if a.RowCount != count {
			return nil, errors.New("ga4: the report changed while its pages were read; ask again")
		}
		if len(a.Rows) == 0 {
			continue
		}
		at := map[string]int{}
		for k, h := range a.Dimensions {
			at[h.Name] = k
		}
		for k, h := range a.Metrics {
			at[h.Name] = k
		}
		for _, name := range append(slices.Clone(GA4Dimensions), GA4Metrics...) {
			if _, ok := at[name]; !ok {
				return nil, fmt.Errorf("ga4: the report has no %s", name)
			}
		}
		for _, r := range a.Rows {
			rows++
			if len(r.Dimensions) != len(a.Dimensions) || len(r.Metrics) != len(a.Metrics) {
				return nil, fmt.Errorf("ga4: row %d is not whole", rows)
			}
			h := Hit{Destination: "ga4", RawTxnID: r.Dimensions[at["transactionId"]].Value, Currency: a.Metadata.Currency}
			if h.RawTxnID == "(not set)" {
				h.RawTxnID = ""
			}
			h.TxnID = NormID(h.RawTxnID)
			if v := r.Dimensions[at["dateHourMinute"]].Value; v != "(other)" && v != "(not set)" {
				if h.Time, _, err = ParseTime(v, zone); err != nil {
					return nil, fmt.Errorf("ga4: row %d: %w", rows, err)
				}
				h.Precision = Exact // to the minute, in a zone that is known
			}
			n, has, err := ParseMoney(r.Metrics[at["ecommercePurchases"]].Value)
			if err != nil || !has || n < 0 || n != float64(int(n)) || n > 1_000_000 {
				return nil, fmt.Errorf("ga4: row %d has no number of purchases", rows)
			}
			if h.Value, h.HasValue, err = ParseMoney(r.Metrics[at["grossPurchaseRevenue"]].Value); err != nil {
				return nil, fmt.Errorf("ga4: row %d: %w", rows, err)
			}
			if n > 1 {
				h.Value /= n
			}
			for range int(n) {
				out.List = append(out.List, h)
			}
		}
	}
	if len(pages) == 0 || rows != count {
		return nil, fmt.Errorf("ga4: %d of %d rows were read", rows, count)
	}
	out.Rows = rows
	return out, nil
}
