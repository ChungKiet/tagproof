package api_test

import (
	"net/url"
	"strings"
	"tagproof/server/internal/pull/fakeapi"
	"testing"
)

func TestFromGoogleToHistory(t *testing.T) {
	e, g := newGoogle(t, true, false)
	ann := person(e)
	ann.want(303, "GET", ann.toGoogle(g, nil, "allow"), nil)
	start, _ := ann.want(200, "GET", "/start", nil)
	mustContain(t, start, "Explore sample audit", "Compare sample orders", "5 of 5 audits left")
	demo, _ := ann.want(200, "GET", "/demo/report?from=start", nil)
	mustContain(t, demo, "Back to workspace", "Tracking health", "5 of 6 areas scored", "Phone 0 · Computer 1", "How this score works")
	start, _ = ann.want(200, "GET", "/start", nil)
	mustContain(t, start, "5 of 5 audits left")
	ann.want(303, "POST", "/audits", url.Values{"url": {"mine.example"}, "from": {"start"}})
	start, _ = ann.want(200, "GET", "/start", nil)
	mustContain(t, start, "Follow progress", "4 of 5 audits left")
	e.work()
	start, _ = ann.want(200, "GET", "/start", nil)
	mustContain(t, start, "Open latest check")
	home, _ := ann.want(200, "GET", "/", nil)
	mustContain(t, home, "Open latest check")
	ann.want(303, "POST", "/audits/1/recheck", nil)
	e.work()
	report, _ := ann.want(200, "GET", "/audits/2", nil)
	mustContain(t, report, "Tracking health", "Audit history", "/audits/1", "Tracking health over time", "/audits/1#tracking-health")
	as(g, fakeapi.Who{Subject: "1008", Email: "different@shop.example"})
	other := person(e)
	other.want(303, "GET", other.toGoogle(g, nil, "allow"), nil)
	other.want(404, "GET", "/audits/2", nil)
	other.want(303, "POST", "/audits", url.Values{"url": {"mine.example"}})
	e.work()
	separate, _ := other.want(200, "GET", "/audits/3", nil)
	if strings.Contains(separate, "Audit history") || strings.Contains(separate, "/audits/2") {
		t.Error("cross-workspace history")
	}
}
