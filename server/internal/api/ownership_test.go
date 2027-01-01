package api_test

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"tagproof/server/internal/api"
	"testing"
)

func TestOwnershipRolesAndDNS(t *testing.T) {
	var txt string
	e := newTwo(t, func(s *api.Server) {
		s.LookupTXT = func(ctx context.Context, name string) ([]string, error) {
			if name != "_tagproof.shop.example." {
				t.Errorf("unexpected name %s", name)
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Error("no timeout")
			}
			return []string{"unrelated", txt}, nil
		}
	})
	setSite := func(host string) {
		data := strings.Replace(projectJSON, "{", "{\"base_url\":\"https://"+host+"/\",", 1)
		if resp, body := e.as(e.tokens["south owner"], "PUT", "/api/projects/1", data); resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode, body)
		}
	}
	setSite("shop.example")
	const path = "/projects/1"
	get := func() string { _, body := e.ask("south owner", "GET", path, nil); return body }
	data := url.Values{"host": {"shop.example"}, "action": {"generate"}}
	post := func(who string, want int) {
		t.Helper()
		if resp, _ := e.ask(who, "POST", path+"/ownership", data); resp.StatusCode != want {
			t.Fatalf("%s returned %d, want %d", who, resp.StatusCode, want)
		}
	}
	post("north owner", 404)
	post("south viewer", 403)
	post("south analyst", 403)
	post("south owner", 303)
	code := regexp.MustCompile("tagproof-verification=[a-zA-Z0-9]+").FindString(get())
	if code == "" {
		t.Fatal("no challenge")
	}
	for _, role := range []string{"south analyst", "south viewer"} {
		if _, body := e.ask(role, "GET", path, nil); strings.Contains(body, code) {
			t.Fatal("exposed challenge")
		}
	}
	data.Set("token", strings.TrimPrefix(code, "tagproof-verification="))
	data.Set("action", "check")
	txt = code + "extra"
	post("south owner", 303)
	mustContain(t, get(), "No matching record")
	txt = code
	post("south owner", 303)
	mustContain(t, get(), "DNS verified", "Record matched on")
	data.Set("action", "generate")
	post("south owner", 303)
	data.Set("action", "check")
	post("south owner", 409)
	if strings.Contains(get(), "DNS verified") {
		t.Error("replacement kept success")
	}
	setSite("another.example")
	post("south owner", 400)
	mustContain(t, get(), "Generate TXT record")
}
