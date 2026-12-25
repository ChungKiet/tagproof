// Package demo generates a realistic, seeded data set with known tracking problems, so the
// reconciliation and anomaly detection can be shown (and tested) without real customer data.
//
// Planted problems (see Truth):
//   - GA4 loses ~6% of purchases everywhere (ad blockers) and ~30% more on Safari (consent/ITP).
//   - Meta loses ~15% everywhere and a bit more on Safari.
//   - A deploy breaks the GA4 purchase tag on mobile for three days.
//   - Email-campaign orders send the order total to GA4 (shipping included); the others send the goods only,
//     as Google defines the value. Meta always gets the order total.
//   - ~3% of GA4 purchases are sent twice (thank-you page reloads).
//   - Twelve test purchases reach GA4 with ids that match no order.
//   - One day of bot traffic doubles view_item.
//   - 2% of orders are cancelled; their purchases were tracked anyway.
package demo

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"time"
)

type Order struct {
	Name, Currency, Device, Browser, Channel, Status string
	Created                                          time.Time
	Subtotal, Shipping                               float64
}

func (o Order) Total() float64 { return math.Round((o.Subtotal+o.Shipping)*100) / 100 }

type Purchase struct {
	TxnID    string
	Value    float64
	Currency string
	Time     time.Time
}

// Truth describes what was planted, for tests and for the demo README.
type Truth struct {
	Start          time.Time
	Days           int
	IncidentStart  time.Time // GA4 purchase broken on mobile, IncidentDays long
	IncidentDays   int
	BotDay         time.Time // view_item spike
	TestPurchases  int
	CancelledShare float64
}

type Data struct {
	Orders []Order
	GA4    []Purchase
	Meta   []Purchase
	Daily  map[string]map[string]float64 // GA4 daily event counts: event -> day -> count
	Truth  Truth
}

type picker struct {
	names   []string
	weights []float64
}

func (p picker) pick(r *rand.Rand) string {
	x := r.Float64()
	for i, w := range p.weights {
		if x < w {
			return p.names[i]
		}
		x -= w
	}
	return p.names[len(p.names)-1]
}

var (
	devices = picker{[]string{"mobile", "desktop", "tablet"}, []float64{0.56, 0.39, 0.05}}
	byDev   = map[string]picker{
		"mobile":  {[]string{"Safari", "Chrome", "Samsung Internet"}, []float64{0.55, 0.36, 0.09}},
		"desktop": {[]string{"Chrome", "Safari", "Edge", "Firefox"}, []float64{0.62, 0.16, 0.13, 0.09}},
		"tablet":  {[]string{"Safari", "Chrome"}, []float64{0.7, 0.3}},
	}
	channels = picker{[]string{"organic", "paid_search", "paid_social", "direct", "email"}, []float64{0.3, 0.24, 0.2, 0.15, 0.11}}
	weekday  = map[time.Weekday]float64{time.Monday: 0.92, time.Tuesday: 0.95, time.Wednesday: 0.97, time.Thursday: 1, time.Friday: 1.05, time.Saturday: 1.22, time.Sunday: 1.15}
)

// binomial draws from Binomial(n, p) with the normal approximation (n*p is in the hundreds here).
func binomial(r *rand.Rand, n, p float64) float64 {
	return math.Max(0, math.Round(n*p+r.NormFloat64()*math.Sqrt(n*p*(1-p))))
}

