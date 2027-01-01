package api

import (
	"testing"
	"time"
)

func TestDomainEvidence(t *testing.T) {
	for _, raw := range []string{"", "localhost", "localhost.local", "127.0.0.1", "1.1.1.1", "https://a..com", "https://a._net", "https://x.internal", "http://name@example.com"} {
		if proofHost(raw) != "" {
			t.Errorf("accepted %s", raw)
		}
	}
	if proofHost("https://SHOP.example.:443/cart") != "shop.example" {
		t.Fatal("host normalization")
	}
	p := domainProof{Host: "shop.example", Token: "a", Result: "matched", Checked: time.Now().Add(-31 * 24 * time.Hour)}
	if p.Verified() {
		t.Error("stale verification")
	}
}
func TestSourceGuide(t *testing.T) {
	rows := []reconSourceRow{{Slot: "orders", File: "orders.csv"}}
	steps := connectionGuide(rows, nil, false, true)
	if steps[0].Status != "File selected" || steps[1].Status != "No GA4 source selected" {
		t.Fatal(steps)
	}
	steps = connectionGuide(nil, []connRow{{Slot: "orders", State: "needs_you"}, {Slot: "tracked-ga4", State: "working", Days: 2, Missing: []string{"today"}}}, true, true)
	if steps[0].Status != "Check access before comparing" || steps[1].Status != "Incomplete dates · review gaps" {
		t.Fatal(steps)
	}
}
func TestAlertFocus(t *testing.T) {
	var a, b, c problemRow
	a.Times, a.Severity = 2, "error"
	b.Times, b.Severity = 3, "warning"
	c.Times, c.Severity = 1, "error"
	shops := []shopProblems{{Rows: []problemRow{a, b}}, {Rows: []problemRow{c}}}
	x := alertOverview(shops, "repeat")
	if x.Affected != 2 || x.All != 3 || x.Errors != 2 || x.Repeat != 2 || len(x.Shops) != 1 || x.Shops[0].ErrorCount() != 1 || x.Shops[0].RecurringCount() != 2 {
		t.Fatal(x)
	}
	y := alertOverview(shops, "errors")
	if len(y.Shops) != 2 || len(y.Shops[0].Rows) != 1 {
		t.Fatal(y)
	}
}
