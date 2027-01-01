package api_test

import (
	"net/url"
	"strings"
	"tagproof/server/internal/pull/fakeapi"
	"tagproof/server/internal/store"
	"testing"
)

func TestAgencyBoundaries(t *testing.T) {
	e := newTwo(t)
	if r, _ := e.as(e.tokens["south owner"], "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "New shop", 1)); r.StatusCode != 201 {
		t.Fatal(r.StatusCode)
	}
	for _, role := range []string{"south owner", "south analyst", "south viewer", "north owner"} {
		r, body := e.ask(role, "GET", "/", nil)
		show := role == "south analyst" || role == "south owner"
		if r.StatusCode != 200 || strings.Contains(body, "Agency dashboard") != show {
			t.Error(role, r.StatusCode)
		}
		if show {
			mustContain(t, body, "Across 2 shops", "Compare recent scans", "/scans/1", "No comparable pair")
		}
	}
}

func TestSelfServiceSourcesTogether(t *testing.T) {
	a := withApps(t)
	b := a.browser("south owner")
	const path = "/projects/1/recon"
	b.page(path, "Install Shopify app", "Choose GA4 property")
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
	b.page(path, "Manage orders", "Manage GA4", "Loaded ")
	a.fake.EndGoogle()
	b.to(gaAt+"/load", nil)
	a.loadAll()
	b.page(path, "Check access before comparing", "Manage orders")
	if c, _ := a.source(1, "orders"); c.State != store.SourceOK {
		t.Fatal("GA4 loss affected Shopify")
	}
}
