package reconrun

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/recon"
)

func TestOrderTrace(t *testing.T) {
	for id, want := range map[string]string{"#TEST-41001": "matched", "test-41002": "repeat", "TEST-41003": "mismatch", "TEST-41004": "unverified", "TEST-41005": "missing", "TEST-41006": "unavailable"} {
		in := Inputs{Orders: "testdata/trace/orders.csv", Tracked: []Tracked{{Name: "ga4", File: "testdata/trace/ga4.csv"}}, TraceID: id, Browser: "testdata/trace/browser.csv"}
		rep, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		d := rep.Recon.Destinations[0]
		if d.Trace == nil || d.Trace.State != want || d.Matched != 4 || d.Missing != 1 {
			t.Errorf("%s expected %s, got %+v", id, want, d.Trace)
		}
		b, _ := json.Marshal(d.Trace)
		if strings.Contains(strings.ToLower(string(b)), "test-41") {
			t.Fatal("raw order ID in trace")
		}
	}
}

func TestTraceDoesNotInferReceipt(t *testing.T) {
	when := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, want := range []string{"unverified", "ambiguous", "pending", "incomplete", "locked", "check"} {
		shop := &recon.Orders{List: []recon.Order{{RawID: "ABC-12345", ID: "abc-12345", Currency: "USD", Revenue: 20, Created: when}}}
		ga := &recon.Purchases{List: []recon.Hit{{TxnID: "abc-12345", RawTxnID: "ABC-12345", HasValue: true, Value: 20, Currency: "USD"}}}
		opt := recon.DefaultOptions()
		opt.Trace = &recon.TraceRequest{ID: "#abc-12345"}
		switch want {
		case "ambiguous":
			shop.List = append(shop.List, shop.List[0])
		case "pending":
			ga.MadeAt = when.Add(time.Hour)
			ga.Delay = recon.ReportDelay
			ga.List = nil
		case "incomplete":
			ga.List = nil
			ga.Gaps = []recon.Gap{{Span: recon.Span{From: when.Add(-time.Hour), To: when.Add(time.Hour)}, Why: "not loaded"}}
		case "locked":
			ga.NoIDs = true
		case "check":
			opt.Trace.Browser = &recon.Purchases{List: []recon.Hit{{TxnID: "abc-12345", RawTxnID: "ABC-12345"}}}
		}
		d := recon.Reconcile(shop, map[string]*recon.Purchases{"ga4": ga}, []string{"ga4"}, opt).Destinations[0]
		if d.Trace == nil || d.Trace.State != want {
			t.Errorf("%s: got %+v", want, d.Trace)
		}
	}
}

func TestReadBrowser(t *testing.T) {
	const hit = `{"destination":"ga4","trackingId":"G-1","event":"purchase","timestamp":1700000000000,"params":{"transaction_id":123456789123456789,"value":"12.50","currency":"usd","email":"secret@example.org"}}`
	read := func(data string) (*recon.Purchases, error) {
		return ReadBrowser(strings.NewReader(data), "report.json", recon.Reading{})
	}
	p, err := read(`{"runs":[{"hits":[{"event":"page_view","destination":"ga4"},` + hit + `]}]}`)
	if err != nil || len(p.List) != 1 {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	h := p.List[0]
	if strings.Contains(string(b), "secret") || h.TxnID != "123456789123456789" || h.Value != 12.5 || h.Currency != "USD" || h.Time.UnixMilli() != 1700000000000 {
		t.Fatal("unexpected browser data")
	}
	for _, bad := range []string{"{}", `{"runs":[]}{}`, `{"runs":[{"hits":[` + hit + "," + strings.Replace(hit, "G-1", "G-2", 1) + `]}]}`} {
		if _, err := read(bad); err == nil {
			t.Error("accepted invalid capture")
		}
	}
	if _, err := ReadBrowser(strings.NewReader("order,name,email\n"), "browser.csv", recon.Reading{}); err == nil {
		t.Fatal("accepted unrelated CSV")
	}
}
