package api_test

import (
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func (e *env) open(path string) (int, http.Header, string) {
	e.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func TestDemoIsPublicAndReadOnly(t *testing.T) {
	e := newEnv(t) // needs a token, public audits are off
	_, created := e.do("POST", "/api/projects", projectJSON, true)
	secretURL, _ := created["deploy_url"].(string)
	if secretURL == "" {
		t.Fatal("no project to keep out of the demo")
	}
	for path, want := range map[string][]string{
		"/demo":               {"sample shop", "proven problems found", "GA4 missed 18.4% of orders", "What is made up", "It cannot see", "A journey with a test order"},
		"/demo/report":        {"proven problems to fix", "How to fix", "/audit/example", "No order was placed"},
		"/demo/monitoring":    {"Part 1 stops at the checkout", "First scan after: GTM-DEMO123 version 42 (was 41)", "tracking checks pass again", "Meta Pixel &#34;Purchase&#34; was not sent"},
		"/demo/orders":        {"9000 sample orders", "81.6%", "orders received twice", "generated"},
		"/demo/scan-report":   {"Back to the demo", "demo-shop.example"},
		"/demo/orders-report": {"Back to the demo"},
		"/audit/example":      {"/demo"},
	} {
		code, h, body := e.open(path)
		if code != 200 {
			t.Errorf("%s: HTTP %d", path, code)
			continue
		}
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: %q is missing", path, w)
			}
		}
		if h.Get("Content-Security-Policy") == "" {
			t.Errorf("%s: no CSP", path)
		}
		// The only form is the switch between light and dark.
		for _, f := range regexp.MustCompile(`<form[^>]*>`).FindAllString(body, -1) {
			if !strings.Contains(f, `action="/theme"`) {
				t.Errorf("%s: a form in the demo: %s", path, f)
			}
		}
		for _, bad := range []string{"/hooks/deploy/", "/ingest/", "127.0.0.1:", "localhost", `href="/projects`, `href="/scans`, "<no value>"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s: contains %q", path, bad)
			}
		}
	}
	if code, h, _ := e.open("/projects/1"); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login") {
		t.Errorf("projects are open: %d", code)
	}
}

func TestWatchSetting(t *testing.T) {
	e := newEnv(t)
	on := strings.Replace(projectJSON, `{"name"`, `{"watch_changes":true,"name"`, 1)
	_, body := e.do("POST", "/api/projects", on, true)
	if body["watch_changes"] != true {
		t.Fatalf("not on: %v", body)
	}
	if _, body = e.do("PUT", "/api/projects/1", projectJSON, true); body["watch_changes"] != true {
		t.Fatal("an update without watch_changes changed it")
	}
	post := func(path string, v url.Values, origin string) int {
		req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		req.SetBasicAuth("x", token)
		resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("/projects/1/watch", url.Values{}, "https://evil.example"); code != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", code)
	}
	if code := post("/projects/1/watch", url.Values{}, e.srv.URL); code != http.StatusSeeOther {
		t.Fatalf("turn off: %d", code)
	}
	if _, body = e.do("GET", "/api/projects/1", "", true); body["watch_changes"] != false {
		t.Fatal("still on")
	}
	post("/projects/1/watch", url.Values{"on": {"1"}}, e.srv.URL)
	if _, body = e.do("GET", "/api/projects/1", "", true); body["watch_changes"] != true {
		t.Fatal("not on again")
	}
	if code := post("/projects/99/watch", url.Values{"on": {"1"}}, e.srv.URL); code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", code)
	}
}
