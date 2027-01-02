package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"
	"tagproof/server/internal/testutil"
)

// The answer of a scan: one conclusion, what first, what was not checked, what next. The details name the step.
func TestScanAnswer(t *testing.T) {
	e := newEnv(t)
	is := testutil.Issue("a", "missing_event", "error")
	is.Where = &diff.Where{Step: "Pay", N: 3, Of: 5, Consent: "Accepted", URL: "https://a.example/thanks?email=***", At: "2026-12-26T10:11:12.000Z"}
	e.sc.Results = []*report.Report{testutil.Report(is)}
	e.create()
	run := func(bought bool) string {
		rep := testutil.Report(is)
		rep.Runs = nil
		if bought {
			rep.Runs = append(rep.Runs, report.Run{Journey: "Checkout", Device: "desktop", Hits: []report.Hit{{Destination: "ga4", Event: "purchase"}}})
		}
		e.sc.Results = []*report.Report{rep}
		e.form("/projects/1/scan", nil, "same-origin")
		if _, err := e.w.RunNext(t.Context()); err != nil {
			t.Fatal(err)
		}
		scans, _ := e.st.ListScans(t.Context(), 1, 1)
		_, page := e.page("/scans/" + jsonOf(scans[0].ID))
		return page
	}
	page := run(false)
	mustContain(t, page, "What to do, in order", "first, then run the scan again", "Not checked", "Purchases: this scan recorded none.", "Step 3 of 5: Pay", "cookies accepted", "/thanks?email=***", "10:11:12 UTC", "missing_event")
	if strings.Contains(run(true), "this scan recorded none") {
		t.Error("a purchase was recorded, and the page denies it")
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestAuditAnswer(t *testing.T) {
	e := newAuditEnv(t, nil)
	_, page := e.anon("GET", "/demo/report", nil)
	mustContain(t, page, "What to do, in order", "<figcaption>Now</figcaption>", "Not checked", "No order was placed", `id="limits"`, "Not answered yet", " UTC</td>", "Rule: <code>consent-before")
}
