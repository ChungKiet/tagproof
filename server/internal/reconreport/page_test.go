package reconreport

import (
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/anomaly"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/recon/demo"
)

func TestRenderDemo(t *testing.T) {
	d := demo.Generate(7, 63)
	orders := make([]recon.Order, 0, len(d.Orders))
	for _, o := range d.Orders {
		orders = append(orders, recon.Order{ID: recon.NormID(o.Name), RawID: o.Name, Created: o.Created, Revenue: o.Total(), Currency: o.Currency,
			Device: o.Device, Browser: o.Browser, Channel: o.Channel, Status: o.Status})
	}
	hits := map[string][]recon.Hit{}
	for name, ps := range map[string][]demo.Purchase{"ga4": d.GA4, "meta": d.Meta} {
		for _, p := range ps {
			hits[name] = append(hits[name], recon.Hit{Destination: name, TxnID: recon.NormID(p.TxnID), RawTxnID: p.TxnID, Value: p.Value, HasValue: true, Currency: p.Currency, Time: p.Time})
		}
	}
	res := recon.Reconcile(orders, hits, []string{"ga4", "meta"}, recon.DefaultOptions())
	an := anomaly.Detect(d.Daily, anomaly.DefaultRatios, anomaly.DefaultOptions())
	var b strings.Builder
	if err := Render(&b, Report{Title: "Test <report>", Generated: time.Now(), Recon: &res, Anomaly: &an}); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{
		"Test &lt;report&gt;",                 // escaped
		`id="daily-match"`, `id="incident-0"`, // charts
		"width:63.9%;background:var(--series-1)", // segment bars keep their style
		"explained by browser mix",
		"▲ low coverage",
		"GA4 receives only 63.9%",
		"Show data table",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("report misses %q", want)
		}
	}
	if strings.Contains(html, "ZgotmplZ") {
		t.Error("a style or URL was rejected by html/template")
	}
}
