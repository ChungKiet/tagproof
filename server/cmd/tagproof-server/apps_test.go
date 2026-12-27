package main

import (
	"strings"
	"testing"

	"tagproof/server/internal/pull"
)

func TestApps(t *testing.T) {
	with := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	if g, s, c, err := apps(with()); g != nil || s != nil || c != "" || err != nil {
		t.Error("apps out of nothing", g, s, c, err)
	}
	g, s, _, err := apps(with("TAGPROOF_GOOGLE_CLIENT_ID", "a", "TAGPROOF_GOOGLE_CLIENT_SECRET", "b", "TAGPROOF_SHOPIFY_CLIENT_ID", "c", "TAGPROOF_SHOPIFY_CLIENT_SECRET", "d", "TAGPROOF_CONTACT", "x@example.com"))
	if err != nil || g.Status != pull.GoogleTesting || strings.Join(s.Scopes, ",") != "read_orders" {
		t.Error("nobody said that Google verified the app, or it asks for too much", g, s, err)
	}
	for _, bad := range [][]string{{"TAGPROOF_GOOGLE_CLIENT_ID", "a"}, {"TAGPROOF_SHOPIFY_CLIENT_SECRET", "a"}, {"TAGPROOF_CONTACT", "nobody"},
		{"TAGPROOF_GOOGLE_CLIENT_ID", "a", "TAGPROOF_GOOGLE_CLIENT_SECRET", "b", "TAGPROOF_GOOGLE_APP", "yes"}} {
		if _, _, _, err := apps(with(bad...)); err == nil {
			t.Error(bad[0], "is accepted")
		}
	}
}
