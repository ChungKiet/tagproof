package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/pull/fakeapi"
	"tagproof/server/internal/store"
)

// apps is a server with an app at Google and at Shopify, both simulated.
type apps struct {
	*two
	fake  *fakeapi.API
	shops *pull.Shops
	load  *pull.Runner
	app   *pull.GoogleApp
	told  []string
	now   time.Time
}

const publicURL = "https://tp.example.com"

func withApps(t *testing.T) *apps {
	a := &apps{fake: fakeapi.New("Asia/Ho_Chi_Minh"), now: time.Now()}
	a.fake.Fill(20, 10, 8)
	other := httptest.NewServer(a.fake)
	t.Cleanup(other.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a.two = newTwo(t, func(s *api.Server) {
		a.app = &pull.GoogleApp{ID: fakeapi.AppID, Secret: fakeapi.AppSecret, Status: pull.GoogleTesting, Base: other.URL}
		a.shops = &pull.Shops{Store: s.Store, Vault: s.Vault, App: &pull.ShopifyApp{ID: fakeapi.AppID, Secret: fakeapi.AppSecret, Scopes: []string{"read_orders"}, Base: other.URL}, DataDir: s.DataDir, Log: quiet,
			Now: func() time.Time { return a.now }, Tell: func(_ context.Context, ws int64, text string) { a.told = append(a.told, fmt.Sprint(ws, " ", text)) }}
		dial := pull.Dialer{Shopify: other.URL, Google: other.URL, GoogleApp: a.app, Installed: a.shops.Token}.Dial
		s.Dial, s.GoogleApp, s.Shops, s.Contact = dial, a.app, a.shops, "privacy@example.com"
		a.load = &pull.Runner{Store: s.Store, Vault: s.Vault, Dial: dial, Log: quiet}
	})
	return a
}

// browser is that of one person: it keeps its cookies.
type browser struct {
	*apps
	who string
	jar map[string]string
}

func (a *apps) browser(who string) *browser { return &browser{a, who, map[string]string{}} }

func (b *browser) open(method, address string, form url.Values) (*http.Response, string) {
	b.t.Helper()
	var hdr []string
	for k, v := range b.jar {
		hdr = append(hdr, "Cookie", k+"="+v)
	}
	resp, body := b.ask(b.who, method, strings.TrimPrefix(address, publicURL), form, hdr...)
	for _, c := range resp.Cookies() {
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
			b.t.Errorf("cookie %s can be read or sent too widely", c.Name)
		}
		b.jar[c.Name] = c.Value
	}
	return resp, body
}

// to posts a form that has to lead on, and gives back where to.
func (b *browser) to(path string, form url.Values) string {
	b.t.Helper()
	resp, body := b.open("POST", path, form)
	if resp.StatusCode != 303 {
		b.t.Fatalf("%s: %d %s", path, resp.StatusCode, reAlert(body))
	}
	return resp.Header.Get("Location")
}

func (b *browser) page(path string, wants ...string) string {
	b.t.Helper()
	resp, body := b.open("GET", path, nil)
	if resp.StatusCode != 200 {
		b.t.Fatalf("%s: %d", path, resp.StatusCode)
	}
	for _, w := range wants {
		if !strings.Contains(body, w) {
			b.t.Errorf("%s lacks %q", path, w)
		}
	}
	return body
}

// answer goes to the page of the other side, does something there and comes back.
func (b *browser) answer(address, how string) (*http.Response, string, string) {
	b.t.Helper()
	back, err := b.fake.Answer(address, how)
	if err != nil {
		b.t.Fatal(err)
	}
	if !strings.HasPrefix(back, publicURL+"/") {
		b.t.Fatalf("comes back at %q", back)
	}
	resp, body := b.open("GET", back, nil)
	return resp, body, back
}

func (b *browser) confirm(at string) {
	b.t.Helper()
	m := reDraft.FindStringSubmatch(b.page(at))
	if m == nil {
		b.t.Fatal(at, "has nothing to confirm")
	}
	if to := b.to(at+"/confirm", url.Values{"id": {m[1]}}); !strings.HasSuffix(to, "done=connected") {
		b.t.Fatal(to)
	}
}

