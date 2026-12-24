package ingest

import (
	"net/http/httptest"
	"testing"
)

func TestHubKeepsCallsOnlyDuringScans(t *testing.T) {
	h := NewHub()
	h.Record(1, Request{Method: "POST", URL: "/mp/collect?api_secret=s", At: 1})
	if got := h.Drain(1); len(got) != 0 {
		t.Fatalf("kept outside a scan: %v", got)
	}
	end := h.Begin(1)
	h.Record(1, Request{Method: "POST", URL: "/v19.0/1/events", At: 2})
	h.Record(2, Request{Method: "POST", URL: "/v19.0/1/events", At: 2}) // another project
	if got := h.Drain(1); len(got) != 1 || got[0].At != 2 {
		t.Fatalf("drain: %v", got)
	}
	if got := h.Drain(1); len(got) != 0 {
		t.Fatal("drain must forget")
	}
	for range maxPending + 3 {
		h.Record(1, Request{URL: "/x", At: 3})
	}
	end()
	if got := h.Drain(1); len(got) != 0 {
		t.Fatal("pending calls must go when the scan ends")
	}
	st := h.Stats(1)
	if st.Total != maxPending+5 || st.Dropped != 3 || len(st.Recent) != recentKept {
		t.Fatalf("stats: total %d dropped %d recent %d", st.Total, st.Dropped, len(st.Recent))
	}
	if st.Recent[len(st.Recent)-1].Path != "/x" || st.Recent[0].API != "" {
		t.Fatalf("recent: %+v", st.Recent[0])
	}
	h.Forget(1)
	if h.Stats(1).Total != 0 {
		t.Fatal("forget")
	}
}

func TestAPIAndReplies(t *testing.T) {
	cases := map[string]string{
		"/v19.0/123/events": "Meta Conversions API", "/v21.0/123/events/": "Meta Conversions API",
		"/mp/collect": "GA4 Measurement Protocol", "/debug/mp/collect": "GA4 Measurement Protocol",
		"/open_api/v1.3/event/track/": "TikTok Events API", "/open_api/v1.2/pixel/batch/": "TikTok Events API",
		"/g/collect": "", "/v19.0/me/events": "",
	}
	for path, want := range cases {
		if got := API(path); got != want {
			t.Errorf("API(%q) = %q, want %q", path, got, want)
		}
	}
	w := httptest.NewRecorder()
	Reply(w, "/v19.0/1/events", `{"data":[{},{}]}`)
	if w.Code != 200 || w.Body.String() != "{\"events_received\":2,\"fbtrace_id\":\"tagproof-ingest\",\"messages\":[]}\n" {
		t.Fatalf("capi reply: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	Reply(w, "/debug/mp/collect", "{}")
	if w.Code != 200 || w.Body.String() != `{"validationMessages":[]}` {
		t.Fatalf("mp debug reply: %d %s", w.Code, w.Body)
	}
}
