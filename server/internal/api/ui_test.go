package api_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"tagproof/server/internal/scanner"
)

// form posts to the web UI the way a browser does: basic auth, url-encoded body,
// Sec-Fetch-Site header, and no redirect following.
func (e *env) form(path string, v url.Values, site string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(v.Encode()))
	req.SetBasicAuth("", token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if site != "" {
		req.Header.Set("Sec-Fetch-Site", site)
	}
	return e.send(req)
}

func (e *env) page(path string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.SetBasicAuth("", token)
	return e.send(req)
}

func (e *env) send(req *http.Request) (*http.Response, string) {
	e.t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func projectForm(name string) url.Values {
	return url.Values{
		"name":     {name},
		"base_url": {"https://shop.example.com"},
		"journeys": {"base_url: http://x\njourneys: []"},
		"plan":     {"name: x"},
		"schedule": {"@daily"},
		"devices":  {"iphone", "not-a-device"},
	}
}

func TestUIPagesRequireAuth(t *testing.T) {
	e := newEnv(t)
	for path, want := range map[string]string{"/": "/login", "/projects/new": "/login?next=%2Fprojects%2Fnew"} {
		req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		if resp, _ := e.send(req); resp.StatusCode != 303 || resp.Header.Get("Location") != want {
			t.Fatalf("GET %s without auth: %d %q", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	// Form posts without a session are refused, not redirected.
	req, _ := http.NewRequest("POST", e.srv.URL+"/projects/new", strings.NewReader(projectForm("x").Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := e.send(req); resp.StatusCode != 401 {
		t.Fatalf("POST without auth: %d", resp.StatusCode)
	}
	// The sign-in page and the assets it needs are public.
	for _, path := range []string{"/login", "/static/app.css", "/static/workspace.css", "/static/motion.css", "/static/fonts/overpass.woff2", "/static/fonts/overpass-mono.woff2"} {
		req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		if resp, _ := e.send(req); resp.StatusCode != 200 {
			t.Fatalf("GET %s: %d", path, resp.StatusCode)
		}
	}
}

func signIn(e *env, tok string, keep bool) *http.Response {
	e.t.Helper()
	v := url.Values{"token": {tok}, "next": {"/projects/new"}}
	if keep {
		v.Set("keep", "1")
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/login", strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, _ := e.send(req)
	return resp
}

func TestUISignInAndOut(t *testing.T) {
	e := newEnv(t)
	if resp := signIn(e, "wrong", false); resp.StatusCode != 401 {
		t.Fatalf("wrong token: %d", resp.StatusCode)
	}
	resp := signIn(e, token, true)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/new" {
		t.Fatalf("sign in: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "tagproof_session" {
			session = c
		}
	}
	if session == nil || !session.HttpOnly || session.MaxAge <= 0 || strings.Contains(session.Value, token) {
		t.Fatalf("session cookie: %+v", session)
	}
	get := func(c *http.Cookie) int {
		req, _ := http.NewRequest("GET", e.srv.URL+"/", nil)
		if c != nil {
			req.AddCookie(c)
		}
		r, _ := e.send(req)
		return r.StatusCode
	}
	if code := get(session); code != 200 {
		t.Fatalf("with session: %d", code)
	}
	forged := *session
	forged.Value = "9999999999." + strings.Repeat("0", 64)
	if code := get(&forged); code != 303 {
		t.Fatalf("forged session: %d", code)
	}

	req, _ := http.NewRequest("POST", e.srv.URL+"/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(session)
	r, _ := e.send(req)
	if r.StatusCode != 303 || !strings.HasPrefix(r.Header.Get("Location"), "/login") {
		t.Fatalf("logout: %d", r.StatusCode)
	}
	cleared := false
	for _, c := range r.Cookies() {
		cleared = cleared || (c.Name == "tagproof_session" && c.MaxAge < 0)
	}
	if !cleared {
		t.Fatal("logout must clear the cookie")
	}
}

func TestUISignInRateLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		signIn(e, "guess", false)
	}
	resp := signIn(e, token, false) // even the right token waits out the pause
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("after 5 wrong tokens: %d", resp.StatusCode)
	}
}

func TestUISignInRejectsOpenRedirect(t *testing.T) {
	e := newEnv(t)
	for _, next := range []string{"//evil.example.com", "https://evil.example.com", "/\\evil.example.com"} {
		v := url.Values{"token": {token}, "next": {next}}
		req, _ := http.NewRequest("POST", e.srv.URL+"/login", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if resp, _ := e.send(req); resp.Header.Get("Location") != "/" {
			t.Fatalf("next=%q redirected to %q", next, resp.Header.Get("Location"))
		}
	}
}

func TestUICreateProjectViaForm(t *testing.T) {
	e := newEnv(t)
	if resp, body := e.page("/"); resp.StatusCode != 200 || !strings.Contains(body, `href="/projects/new"`) {
		t.Fatalf("empty overview: %d", resp.StatusCode)
	}
	if resp, body := e.page("/projects/new"); resp.StatusCode != 200 || !strings.Contains(body, `name="journeys"`) {
		t.Fatalf("new form: %d", resp.StatusCode)
	}

	resp, _ := e.form("/projects/new", projectForm("Shop · prod"), "same-origin")
	if resp.StatusCode != 303 {
		t.Fatalf("create: %d", resp.StatusCode)
	}
	_, overview := e.page("/")
	if !strings.Contains(overview, "No scans yet") || !strings.Contains(overview, "0 of 1 project passed the last scan") || strings.Contains(overview, `class="gate-pill gate-passing"`) {
		t.Fatal("an unscanned project must not be shown as passing")
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/projects/") || !strings.HasSuffix(loc, "?done=created") {
		t.Fatalf("redirect: %q", loc)
	}

	ps, err := e.st.ListProjects(t.Context())
	if err != nil || len(ps) != 1 {
		t.Fatalf("projects: %v %d", err, len(ps))
	}
	p := ps[0]
	if p.Name != "Shop · prod" || p.Schedule != "@daily" || p.BaseURL != "https://shop.example.com" {
		t.Fatalf("stored project: %+v", p)
	}
	if len(p.Devices) != 1 || p.Devices[0] != "iphone" {
		t.Fatalf("unknown devices must be dropped: %v", p.Devices)
	}

	resp, body := e.page(loc)
	if resp.StatusCode != 200 || !strings.Contains(body, "Shop · prod") {
		t.Fatalf("project page: %d", resp.StatusCode)
	}

	// "Create and run first scan" queues a scan and opens it.
	v := projectForm("Shop · staging")
	v.Set("and_scan", "1")
	resp, _ = e.form("/projects/new", v, "same-origin")
	if loc := resp.Header.Get("Location"); resp.StatusCode != 303 || !strings.HasPrefix(loc, "/scans/") {
		t.Fatalf("create and scan: %d %q", resp.StatusCode, loc)
	}
}

func TestUINewFormStartsFromTemplate(t *testing.T) {
	e := newEnv(t)
	_, body := e.page("/projects/new")
	for _, want := range []string{"Start from the shop template", "Create and run first scan", "ga4.add_to_cart", "Edit the files"} {
		if !strings.Contains(body, want) {
			t.Errorf("new project form lacks %q", want)
		}
	}
}

func TestUIFormValidationKeepsInput(t *testing.T) {
	e := newEnv(t)
	v := projectForm("Shop")
	v.Set("plan", "events: [unclosed")
	e.sc.ValidateErr = &scanner.ConfigError{Msg: "plan line 1: unclosed flow sequence"}
	resp, body := e.form("/projects/new", v, "same-origin")
	e.sc.ValidateErr = nil
	if resp.StatusCode != 422 {
		t.Fatalf("bad plan: %d", resp.StatusCode)
	}
	if !strings.Contains(body, "unclosed flow sequence") {
		t.Fatal("the validation message must be shown")
	}
	if !strings.Contains(body, "events: [unclosed") || !strings.Contains(body, `value="Shop"`) {
		t.Fatal("the form must be re-rendered with what the user typed")
	}
	if ps, _ := e.st.ListProjects(t.Context()); len(ps) != 0 {
		t.Fatal("an invalid project was stored")
	}

	v = projectForm("Shop")
	v.Set("schedule", "every tuesday")
	if resp, _ := e.form("/projects/new", v, "same-origin"); resp.StatusCode != 400 {
		t.Fatalf("bad schedule: %d", resp.StatusCode)
	}

	e.create() // "Demo shop"
	if resp, body := e.form("/projects/new", projectForm("Demo shop"), "same-origin"); resp.StatusCode != 409 || !strings.Contains(body, "already exists") {
		t.Fatalf("duplicate name: %d", resp.StatusCode)
	}
}

func TestUISettingsSave(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	if resp, body := e.page("/projects/" + id + "/settings"); resp.StatusCode != 200 || !strings.Contains(body, "Demo shop") || !strings.Contains(body, "/hooks/deploy/") {
		t.Fatalf("settings page: %d", resp.StatusCode)
	}

	v := projectForm("Demo shop renamed")
	v.Set("preset", "") // manual only, whatever the hidden cron field says
	resp, _ := e.form("/projects/"+id+"/settings", v, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/"+id+"?done=saved" {
		t.Fatalf("save: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	ps, _ := e.st.ListProjects(t.Context())
	if ps[0].Name != "Demo shop renamed" || ps[0].Schedule != "" {
		t.Fatalf("saved: %+v", ps[0])
	}

	if resp, _ := e.page("/projects/999/settings"); resp.StatusCode != 404 {
		t.Fatalf("unknown project: %d", resp.StatusCode)
	}
}

func TestUIDeleteNeedsName(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))

	if resp, _ := e.form("/projects/"+id+"/delete", url.Values{"confirm": {"demo"}}, "same-origin"); resp.StatusCode != 400 {
		t.Fatalf("wrong name: %d", resp.StatusCode)
	}
	if ps, _ := e.st.ListProjects(t.Context()); len(ps) != 1 {
		t.Fatal("project deleted without confirmation")
	}

	resp, _ := e.form("/projects/"+id+"/delete", url.Values{"confirm": {"Demo shop"}}, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/?done=deleted" {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if ps, _ := e.st.ListProjects(t.Context()); len(ps) != 0 {
		t.Fatal("project still there")
	}
}

func TestUIFormsRejectCrossSite(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	posts := map[string]url.Values{
		"/projects/new":                 projectForm("Evil"),
		"/projects/" + id + "/settings": projectForm("Evil"),
		"/projects/" + id + "/delete":   {"confirm": {"Demo shop"}},
	}
	for path, v := range posts {
		if resp, _ := e.form(path, v, "cross-site"); resp.StatusCode != 403 {
			t.Fatalf("cross-site POST %s: %d", path, resp.StatusCode)
		}
	}
	ps, _ := e.st.ListProjects(t.Context())
	if len(ps) != 1 || ps[0].Name != "Demo shop" {
		t.Fatalf("cross-site posts changed data: %+v", ps)
	}
}

func TestUIStaticAndHeaders(t *testing.T) {
	e := newEnv(t)
	for path, ctype := range map[string]string{"/static/app.css": "text/css", "/static/app.js": "javascript"} {
		resp, body := e.page(path)
		if resp.StatusCode != 200 || len(body) < 100 || !strings.Contains(resp.Header.Get("Content-Type"), ctype) {
			t.Fatalf("%s: %d %q", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	if resp, _ := e.page("/static/nope.js"); resp.StatusCode != 404 {
		t.Fatalf("missing asset: %d", resp.StatusCode)
	}
	for _, path := range []string{"/", "/audits", "/login", "/projects/new", "/about"} {
		resp, _ := e.page(path)
		h := resp.Header
		if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: csp %q, cache %q", path, csp, h.Get("Cache-Control"))
		}
	}
}

func TestUIThemeChoice(t *testing.T) {
	e := newEnv(t)
	post := func(theme, next, site string) *http.Response {
		v := url.Values{"theme": {theme}, "next": {next}}
		req, _ := http.NewRequest("POST", e.srv.URL+"/theme", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", site)
		resp, _ := e.send(req)
		return resp
	}
	// Default: follow the system setting, the toggle offers "light" next.
	req, _ := http.NewRequest("GET", e.srv.URL+"/login", nil)
	if _, body := e.send(req); !strings.Contains(body, `data-theme="system"`) || !strings.Contains(body, `name="theme" value="light"`) {
		t.Fatal("default theme is not system")
	}
	// Choosing dark works on the sign-in page (no session) and goes back there.
	resp := post("dark", "/login?next=%2F", "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/login?next=%2F" {
		t.Fatalf("theme: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var c *http.Cookie
	for _, k := range resp.Cookies() {
		if k.Name == "tagproof_theme" {
			c = k
		}
	}
	if c == nil || c.Value != "dark" || c.MaxAge <= 0 {
		t.Fatalf("theme cookie: %+v", c)
	}
	req, _ = http.NewRequest("GET", e.srv.URL+"/login", nil)
	req.AddCookie(c)
	if _, body := e.send(req); !strings.Contains(body, `data-theme="dark"`) || !strings.Contains(body, `name="theme" value="system"`) {
		t.Fatal("dark theme not rendered")
	}
	// Unknown values, other sites and off-site redirects are refused.
	if resp := post("neon", "/", "same-origin"); resp.StatusCode != 400 {
		t.Fatalf("unknown theme: %d", resp.StatusCode)
	}
	if resp := post("dark", "/", "cross-site"); resp.StatusCode != 403 {
		t.Fatalf("cross-site theme: %d", resp.StatusCode)
	}
	if resp := post("light", "//evil.example.com", "same-origin"); resp.Header.Get("Location") != "/" {
		t.Fatalf("off-site next: %q", resp.Header.Get("Location"))
	}
	// A forged cookie value falls back to the system theme.
	req, _ = http.NewRequest("GET", e.srv.URL+"/login", nil)
	req.AddCookie(&http.Cookie{Name: "tagproof_theme", Value: `"><script>`})
	if _, body := e.send(req); !strings.Contains(body, `data-theme="system"`) {
		t.Fatal("bad cookie not ignored")
	}
}
