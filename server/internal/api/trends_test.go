package api

import (
	"strings"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"testing"
)

func TestComparableTrend(t *testing.T) {
	mk := func(id int64, x, y string) store.Audit {
		return store.Audit{ID: id, Status: store.AuditDone, Areas: []store.AuditArea{{Area: "shop", Status: x}, {Area: "consent", Status: y}}}
	}
	prev, last := mk(2, "fail", "pass"), mk(3, "pass", "fail")
	a := historyFor([]store.Audit{last, prev, mk(1, "partial", "skipped")})
	if len(a.Bars) != 3 || a.Bars[0].ID != 1 || a.Bars[0].Comparable || !a.Bars[1].Comparable {
		t.Fatal(a.Bars)
	}
	if a.Change != "Score unchanged" || len(a.Improved) != 1 || a.Improved[0] != auditAreas["shop"] || len(a.Declined) != 1 || a.Declined[0] != auditAreas["consent"] {
		t.Fatal(a)
	}
	a = historyFor([]store.Audit{last, mk(1, "fail", "partial")})
	if len(a.Improved)+len(a.Declined) > 0 || a.Bars[0].Comparable {
		t.Fatal("different coverage counted as progress")
	}
}

func TestSharedTrigger(t *testing.T) {
	r := &scanner.AuditReport{}
	zero, one := 0, 1
	for _, vendor := range []string{"meta", "ga4"} {
		r.Findings = append(r.Findings, scanner.AuditFinding{ID: "shop-missing-" + vendor + "-add_to_cart", Certainty: "confirmed"})
		r.Matrix = append(r.Matrix, scanner.AuditCell{Stage: "add_to_cart", Device: "phone", Count: &zero, Vendor: vendor}, scanner.AuditCell{Stage: "add_to_cart", Device: "computer", Count: &one, Vendor: vendor})
	}
	shared := func() (n int) {
		for _, text := range clues(investigate(r)) {
			n += strings.Count(text, "share one trigger")
		}
		return n
	}
	if shared() != 2 {
		t.Fatal("missing shared cause")
	}
	r.Findings[0].Certainty = "check"
	if shared() != 0 {
		t.Fatal("inferred from unconfirmed finding")
	}
	r.Findings[0].Certainty = "confirmed"
	r.Matrix[0].Count, r.Matrix[1].Count = &one, &zero
	if shared() != 0 {
		t.Fatal("mixed devices")
	}
	r.Matrix = append([]scanner.AuditCell{{Stage: "add_to_cart", Device: "phone", Vendor: "meta"}}, r.Matrix...)
	if len(investigate(r)) != 1 {
		t.Fatal("accepted ambiguous duplicate cell")
	}
}

func TestAgencyChange(t *testing.T) {
	first := store.Scan{ProjectID: 4, Setup: "same", Status: store.StatusPassed}
	next := first
	next.Status = store.StatusFailed
	if !comparableScans(&first, &next) {
		t.Fatal("valid pair rejected")
	}
	for _, sc := range []store.Scan{{ProjectID: 4, Setup: "changed", Status: store.StatusFailed}, {ProjectID: 4, Setup: "same", Status: store.StatusIncomplete}, {ProjectID: 4, Setup: "same", Status: store.StatusPassed, AllowOrders: true}, {ProjectID: 5, Setup: "same", Status: store.StatusPassed}} {
		if comparableScans(&first, &sc) {
			t.Error(sc)
		}
	}
}
