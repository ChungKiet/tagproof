package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"tagproof/server/internal/pull/fakeapi"
	"tagproof/server/internal/store"
	"testing"
)

func TestTodayBoundaries(t *testing.T) {
	e := newTwo(t)
	if r, _ := e.as(e.tokens["south owner"], "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "New shop", 1)); r.StatusCode != 201 {
		t.Fatal(r.StatusCode)
	}
	for _, role := range []string{"south owner", "south analyst", "south viewer", "north owner"} {
		r, body := e.ask(role, "GET", "/", nil)
		show := role == "south analyst" || role == "south owner"
		if r.StatusCode != 200 || strings.Contains(body, `id="shops"`) != show || role == "north owner" && strings.Contains(body, "SOUTH") {
			t.Error(role, r.StatusCode)
		}
		if show {
			mustContain(t, body, `data-status="blocked"`, "/scans/1", "Never checked", "New shop")
		}
	}
}

func TestGuideAfterGA4Quota(t *testing.T) {
	a := withApps(t)
	b := a.browser("south owner")
	const path = "/projects/1/recon"
	b.answer(b.to(gaAt+"/google", nil), "allow")
	b.to(gaAt+"/property", url.Values{"property": {fakeapi.Property}})
	b.confirm(gaAt)
	a.loadAll()
	before, days := a.source(1, "tracked-ga4")
	if before == nil || before.DoneAt == nil || len(days) == 0 {
		t.Fatal("need saved days before the retry")
	}
	a.fake.Set(func(api *fakeapi.API) {
		api.GA4 = func(_ int, _ string, w http.ResponseWriter) bool {
			fakeapi.Google(w, 429, "RESOURCE_EXHAUSTED", "Exhausted property tokens per hour.")
			return true
		}
	})
	b.to(gaAt+"/load", nil)
	a.loadAll()
	b.page(path, "Waiting for sync", "Saved records from", "Last success", before.DoneAt.UTC().Format("02 Jan 2006 15:04 UTC"))
	after, saved := a.source(1, "tracked-ga4")
	if after == nil || after.DoneAt == nil || !after.DoneAt.Equal(*before.DoneAt) || len(saved) != len(days) {
		t.Fatal("quota error changed saved data or last success")
	}
	a.fake.Set(func(api *fakeapi.API) { api.GA4 = nil })
	b.to(gaAt+"/load", nil)
	a.loadAll()
	if strings.Contains(b.page(path, "Loaded "), "Waiting for sync") {
		t.Fatal("source still marked waiting after recovery")
	}
}

func TestSelfServiceSourcesTogether(t *testing.T) {
	a := withApps(t)
	b := a.browser("south owner")
	const path = "/projects/1/recon"
	if strings.Contains(b.page(path, "Install Shopify app", "Choose GA4 property"), "Data readiness") {
		t.Fatal("preview requires two live sources")
	}
	a.install(b)
	b.answer(b.to(gaAt+"/google", nil), "allow")
	b.to(gaAt+"/property", url.Values{"property": {fakeapi.Property}})
	b.confirm(gaAt)
	a.loadAll()
	for _, slot := range []string{"orders", "tracked-ga4"} {
		c, days := a.source(1, slot)
		if c == nil || c.State != store.SourceOK || len(days) == 0 {
			t.Fatalf("no data from %s", slot)
		}
	}
	b.page(path, "Manage orders", "Manage GA4", "Loaded ", "Data readiness", "full days in common")
	_, dates := a.source(1, "tracked-ga4")
	first := dates[0].Day
	b.page(path+"?from="+first+"&to="+first, "/ 1</strong>", "Coverage by date")
	b.page(path+"?from=bad", "Choose a start and end date")
	a.fake.EndGoogle()
	b.to(gaAt+"/load", nil)
	a.loadAll()
	b.page(path, "Check access before comparing", "Manage orders", "Restore access to GA4")
	if c, _ := a.source(1, "orders"); c.State != store.SourceOK {
		t.Fatal("GA4 loss affected Shopify")
	}
}
