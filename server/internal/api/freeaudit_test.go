package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tagproof/server/internal/testutil"
)

type verifyTransport func(*http.Request) (*http.Response, error)

func (v verifyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return v(r) }

func TestFreeAudit(t *testing.T) {
	for _, hosts := range []string{"", "*.example.com", "localhost", "127.0.0.1", "x.example:80", "https://shop.example", "x.example/path"} {
		if _, err := NewFreeAudit("https://demo.example", "site", "key", hosts); err == nil {
			t.Fatal(hosts)
		}
	}
	for _, key := range []string{"", " "} {
		if _, err := NewFreeAudit("https://demo.example", "site", key, "shop.example"); err == nil {
			t.Fatal("missing secret")
		}
	}
	f, err := NewFreeAudit("https://demo.example", "site", "private-key", "shop.example, www.shop.example")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.client.Transport = verifyTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://challenges.cloudflare.com/turnstile/v0/siteverify" || r.PostFormValue("secret") != "private-key" {
			t.Fatal("bad verification request")
		}
		data := `{"success":true,"hostname":"demo.example","action":"free_audit"}`
		switch r.PostFormValue("response") {
		case "fail":
			data = `{"success":false}`
		case "wrong":
			data = strings.Replace(data, "demo.example", "elsewhere.example", 1)
		case "other":
			data = strings.Replace(data, "free_audit", "login", 1)
		case "error":
			return nil, io.EOF
		case "broken":
			data = "{"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	s := &Server{Store: testutil.OpenStore(t), Token: "auth", PublicURL: "https://demo.example", PublicAudit: true, FreeAudit: f, Log: slog.Default(), DataDir: t.TempDir()}
	handler := s.Handler()
	do := func(path string, form url.Values, ip string, want int) *httptest.ResponseRecorder {
		method := "GET"
		if form != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.RemoteAddr = ip + ":1234"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %d want %d", path, w.Code, want)
		}
		if strings.Contains(w.Body.String(), "private-key") {
			t.Fatal("secret in response")
		}
		return w
	}
	ip := "192.0.2.5"
	w := do("/audit", nil, ip, 200)
	if !strings.Contains(w.Body.String(), `name="authorized"`) || !strings.Contains(w.Body.String(), `data-sitekey="site"`) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-src https://challenges.cloudflare.com") {
		t.Fatal("widget or policy missing")
	}
	if w := do("/audit/status", nil, ip, 200); w.Body.String() != `{"freeAudit":true}` || w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("offline")
	}
	if w := do("/demo", nil, ip, 200); strings.Contains(w.Header().Get("Content-Security-Policy"), "challenges.cloudflare.com") {
		t.Fatal("widget outside audit form")
	}
	form := url.Values{"url": {"shop.example"}, "once": {"one"}, "cf-turnstile-response": {"ok"}}
	do("/audit", form, ip, 400)
	form.Set("authorized", "yes")
	for _, site := range []string{"evilshop.example", "http://shop.example", "shop.example/?key=123", "shop.example:8443"} {
		form.Set("url", site)
		do("/audit", form, ip, 403)
	}
	form.Set("url", "shop.example")
	form.Set("product", "/item?key=123")
	do("/audit", form, ip, 403)
	form.Del("product")
	if calls != 0 {
		t.Fatal("verification before address checks")
	}
	for _, token := range []string{"", strings.Repeat("x", 2049), "wrong", "fail", "other", "broken", "error"} {
		form.Set("cf-turnstile-response", token)
		do("/audit", form, ip, 403)
	}
	form.Set("cf-turnstile-response", "ok")
	link := do("/audit", form, ip, 303).Header().Get("Location")
	before := calls
	if link == "" || do("/audit", form, ip, 303).Header().Get("Location") != link || before != calls {
		t.Fatal("repeated submission")
	}
	if !strings.Contains(do(link, nil, ip, 200).Body.String(), "24 hours") {
		t.Fatal("missing expiry")
	}
	form.Set("once", "two")
	do("/audit", form, ip, 303)
	form.Set("once", "three")
	do("/audit", form, ip, 429)
	do("/audit", form, "192.0.2.6", 303)
	s.FreeAudit = nil
	do("/audit/status", nil, ip, 404)
}
