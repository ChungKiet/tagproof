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
	orders := &recon.Orders{}
	for _, o := range d.Orders {
		orders.List = append(orders.List, recon.Order{ID: recon.NormID(o.Name), RawID: o.Name, Created: o.Created, Revenue: o.Total(), Currency: o.Currency,
			Device: o.Device, Browser: o.Browser, Channel: o.Channel, Status: o.Status})
	}
	tools := map[string]*recon.Purchases{}
	for name, ps := range map[string][]demo.Purchase{"ga4": d.GA4, "meta": d.Meta} {
		tools[name] = &recon.Purchases{}
		for _, p := range ps {
			tools[name].List = append(tools[name].List, recon.Hit{Destination: name, TxnID: recon.NormID(p.TxnID), RawTxnID: p.TxnID, Value: p.Value, HasValue: true, Currency: p.Currency, Time: p.Time, Precision: recon.Exact})
		}
	}
	res := recon.Reconcile(orders, tools, []string{"ga4", "meta"}, recon.DefaultOptions())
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
		`href="#ga4-missing"`, `id="ga4-missing"`, `id="meta-excluded"`, // every number leads to its orders
		"= <b>9,000 compared</b>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("report misses %q", want)
		}
	}
	for _, id := range []string{d.Orders[0].Name, d.GA4[0].TxnID, "TEST-"} {
		if strings.Contains(html, ">"+id) {
			t.Errorf("the whole id %s is in the report", id)
		}
	}
	if strings.Contains(html, "ZgotmplZ") {
		t.Error("a style or URL was rejected by html/template")
	}
}