func (a *apps) loadAll() {
	a.t.Helper()
	for range 10 {
		if worked, err := a.load.RunDue(a.t.Context()); err != nil {
			a.t.Fatal(err)
		} else if !worked {
			return
		}
	}
}

func (a *apps) source(project int64, slot string) (*store.Connection, []store.SourceDay) {
	a.t.Helper()
	c, err := a.st.Connection(a.t.Context(), project, slot, false)
	if err != nil {
		return nil, nil
	}
	days, err := a.st.SourceDays(a.t.Context(), c.ID, true)
	if err != nil {
		a.t.Fatal(err)
	}
	return c, days
}

// onDisk looks for a text in the database and all files.
func (a *apps) onDisk(text string) (found []string) {
	filepath.WalkDir(a.data, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, e := os.ReadFile(p); e == nil && strings.Contains(string(b), text) {
				found = append(found, p)
			}
		}
		return nil
	})
	return found
}

const (
	gaAt   = "/projects/1/recon/connect/tracked-ga4"
	shopAt = "/projects/1/recon/connect/orders"
)

func TestSignInWithGoogle(t *testing.T) {
	a := withApps(t)
	me := a.browser("south owner")
	page := me.page(gaAt, "Sign in with Google", "test phase", "after 7 days", "Make a key yourself instead")
	if strings.Contains(strings.ToLower(page), "verified") || strings.Contains(page, fakeapi.AppSecret) {
		t.Error("the page claims a verification, or shows the secret")
	}
	refused := func(how, want string) {
		t.Helper()
		resp, body, back := me.answer(me.to(gaAt+"/google", nil), how)
		if resp.StatusCode != 422 || !strings.Contains(reAlert(body), want) {
			t.Errorf("%s: %d %s", how, resp.StatusCode, reAlert(body))
		}
		if resp, body := me.open("GET", back, nil); resp.StatusCode != 400 || !strings.Contains(body, "cannot go on") {
			t.Errorf("the same answer counts twice: %d", resp.StatusCode)
		}
		if c, _ := a.source(1, "tracked-ga4"); c != nil {
			t.Error("something is connected")
		}
	}
	refused("deny", "did not allow")
	refused("untick", "tick that box")
	a.fake.Set(func(f *fakeapi.API) { f.NoProperties = true })
	refused("allow", "sees no Google Analytics property")
	a.fake.Set(func(f *fakeapi.API) { f.NoProperties, f.AdminOff = false, true })
	refused("allow", "Admin API is not switched on")
	a.fake.Set(func(f *fakeapi.API) { f.AdminOff = false })
	if n := a.fake.GoogleKeys(); n > 1 { // the one without the permission opens nothing
		t.Errorf("%d sign-ins that lead nowhere are still open at Google", n)
	}

	resp, _, _ := me.answer(me.to(gaAt+"/google", nil), "allow")
	if to := resp.Header.Get("Location"); resp.StatusCode != 303 || to != gaAt+"?choose=1" {
		t.Fatal(resp.StatusCode, to)
	}
	me.page(gaAt, "Example &lt;Shop&gt; (123456789)", "Old blog (987654321)", "Another company")
	if strings.Contains(a.browser("south owner").page(gaAt), "google-refresh-") || len(a.onDisk("google-refresh-")) > 0 {
		t.Error("the key can be read")
	}
	if resp, body := me.open("POST", gaAt+"/property", url.Values{"property": {"555555555"}}); resp.StatusCode != 422 || !strings.Contains(body, "one of the properties in the list") {
		t.Errorf("a property that is not in the list: %d", resp.StatusCode)
	}
	// The wrong one is seen before anything is loaded, and another can be chosen without signing in again.
	me.to(gaAt+"/property", url.Values{"property": {fakeapi.Other}})
	me.page(gaAt, "Old blog", "987654321", "Europe/Berlin", "EUR", "No purchase in 7 days", "choose another property")
	me.page(gaAt+"?choose=1", "Which property?")
	me.to(gaAt+"/property", url.Values{"property": {fakeapi.Property}})
	me.confirm(gaAt)
	a.loadAll()
	c, days := a.source(1, "tracked-ga4")
	if c.State != store.SourceOK || c.Via != store.ViaGoogle || c.Name != "Example <Shop>" || len(days) < 20 {
		t.Fatalf("%s %s %q %d days: %s", c.State, c.Via, c.Name, len(days), c.Message)
	}
	me.page(gaAt, "up to date", "Sign in again, or use another property")

	// The access ends. Nothing is asked again until a person signs in, and what is there stays.
	a.fake.EndGoogle()
	me.to(gaAt+"/load", nil)
	a.loadAll()
	if c, _ := a.source(1, "tracked-ga4"); c.State != pull.Refused || c.NextAt != nil || !strings.Contains(c.Message, "every 7 days") {
		t.Errorf("%s %v %s", c.State, c.NextAt, c.Message)
	}
	me.page(gaAt, "needs you", "Sign in with Google again")
	me.answer(me.to(gaAt+"/google", nil), "allow")
	me.to(gaAt+"/property", url.Values{"property": {fakeapi.Property}})
	me.confirm(gaAt)
	a.loadAll()
	if now, d := a.source(1, "tracked-ga4"); now.ID != c.ID || now.State != store.SourceOK || len(d) != len(days) {
		t.Errorf("a new sign-in began anew: %s %d days", now.State, len(d))
	}

	// Google ends all or nothing of what a person allowed, so with a second project it is left alone.
	p := &store.Project{Name: "Second", Journeys: "x", Plan: "x"}
	if err := a.st.CreateProject(store.In(t.Context(), a.south), p); err != nil {
		t.Fatal(err)
	}
	second := fmt.Sprintf("/projects/%d/recon/connect/tracked-ga4", p.ID)
	me.answer(me.to(second+"/google", nil), "allow")
	me.to(second+"/property", url.Values{"property": {fakeapi.Property}})
	me.confirm(second)
	if to := me.to(gaAt+"/disconnect", nil); !strings.HasSuffix(to, "done=disconnected-google") || a.fake.GoogleKeys() == 0 {
		t.Errorf("the other project lost its access: %s", to)
	}
	me.page(gaAt+"?done=disconnected-google", "myaccount.google.com/connections")
	a.loadAll()
	if c, _ := a.source(p.ID, "tracked-ga4"); c.State != store.SourceOK {
		t.Error("the other project does not load any more:", c.Message)
	}
	if to := me.to(second+"/disconnect", nil); !strings.HasSuffix(to, "done=disconnected-revoked") || a.fake.GoogleKeys() != 0 {
		t.Errorf("the access is still open at Google: %s, %d", to, a.fake.GoogleKeys())
	}
	// Left without a choice, and stopped by hand.
	me.answer(me.to(gaAt+"/google", nil), "allow")
	if to := me.to(gaAt+"/cancel", nil); !strings.HasSuffix(to, "done=connect-dropped") || a.fake.GoogleKeys() != 0 {
		t.Errorf("%s, %d keys", to, a.fake.GoogleKeys())
	}
	if strings.Contains(a.log.String(), "google-refresh-") || strings.Contains(a.log.String(), "code-") {
		t.Error("the log has a key or a code")
	}
}

