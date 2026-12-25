package watch

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// site is a shop and Google Tag Manager in one.
type site struct {
	page     string
	code     int
	versions map[string]string
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/gtm.js" {
		v, ok := s.versions[r.URL.Query().Get("id")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "// Copyright 2012 Google Inc.\n(function(){\nvar data = {\n\"resource\": {\n  \"version\":\"%s\",\n  \"macros\":[]}};})()", v)
		return
	}
	w.WriteHeader(s.code)
	io.WriteString(w, s.page)
}

type fixture struct {
	*testing.T
	site  *site
	w     *Watcher
	st    *store.Store
	p     *store.Project
	clock time.Time
}

func setup(t *testing.T, page string) *fixture {
	s := &site{page: page, code: 200, versions: map[string]string{"GTM-DEMO123": "41"}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	f := &fixture{T: t, site: s, st: testutil.OpenStore(t), clock: time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)}
	f.p = &store.Project{Name: "Shop", Journeys: "# x\nbase_url: \"" + srv.URL + "\" # the shop\njourneys: []\n", Plan: "events: []", WatchChanges: true}
	if err := f.st.CreateProject(context.Background(), f.p); err != nil {
		t.Fatal(err)
	}
	f.w = &Watcher{Store: f.st, Log: slog.New(slog.DiscardHandler), AllowPrivate: true, gtm: srv.URL + "/gtm.js", Now: func() time.Time { return f.clock }}
	return f
}

// tick moves the clock to the next check and returns the state after it.
func (f *fixture) tick() *store.Watch {
	f.Helper()
	if wa, err := f.st.GetWatch(context.Background(), f.p.ID); err == nil {
		f.clock = wa.NextAt
	}
	if err := f.w.RunOnce(context.Background()); err != nil {
		f.Fatal(err)
	}
	wa, err := f.st.GetWatch(context.Background(), f.p.ID)
	if err != nil {
		f.Fatal(err)
	}
	return wa
}

func (f *fixture) refs() string {
	f.Helper()
	scans, err := f.st.ListScans(context.Background(), f.p.ID, 10)
	if err != nil {
		f.Fatal(err)
	}
	var out []string
	for _, sc := range scans {
		out = append(out, sc.Trigger+":"+sc.TriggerRef)
	}
	return strings.Join(out, "|")
}

const shopPage = `<script>(function(i){})('GTM-DEMO123');</script> GTM-DEMO123
<script>Shopify.theme = {"name":"Old  look","id":11,"schema_name":"Dawn","role":"main"};</script>`

func TestNewVersionStartsOneScan(t *testing.T) {
	f := setup(t, shopPage)
	if wa := f.tick(); len(wa.Live) != 2 || f.refs() != "" {
		t.Fatalf("the first check only remembers: %+v, scans %q", wa, f.refs())
	}
	if err := f.w.RunOnce(context.Background()); err != nil { // not due yet
		t.Fatal(err)
	}

	f.site.versions["GTM-DEMO123"] = "42"
	if wa := f.tick(); len(wa.Pending) != 1 || f.refs() != "" || wa.NextAt.Sub(f.clock) != confirm {
		t.Fatalf("one sighting is not enough: %+v, scans %q", wa, f.refs())
	}
	wa := f.tick()
	if want := "deploy:GTM-DEMO123 version 42 (was 41)"; f.refs() != want || wa.ScanID == 0 || len(wa.Pending) != 0 {
		t.Fatalf("scans %q, want %q; state %+v", f.refs(), want, wa)
	}
	f.tick()
	if strings.Count(f.refs(), "deploy") != 1 {
		t.Fatalf("one change, one scan: %q", f.refs())
	}
}

func TestFlappingVersionIsNotAChange(t *testing.T) {
	f := setup(t, shopPage)
	f.tick()
	for range 3 { // Google's servers answer in turn with the new and the old version
		f.site.versions["GTM-DEMO123"] = "42"
		f.tick()
		f.site.versions["GTM-DEMO123"] = "41"
		f.tick()
	}
	if f.refs() != "" {
		t.Fatalf("scans %q", f.refs())
	}
}

