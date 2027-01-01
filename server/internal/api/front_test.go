package api_test

import (
	"fmt"
	"net/url"
	"testing"

	"tagproof/server/internal/api"
)

func TestBehindFront(t *testing.T) {
	const secret = "a-secret-of-both-0123456789"
	e := newAuditEnv(t, func(s *api.Server) {
		s.PublicAudit, s.TrustProxy, s.Front, s.PublicURL = true, true, secret, "https://app.example"
	})
	post := func(i int, hdr ...string) int {
		resp, _ := e.anon("POST", "/audit", url.Values{"url": {fmt.Sprintf("s%d.example", i)}}, hdr...)
		return resp.StatusCode
	}
	// All visitors come from the address of the front; each still has a limit of their own.
	for i := range 12 {
		if c := post(i, "X-Forwarded-For", "198.51.100.1", "X-TagProof-Front", secret, "X-TagProof-Visitor", fmt.Sprintf("203.0.113.%d", i%3)); c != 303 {
			t.Fatalf("audit %d: %d", i, c)
		}
	}
	for i := 20; i < 23; i++ {
		want := map[bool]int{true: 303, false: 429}[i == 20]
		if c := post(i, "X-Forwarded-For", "198.51.100.1", "X-TagProof-Front", secret, "X-TagProof-Visitor", "203.0.113.0"); c != want {
			t.Fatalf("audit %d of one visitor: %d, want %d", i, c, want)
		}
	}
	// Without the secret nobody chooses an address.
	for i := 30; i < 36; i++ {
		want := map[bool]int{true: 303, false: 429}[i < 35]
		if c := post(i, "X-Forwarded-For", "198.51.100.9", "X-TagProof-Front", "guessed", "X-TagProof-Visitor", fmt.Sprintf("203.0.113.%d", i)); c != want {
			t.Fatalf("made-up visitor %d: %d, want %d", i, c, want)
		}
	}
	// An old browser says where a form comes from with Origin alone. The host in between hides the name; the front knows it.
	if resp, _ := e.anon("POST", "/audit", url.Values{"url": {"o.example"}}, "Origin", "https://app.example", "X-TagProof-Front", secret, "X-TagProof-Visitor", "203.0.113.77"); resp.StatusCode != 303 {
		t.Fatal("same origin:", resp.StatusCode)
	}
	if resp, _ := e.anon("POST", "/audit", url.Values{"url": {"p.example"}}, "Origin", "https://evil.example", "X-TagProof-Front", secret, "X-TagProof-Visitor", "203.0.113.78"); resp.StatusCode != 403 {
		t.Fatal("another origin:", resp.StatusCode)
	}

	for path, want := range map[string]string{"/login?next=%2Fteam": "https://app.example/login?next=%2Fteam", "//evil.example/x": "https://app.example//evil.example/x", "/healthz": "", "/api/projects": ""} {
		resp, _ := e.anon("GET", path, nil, "X-Forwarded-Host", "8080-abc.host.example")
		if got := resp.Header.Get("Location"); got != want {
			t.Errorf("%s from the old address goes to %q, want %q", path, got, want)
		}
	}
	for _, hdr := range [][]string{{"X-Forwarded-Host", "8080-abc.host.example", "X-TagProof-Front", secret}, {"X-Forwarded-Host", "app.example"}, nil} {
		if resp, _ := e.anon("GET", "/login", nil, hdr...); resp.StatusCode != 200 {
			t.Errorf("%v: %d", hdr, resp.StatusCode)
		}
	}
}