// What comes back counts for the person, the browser and the role it began with.
func TestSignInsCannotBeStolen(t *testing.T) {
	a := withApps(t)
	for _, who := range []string{"south analyst", "south viewer", "north owner"} {
		for _, at := range []string{gaAt + "/google", shopAt + "/install", gaAt + "/property"} {
			if resp, _ := a.browser(who).open("POST", at, url.Values{"shop": {fakeapi.Shop}}); resp.StatusCode != 403 && resp.StatusCode != 404 {
				t.Errorf("%s may start %s: %d", who, at, resp.StatusCode)
			}
		}
	}
	stopped := func(what string, b *browser, address string) {
		t.Helper()
		back, err := a.fake.Answer(address, "allow")
		if err != nil {
			t.Fatal(err)
		}
		if resp, body := b.open("GET", back, nil); resp.StatusCode != 400 || strings.Contains(body, "SOUTH") {
			t.Errorf("%s: %d", what, resp.StatusCode)
		}
	}
	for _, x := range []struct {
		at   string
		form url.Values
	}{{gaAt + "/google", nil}, {shopAt + "/install", url.Values{"shop": {fakeapi.Shop}}}} {
		me := a.browser("south owner")
		stopped("another browser", a.browser("south owner"), me.to(x.at, x.form))
		thief := a.browser("north owner")
		address := me.to(x.at, x.form)
		thief.jar = map[string]string{"tagproof_oauth": me.jar["tagproof_oauth"]}
		stopped("another person with the same browser", thief, address)
		if u, _ := url.Parse(me.to(x.at, x.form)); u != nil {
			q := u.Query()
			q.Set("state", "made-up")
			u.RawQuery = q.Encode()
			stopped("a state that was made up", me, u.String())
		}
	}
	if a.fake.Exchanges != 0 || a.fake.GoogleKeys() != 0 {
		t.Error("a code was used although nobody was entitled")
	}
	// The role is asked for again at the end: it can be gone by then.
	me := a.browser("south owner")
	google, shop := me.to(gaAt+"/google", nil), me.to(shopAt+"/install", url.Values{"shop": {fakeapi.Shop}})
	if err := a.st.SetRole(t.Context(), a.south, a.users["south analyst"].ID, store.Owner); err != nil { // one has to be left
		t.Fatal(err)
	}
	if err := a.st.SetRole(t.Context(), a.south, a.users["south owner"].ID, store.Analyst); err != nil {
		t.Fatal(err)
	}
	stopped("a role that is gone", me, google)
	stopped("a role that is gone", me, shop)

	// A server without apps offers and answers nothing of it.
	plain := newTwo(t)
	_, page := plain.ask("south owner", "GET", gaAt, nil)
	if strings.Contains(page, "Sign in with Google") {
		t.Error("offers a sign-in that cannot work")
	}
	for _, at := range []string{"GET /oauth/google/back?state=x", "GET /shopify", "GET /shopify/link", "GET /shopify/back", "POST /hooks/shopify", "POST " + gaAt + "/google", "POST " + shopAt + "/install"} {
		method, path, _ := strings.Cut(at, " ")
		if resp, _ := plain.ask("south owner", method, path, nil); resp.StatusCode != 404 {
			t.Errorf("%s: %d", at, resp.StatusCode)
		}
	}
}