func TestThemeNewAndRemovedContainer(t *testing.T) {
	f := setup(t, shopPage)
	f.tick()
	f.site.page = strings.Replace(shopPage, `"name":"Old  look","id":11`, `"name":"Renamed","id":11`, 1)
	f.tick()
	if wa := f.tick(); f.refs() != "" || wa.Live["theme"].Name != "Renamed" {
		t.Fatalf("a new name is not a new theme: %q %+v", f.refs(), wa.Live)
	}
	f.site.versions["GTM-NEW1"] = "1"
	f.site.page = `GTM-NEW1 <script>Shopify.theme={"id":"12","name":"Summer"}</script> GTM-NOTREAL`
	f.tick()
	f.tick()
	want := `deploy:GTM-DEMO123 no longer on the page, GTM-NEW1 version 1 (new), Shopify theme "Summer" (was "Renamed")`
	if f.refs() != want {
		t.Fatalf("scans %q\nwant  %q", f.refs(), want)
	}
}

func TestProblemsKeepWhatWasKnown(t *testing.T) {
	f := setup(t, shopPage)
	f.tick()
	f.site.code = 403
	wa := f.tick()
	if !strings.Contains(wa.Message, "HTTP 403") || len(wa.Live) != 2 || wa.NextAt.Sub(f.clock) != afterError {
		t.Fatalf("%+v", wa)
	}
	f.site.code = 200
	f.site.versions["GTM-DEMO123"] = "43"
	f.tick()
	if wa = f.tick(); wa.Message != "" || !strings.Contains(f.refs(), "version 43 (was 41)") {
		t.Fatalf("%+v scans %q", wa, f.refs())
	}
}

func TestNothingToWatchAndPrivateAddress(t *testing.T) {
	f := setup(t, "<h1>Hello</h1>")
	if wa := f.tick(); !strings.Contains(wa.Message, "nothing to watch") {
		t.Fatalf("%+v", wa)
	}
	f = setup(t, shopPage)
	f.w.AllowPrivate = false
	if wa := f.tick(); !strings.Contains(wa.Message, "-audit-allow-private") || strings.Contains(wa.Message, "127.0.0.1") {
		t.Fatalf("%+v", wa)
	}
}

func TestTurningOffForgets(t *testing.T) {
	ctx := context.Background()
	f := setup(t, shopPage)
	f.tick()
	if err := f.st.SetWatch(ctx, f.p.ID, false); err != nil {
		t.Fatal(err)
	}
	if due, err := f.st.DueWatches(ctx, f.clock.Add(24*time.Hour)); err != nil || len(due) != 0 {
		t.Fatalf("due %v err %v", due, err)
	}
	if err := f.st.SaveWatch(ctx, f.p.ID, &store.Watch{}); err != nil { // a check that was still running
		t.Fatal(err)
	}
	if _, err := f.st.GetWatch(ctx, f.p.ID); err != store.ErrNotFound {
		t.Fatalf("err %v", err)
	}
	f.site.versions["GTM-DEMO123"] = "99"
	if err := f.st.SetWatch(ctx, f.p.ID, true); err != nil {
		t.Fatal(err)
	}
	f.tick()
	f.tick()
	if f.refs() != "" {
		t.Fatalf("changes while it was off start nothing: %q", f.refs())
	}
}

func TestSite(t *testing.T) {
	for in, want := range map[string]string{
		"base_url: https://a.example/x # c":            "https://a.example/x",
		"devices: []\nbase_url: 'https://b.example'\n": "https://b.example",
		"journeys: []": "",
	} {
		if got := Site(&store.Project{Journeys: in}); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := Site(&store.Project{BaseURL: "https://c.example", Journeys: "base_url: https://a.example"}); got != "https://c.example" {
		t.Error(got)
	}
}
