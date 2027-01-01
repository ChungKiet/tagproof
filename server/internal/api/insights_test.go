package api

import (
	"strings"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"testing"
)

func TestTrackingHealth(t *testing.T) {
	areas := []store.AuditArea{{Area: "consent", Status: "pass"}, {Area: "shop", Status: "warning"}, {Area: "pages", Status: "fail"}, {Area: "privacy", Status: "partial"}, {Area: "quality", Status: "skipped"}}
	h := trackingHealth(areas)
	if h.Points != 50 || h.Checked != 3 || h.Total != 6 || len(h.Omitted) != 3 {
		t.Fatalf("%+v", h)
	}
	if trackingHealth(nil).Checked != 0 {
		t.Error("empty report got a score")
	}
	if trackingHealth(append(areas, store.AuditArea{Area: "consent", Status: "fail"})).Checked != 2 {
		t.Error("conflicting area counted")
	}
	a := store.Audit{ID: 2, Status: store.AuditDone, Areas: areas}
	b := store.Audit{ID: 1, Status: store.AuditDone, Areas: append([]store.AuditArea(nil), areas...)}
	b.Areas[0].Status = "fail"
	if !strings.HasPrefix(historyFor([]store.Audit{a, b}).Change, "+33") {
		t.Error("unexpected change")
	}
	b.Areas[0].Area = "leads"
	if !strings.Contains(historyFor([]store.Audit{a, b}).Change, "Different coverage") {
		t.Error("mixed coverage")
	}
}

func TestDeviceInvestigation(t *testing.T) {
	r := &scanner.AuditReport{Findings: []scanner.AuditFinding{{ID: "shop-missing-ga4-add_to_cart", Certainty: "confirmed"}}}
	phone, computer := 0, 1
	r.Matrix = []scanner.AuditCell{{Vendor: "ga4", Stage: "add_to_cart", Device: "phone", Count: &phone}, {Vendor: "ga4", Stage: "add_to_cart", Device: "computer", Count: &computer}}
	if hints := investigate(r); len(hints) != 1 || !strings.Contains(hints[0].Proof, "Phone 0") {
		t.Fatal(hints)
	}
	r.Findings[0].Certainty = "check"
	if len(investigate(r)) != 0 {
		t.Error("unconfirmed finding")
	}
	r.Findings[0].Certainty = "confirmed"
	r.Matrix[0].Count = nil
	if len(investigate(r)) != 0 {
		t.Error("unknown count treated as zero")
	}
	r.Matrix[0].Count = &phone
	phone = 2
	r.Findings[0].ID = "duplicate-ga4-add_to_cart"
	if len(investigate(r)) != 1 {
		t.Error("missed repeat")
	}
}