func (a *apps) install(b *browser) {
	a.t.Helper()
	resp, body, _ := b.answer(b.to(shopAt+"/install", url.Values{"shop": {"https://admin.shopify.com/store/example-shop"}}), "allow")
	if resp.StatusCode != 303 {
		a.t.Fatal(resp.StatusCode, reAlert(body))
	}
	b.confirm(shopAt)
	a.loadAll()
}

func (a *apps) hook(topic, id string, at time.Time, body map[string]any) int {
	a.t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	if _, ok := body["shop_domain"]; !ok {
		body["shop_domain"] = fakeapi.Shop
	}
	resp, err := http.DefaultClient.Do(fakeapi.Hook(a.srv.URL, topic, id, at, body))
	if err != nil {
		a.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (a *apps) work() {
	a.t.Helper()
	if err := a.shops.Work(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
}

func TestInstallInTheShop(t *testing.T) {
	a := withApps(t)
	me := a.browser("south owner")
	me.page(shopAt, "Install in Shopify", "read orders", "Make a key yourself instead")
	if resp, body := me.open("POST", shopAt+"/install", url.Values{"shop": {"evil.example.com"}}); resp.StatusCode != 422 || !strings.Contains(body, "ends in .myshopify.com") {
		t.Errorf("another address: %d", resp.StatusCode)
	}
	address := me.to(shopAt+"/install", url.Values{"shop": {fakeapi.Shop}})
	if u, _ := url.Parse(address); u.Query().Get("scope") != "read_orders" {
		t.Error("asks for more than it needs:", u.Query().Get("scope"))
	}
	// Whoever changes the answer on the way, or sends it late, gets nowhere.
	back, _ := a.fake.Answer(address, "allow")
	u, _ := url.Parse(back)
	for name, change := range map[string]func(url.Values){
		"another shop":      func(q url.Values) { q.Set("shop", "evil.myshopify.com") },
		"without signature": func(q url.Values) { q.Del("hmac") },
		"a name twice":      func(q url.Values) { q.Add("shop", "evil.myshopify.com") },
		"an hour late":      func(q url.Values) { fakeapi.Sign(q, time.Now().Add(-time.Hour)) },
	} {
		q := u.Query()
		change(q)
		if resp, _ := me.open("GET", "/shopify/back?"+q.Encode(), nil); resp.StatusCode != 400 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	a.install(me)
	c, days := a.source(1, "orders")
	if c.State != store.SourceOK || c.Via != store.ViaInstall || len(days) < 20 {
		t.Fatalf("%s %d days: %s", c.State, len(days), c.Message)
	}
	me.page(shopAt, "up to date", "Example Shop", "Install the app again")
	if found := append(a.onDisk("app-token-"), a.onDisk("app-refresh-")...); len(found) > 0 {
		t.Error("the keys can be read in", found)
	}
	// The keys change every hour. Each new pair is stored before it is used.
	was := a.fake.Exchanges
	for i := range 4 {
		a.now = a.now.Add(time.Hour)
		me.to(shopAt+"/load", nil)
		a.loadAll()
		if c, _ := a.source(1, "orders"); c.State != store.SourceOK {
			t.Fatalf("load %d: %s", i, c.Message)
		}
	}
	if a.fake.Exchanges < was+4 {
		t.Errorf("%d renewals", a.fake.Exchanges-was)
	}
	a.fake.SignOut() // the short key ends early
	me.to(shopAt+"/load", nil)
	a.loadAll()
	if c, _ := a.source(1, "orders"); c.State != store.SourceOK {
		t.Error("a key that ended early is not renewed:", c.Message)
	}

	// A project that rests for months does not lose its shop: the long key would end after 90 days.
	was = a.fake.Exchanges
	for range 3 {
		a.now = a.now.AddDate(0, 0, 40)
		if err := a.shops.Sweep(t.Context(), a.now); err != nil {
			t.Fatal(err)
		}
	}
	if a.fake.Exchanges != was+3 {
		t.Errorf("%d renewals while nothing was loaded", a.fake.Exchanges-was)
	}

	// One shop, one workspace. The other one learns it only after the shop itself agreed, and breaks nothing.
	p := &store.Project{Name: "NORTH shop", Journeys: "x", Plan: "x"}
	if err := a.st.CreateProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	north, there := a.browser("north owner"), fmt.Sprintf("/projects/%d/recon/connect/orders", p.ID)
	was = a.fake.Exchanges
	resp, body, _ := north.answer(north.to(there+"/install", url.Values{"shop": {fakeapi.Shop}}), "allow")
	if resp.StatusCode != 422 || !strings.Contains(reAlert(body), "another workspace") || strings.Contains(body, "SOUTH") || a.fake.Exchanges != was {
		t.Errorf("%d %s", resp.StatusCode, reAlert(body))
	}
	// The app is removed. Nothing is loaded, what is there stays for now, and the owners hear of it.
	a.fake.Uninstall()
	if code := a.hook("app/uninstalled", "u1", time.Now(), map[string]any{"myshopify_domain": fakeapi.Shop}); code != 200 {
		t.Fatal(code)
	}
	a.work()
	c, days = a.source(1, "orders")
	if c.State != pull.Refused || c.NextAt != nil || len(days) < 20 || len(a.told) != 1 || !strings.HasPrefix(a.told[0], fmt.Sprint(a.south, " ")) {
		t.Errorf("%s %v %d days %q", c.State, c.NextAt, len(days), a.told)
	}
	me.page(shopAt, "needs you", "removed from the shop")
	if x, _ := a.st.GetShop(t.Context(), fakeapi.Shop); x == nil || len(x.Secret) != 0 {
		t.Error("the key is still there")
	}
	// Then the shop goes to North, and South has nothing of it any more.
	resp, body, _ = north.answer(north.to(there+"/install", url.Values{"shop": {fakeapi.Shop}}), "allow")
	if resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode, reAlert(body))
	}
	north.confirm(there)
	a.loadAll()
	if c, _ := a.source(1, "orders"); c != nil {
		t.Error("South still has the shop")
	}
	if c, d := a.source(p.ID, "orders"); c == nil || c.State != store.SourceOK || len(d) < 20 {
		t.Error("North has not got the shop")
	}
	if runs, _ := a.st.ListReconRuns(t.Context(), 1, 10); len(runs) != 0 {
		t.Errorf("South still has %d comparisons with orders of the shop", len(runs))
	}
	// Disconnecting deletes the key with it.
	if to := north.to(there+"/disconnect", nil); !strings.HasSuffix(to, "done=disconnected") {
		t.Error(to)
	}
	if x, err := a.st.GetShop(t.Context(), fakeapi.Shop); err != store.ErrNotFound {
		t.Error("the key of the shop is still there", x)
	}
}

// The owner of a shop finds TagProof at Shopify, not the other way round.
func TestInstallBeginsInTheShop(t *testing.T) {
	a := withApps(t)
	open := func(b *browser) string {
		t.Helper()
		resp, _ := b.open("GET", "/shopify?"+fakeapi.Sign(url.Values{"shop": {fakeapi.Shop}, "host": {"x"}}, time.Now()).Encode(), nil)
		if resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode)
		}
		return resp.Header.Get("Location")
	}
	if resp, _ := a.browser("").open("GET", "/shopify?shop="+fakeapi.Shop, nil); resp.StatusCode != 400 {
		t.Error("anybody can pretend to come from the shop:", resp.StatusCode)
	}
	b := a.browser("")
	address := open(b)
	if !strings.Contains(address, "/admin/oauth/authorize?") {
		t.Fatal("the owner is not asked at once:", address)
	}
	resp, _, _ := b.answer(address, "allow")
	if resp.Header.Get("Location") != "/shopify/link" {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := b.open("GET", "/shopify/link", nil); !strings.HasPrefix(resp.Header.Get("Location"), "/login?next=") {
		t.Error("no sign-in is asked for")
	}
	stranger := a.browser("north owner")
	if stranger.page("/shopify/link", "No shop is waiting"); stranger.jar["tagproof_shop"] != "" {
		t.Error("somebody else sees the shop")
	}
	b.who = "south owner"
	b.jar["tagproof_workspace"] = strconv.FormatInt(a.south, 10)
	b.page("/shopify/link", fakeapi.Shop, "SOUTH shop")
	if resp, _ := b.open("POST", "/shopify/link", url.Values{"project": {"99"}}); resp.StatusCode != 422 {
		t.Error("a project that is not there:", resp.StatusCode)
	}
	if to := b.to("/shopify/link", url.Values{"project": {"1"}}); to != shopAt {
		t.Fatal(to)
	}
	b.confirm(shopAt)
	a.loadAll()
	if c, _ := a.source(1, "orders"); c == nil || c.State != store.SourceOK {
		t.Fatal("not loaded")
	}
	// Opened again, it leads to the project; removed without a word of Shopify, the owner is asked again at once.
	if to := open(b); to != "/shopify/link" {
		t.Error(to)
	}
	b.page("/shopify/link", "Connected")
	a.fake.Uninstall()
	if to := open(b); !strings.Contains(to, "/admin/oauth/authorize?") {
		t.Error("installed again, and nobody is asked:", to)
	}
	if c, _ := a.source(1, "orders"); c.State != pull.Refused {
		t.Error("the end of the access is not seen")
	}
}

func TestShopifyAsksForData(t *testing.T) {
	a := withApps(t)
	me := a.browser("south owner")
	a.install(me)
	me.answer(me.to(gaAt+"/google", nil), "allow")
	me.to(gaAt+"/property", url.Values{"property": {fakeapi.Property}})
	me.confirm(gaAt)
	a.loadAll()
	compare := func() string {
		t.Helper()
		me.to("/projects/1/recon/run", nil)
		if ok, err := a.runner().RunNext(t.Context()); !ok || err != nil {
			t.Fatal(ok, err)
		}
		runs, _ := a.st.ListReconRuns(t.Context(), 1, 1)
		b, _ := json.Marshal(runs[0].Summary)
		return runs[0].Status + " " + string(b)
	}
	before := compare()
	if !strings.HasPrefix(before, "done") {
		t.Fatal(before)
	}

	// Only Shopify can ask.
	forged := fakeapi.Hook(a.srv.URL, "shop/redact", "x", time.Now(), map[string]any{"shop_domain": fakeapi.Shop})
	forged.Header.Set("X-Shopify-Hmac-Sha256", "AAAA")
	if resp, err := http.DefaultClient.Do(forged); err != nil || resp.StatusCode != 401 {
		t.Errorf("a forged request: %v %v", resp.StatusCode, err)
	}
	if code := a.hook("shop/redact", "y", time.Now(), map[string]any{"shop_domain": "another.myshopify.com"}); code != 400 {
		t.Errorf("header and body name two shops: %d", code)
	}
	if code := a.hook("orders/create", "z", time.Now(), nil); code != 200 {
		t.Errorf("a topic nobody asked for: %d", code)
	}
	if list, _ := a.st.NextShopEvents(t.Context()); len(list) != 0 {
		t.Fatalf("%d events", len(list))
	}

	orders := a.fake.Orders[30:32]
	ids := []json.Number{json.Number(strconv.Itoa(orders[0].ID)), json.Number(strconv.Itoa(orders[1].ID)), "4242"}
	person := map[string]any{"customer": map[string]any{"id": 77, "email": "somebody@secret.example", "phone": "+4915112345678"}, "orders_requested": ids, "data_request": map[string]any{"id": 9999}}
	for range 3 { // Shopify sends again what it thinks was lost
		if code := a.hook("customers/data_request", "d1", time.Now(), person); code != 200 {
			t.Fatal(code)
		}
	}
	a.told = nil
	a.work()
	a.work()
	if len(a.told) != 1 || !strings.Contains(a.told[0], "holds 2 of the orders") || !strings.Contains(a.told[0], "9999") {
		t.Errorf("%q", a.told)
	}
	me.page(shopAt, "What customers asked", "Request 9999", "holds 2 of the orders")
	if found := append(a.onDisk("somebody@secret"), a.onDisk("4915112345678")...); len(found) > 0 {
		t.Error("who asked is stored in", found)
	}

	// Forgotten: gone from the orders, from the purchases of GA4 and from every comparison, also after the next load.
	person["orders_to_redact"] = ids
	delete(person, "orders_requested")
	a.hook("customers/redact", "r1", time.Now(), person)
	holds := func() (n int) {
		t.Helper()
		for _, slot := range []string{"orders", "tracked-ga4"} {
			c, days := a.source(1, slot)
			var list []string
			if slot == "orders" {
				o, err := pull.Orders(t.Context(), a.st, c)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range o.List {
					list = append(list, x.RawID)
				}
			} else {
				o, err := pull.Purchases(t.Context(), a.st, c)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range o.List {
					list = append(list, x.RawTxnID)
				}
			}
			sum := 0
			for _, d := range days {
				sum += d.Count
			}
			if sum != len(list) {
				t.Errorf("%s: %d counted, %d there", slot, sum, len(list))
			}
			for _, id := range ids {
				if slices.Contains(list, id.String()) {
					n++
				}
			}
		}
		return n
	}
	if holds() < 3 {
		t.Fatal("the orders are not there to begin with")
	}
	a.work()
	if n := holds(); n != 0 {
		t.Errorf("%d are still there", n)
	}
	runs, _ := a.st.ListReconRuns(t.Context(), 1, 10)
	if len(runs) != 1 || runs[0].Status != store.ReconQueued {
		t.Errorf("the comparisons with them are still there: %+v", runs)
	}
	c, days := a.source(1, "orders")
	var all []string
	for _, d := range days {
		all = append(all, d.Day)
	}
	a.st.ChangedDays(t.Context(), c.ID, all, time.Now())
	me.to(shopAt+"/load", nil)
	me.to(gaAt+"/load", nil)
	a.loadAll()
	if n := holds(); n != 0 {
		t.Errorf("the next load brought %d back", n)
	}
	if after := compare(); !strings.HasPrefix(after, "done") {
		t.Error(after)
	}

	// An end that was sent before the app was installed again must not end the new installation.
	a.hook("app/uninstalled", "late", time.Now().Add(-24*time.Hour), nil)
	a.work()
	if c, _ := a.source(1, "orders"); c.State != store.SourceOK {
		t.Error("an old message ended a new installation")
	}
	// Asked to forget the shop while it uses the app: what it uses stays.
	a.hook("shop/redact", "s0", time.Now(), nil)
	a.work()
	if c, _ := a.source(1, "orders"); c == nil {
		t.Error("a shop that uses the app lost its orders")
	}

	// Removed, and 48 hours later Shopify asks to forget the shop.
	a.fake.Uninstall()
	a.hook("app/uninstalled", "u1", time.Now(), nil)
	a.hook("shop/redact", "s1", time.Now(), nil)
	a.work()
	a.work()
	if c, _ := a.source(1, "orders"); c != nil {
		t.Error("the orders are still there")
	}
	if runs, _ := a.st.ListReconRuns(t.Context(), 1, 10); len(runs) != 0 {
		t.Errorf("%d comparisons are still there", len(runs))
	}
	if cfg, _ := a.st.GetReconConfig(t.Context(), 1); slices.ContainsFunc(cfg.Sources, func(s store.ReconSource) bool { return s.Role == "orders" }) {
		t.Error("the project still compares orders it does not have")
	}
	if dirs, _ := os.ReadDir(filepath.Join(a.data, "recon", "runs")); len(dirs) != 0 {
		t.Errorf("%d reports are still on the disk", len(dirs))
	}
	if _, err := a.st.GetShop(t.Context(), fakeapi.Shop); err != store.ErrNotFound {
		t.Error("the shop is still known")
	}
	me.page("/projects/1", "SOUTH shop")
	_, history := me.open("GET", "/team", nil)
	if !strings.Contains(history, "deleted the orders of the shop") {
		t.Error("the history does not say why they are gone")
	}
	if strings.Contains(a.log.String(), fakeapi.AppSecret) || strings.Contains(a.log.String(), "secret.example") {
		t.Error("the log tells a secret")
	}
}

// If Shopify never asks, the time ends by itself.
func TestShopsThatLeft(t *testing.T) {
	a := withApps(t)
	me := a.browser("south owner")
	a.install(me)
	a.fake.Uninstall()
	me.to(shopAt+"/load", nil) // Shopify said nothing; the next load sees it
	a.now = a.now.Add(time.Hour)
	a.loadAll()
	if c, _ := a.source(1, "orders"); c.State != pull.Refused || !strings.Contains(c.Message, "Install it again") {
		t.Fatal(c.State, c.Message)
	}
	a.hook("app/uninstalled", "u", time.Now(), nil) // Shopify says it after all
	a.work()
	if len(a.told) != 1 {
		t.Errorf("the owners hear of it %d times", len(a.told))
	}
	for _, x := range []struct {
		days int
		kept bool
	}{{27, true}, {30, false}} {
		if err := a.shops.Sweep(t.Context(), a.now.AddDate(0, 0, x.days)); err != nil {
			t.Fatal(err)
		}
		if c, _ := a.source(1, "orders"); (c != nil) != x.kept {
			t.Errorf("after %d days: %v", x.days, c != nil)
		}
	}
	// Installed and never given to a project: the key does not stay.
	b := a.browser("")
	resp, _ := b.open("GET", "/shopify?"+fakeapi.Sign(url.Values{"shop": {fakeapi.Shop}}, time.Now()).Encode(), nil)
	b.answer(resp.Header.Get("Location"), "allow")
	if _, err := a.st.GetShop(t.Context(), fakeapi.Shop); err != nil {
		t.Fatal(err)
	}
	a.shops.Sweep(t.Context(), time.Now().Add(25*time.Hour))
	if _, err := a.st.GetShop(t.Context(), fakeapi.Shop); err != store.ErrNotFound {
		t.Error("the key of a shop nobody connected is still there")
	}
}

func TestPrivacyPage(t *testing.T) {
	a := withApps(t)
	resp, body := a.ask("", "GET", "/privacy", nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	for _, want := range []string{"Limited Use", "privacy@example.com", "tp.example.com", "28 days", "stay until somebody deletes them"} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if _, body := a.ask("", "GET", "/login", nil); !strings.Contains(body, `href="/privacy"`) {
		t.Error("no way to it from the sign-in")
	}
}