// Generate builds `days` days of data starting on a Monday.
func Generate(seed uint64, days int) Data {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	start := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC) // a Monday
	truth := Truth{Start: start, Days: days, IncidentStart: start.AddDate(0, 0, days-15), IncidentDays: 3,
		BotDay: start.AddDate(0, 0, days-25), TestPurchases: 12, CancelledShare: 0.02}
	d := Data{Daily: map[string]map[string]float64{}, Truth: truth}
	add := func(ev, day string, n float64) {
		if d.Daily[ev] == nil {
			d.Daily[ev] = map[string]float64{}
		}
		d.Daily[ev][day] += n
	}
	num := 1000
	for i := range days {
		day := start.AddDate(0, 0, i)
		key := day.Format(time.DateOnly)
		// Traffic varies more than Poisson noise (weather, campaigns): 6% day-to-day.
		trend := 1 + 0.004*float64(i)
		views := math.Max(0, 4800*weekday[day.Weekday()]*trend*(1+0.06*r.NormFloat64()))
		bot := 0.0
		if day.Equal(truth.BotDay) {
			bot = views * 1.1 // bot traffic views products but never buys
		}
		// Each funnel step converts a share of the previous one (binomial noise).
		cart := binomial(r, views, 0.11)
		begin := binomial(r, cart, 0.46)
		n := int(binomial(r, begin, 0.52))
		add("view_item", key, math.Round(views+bot))
		add("add_to_cart", key, cart)
		add("begin_checkout", key, begin)
		incident := !day.Before(truth.IncidentStart) && day.Before(truth.IncidentStart.AddDate(0, 0, truth.IncidentDays))
		ga4Purchases := 0
		for range n {
			num++
			o := Order{Name: fmt.Sprintf("#%d", num), Currency: "USD", Status: "paid", Channel: channels.pick(r)}
			o.Device = devices.pick(r)
			o.Browser = byDev[o.Device].pick(r)
			o.Created = day.Add(time.Duration(r.Float64() * float64(24*time.Hour))).Truncate(time.Second)
			o.Subtotal = math.Round(math.Exp(3.7+0.55*r.NormFloat64())*100) / 100
			if o.Subtotal < 60 {
				o.Shipping = 4.99
			}
			if r.Float64() < truth.CancelledShare {
				o.Status = "cancelled"
			}
			d.Orders = append(d.Orders, o)
			id := fmt.Sprint(num) // the tag sends the number without "#"
			at := o.Created.Add(time.Duration(2+r.IntN(20)) * time.Second)

			pGA4 := 0.94
			if o.Browser == "Safari" {
				pGA4 *= 0.70
			}
			if incident && o.Device == "mobile" {
				pGA4 *= 0.12
			}
			if r.Float64() < pGA4 {
				v := o.Subtotal
				if o.Channel == "email" {
					v = o.Total() // planted: shipping included for email-campaign orders
				}
				p := Purchase{TxnID: id, Value: v, Currency: "USD", Time: at}
				d.GA4 = append(d.GA4, p)
				ga4Purchases++
				if r.Float64() < 0.03 {
					p.Time = p.Time.Add(time.Duration(30+r.IntN(600)) * time.Second)
					d.GA4 = append(d.GA4, p)
					ga4Purchases++
				}
			}
			pMeta := 0.85
			if o.Browser == "Safari" {
				pMeta *= 0.9
			}
			if r.Float64() < pMeta {
				d.Meta = append(d.Meta, Purchase{TxnID: id, Value: o.Total(), Currency: "USD", Time: at.Add(time.Second)})
			}
		}
		add("purchase", key, float64(ga4Purchases))
	}
	for i := range truth.TestPurchases {
		day := start.AddDate(0, 0, 3+i*4)
		p := Purchase{TxnID: fmt.Sprintf("TEST-%02d", i+1), Value: 1, Currency: "USD", Time: day.Add(10 * time.Hour)}
		d.GA4 = append(d.GA4, p)
		add("purchase", day.Format(time.DateOnly), 1)
	}
	return d
}

// WriteOrdersCSV writes a Shopify-style orders export ("Name", "Created at", "Total", ...).
func (d Data) WriteOrdersCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Name", "Created at", "Financial Status", "Subtotal", "Shipping", "Total", "Currency", "Device", "Browser", "Channel"})
	for _, o := range d.Orders {
		_ = cw.Write([]string{o.Name, o.Created.Format("2006-01-02 15:04:05 -0700"), o.Status, fmt.Sprintf("%.2f", o.Subtotal),
			fmt.Sprintf("%.2f", o.Shipping), fmt.Sprintf("%.2f", o.Total()), o.Currency, o.Device, o.Browser, o.Channel})
	}
	cw.Flush()
	return cw.Error()
}

// WriteGA4Export writes the purchases in the GA4 BigQuery export JSONL shape.
func (d Data) WriteGA4Export(w io.Writer) error {
	enc := json.NewEncoder(w)
	for _, p := range d.GA4 {
		row := map[string]any{
			"event_date":      p.Time.Format("20060102"),
			"event_timestamp": fmt.Sprint(p.Time.UnixMicro()),
			"event_name":      "purchase",
			"event_params": []map[string]any{
				{"key": "transaction_id", "value": map[string]any{"string_value": p.TxnID}},
				{"key": "value", "value": map[string]any{"double_value": p.Value}},
				{"key": "currency", "value": map[string]any{"string_value": p.Currency}},
			},
			"ecommerce": map[string]any{"transaction_id": p.TxnID, "purchase_revenue": p.Value},
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return nil
}

// WriteHitsCSV writes purchases as a plain CSV (the shape of a Meta / server log export).
func WriteHitsCSV(w io.Writer, ps []Purchase) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"event_time", "order_id", "value", "currency"})
	for _, p := range ps {
		_ = cw.Write([]string{p.Time.Format(time.RFC3339), p.TxnID, fmt.Sprintf("%.2f", p.Value), p.Currency})
	}
	cw.Flush()
	return cw.Error()
}

// WriteDailyCSV writes daily event counts: date, event, count.
func (d Data) WriteDailyCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"date", "event", "count"})
	for _, ev := range []string{"view_item", "add_to_cart", "begin_checkout", "purchase"} {
		for i := range d.Truth.Days {
			day := d.Truth.Start.AddDate(0, 0, i).Format(time.DateOnly)
			_ = cw.Write([]string{day, ev, fmt.Sprint(d.Daily[ev][day])})
		}
	}
	cw.Flush()
	return cw.Error()
}
