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
	for _, p := range []string{"/", "/projects/new"} {
		resp, err := http.Get(e.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("GET %s without auth: %d", p, resp.StatusCode)
		}
	}
}

func TestUICreateProjectViaForm(t *testing.T) {
	e := newEnv(t)
	if resp, body := e.page("/"); resp.StatusCode != 200 || !strings.Contains(body, "New project") {
		t.Fatalf("empty overview: %d", resp.StatusCode)
	}
	if resp, body := e.page("/projects/new"); resp.StatusCode != 200 || !strings.Contains(body, `name="journeys"`) {
		t.Fatalf("new form: %d", resp.StatusCode)
	}

	resp, _ := e.form("/projects/new", projectForm("Shop · prod"), "same-origin")
	if resp.StatusCode != 303 {
		t.Fatalf("create: %d", resp.StatusCode)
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
	v.Set("schedule", "custom") // custom with an empty cron field means "no schedule"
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
	resp, _ := e.page("/")
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline' 'unsafe-eval") {
		t.Fatalf("csp: %q", csp)
	}
}
