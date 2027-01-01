package main

import (
	"strings"
	"testing"
)

func TestKeepDaysFromTheEnvironment(t *testing.T) {
	for v, want := range map[string]int{"": 0, "0": 0, "45": 45, "45d": -1, "1.5": -1, "x": -1, "-3": -3} {
		t.Setenv("TAGPROOF_KEEP_DAYS", v)
		if got := envInt("TAGPROOF_KEEP_DAYS"); got != want {
			t.Errorf("%q: %d, want %d", v, got, want)
		}
	}
	for _, days := range []int{-1, -3} {
		if err := run(nil, "127.0.0.1:0", t.TempDir(), "", "", 1, 0, "", false, days, auditOptions{}); err == nil {
			t.Errorf("%d days accepted", days)
		}
	}
}

func TestSignInApp(t *testing.T) {
	for _, c := range []struct{ id, secret, token, url, want string }{
		{"", "", "", "", ""},
		{"i", "s", "t", "https://tp.example.com", ""},
		{"i", "s", "t", "http://localhost:8080", ""},
		{"i", "", "t", "https://tp.example.com", "belong together"},
		{"i", "s", "", "https://tp.example.com", "TAGPROOF_API_TOKEN"},
		{"i", "s", "t", "http://tp.example.com", "https"},
		{"i", "s", "t", "", "https"},
	} {
		app, err := signInApp(func(k string) string {
			return map[string]string{"TAGPROOF_LOGIN_GOOGLE_ID": c.id, "TAGPROOF_LOGIN_GOOGLE_SECRET": c.secret}[k]
		}, c.token, c.url)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) || (app != nil) != (c.id != "" && c.want == "") {
			t.Errorf("%+v: %v %v", c, app, err)
		}
	}
}

func TestOpenTo(t *testing.T) {
	for _, c := range []struct {
		signup        bool
		token, url    string
		mail, private bool
		want          string
	}{
		{false, "", "https://tp.example.com", false, true, ""},
		{true, "t", "http://127.0.0.1:8080", false, false, ""},
		{true, "t", "https://tp.example.com", true, false, ""},
		{true, "", "http://127.0.0.1:8080", false, false, "TAGPROOF_API_TOKEN"},
		{true, "t", "http://127.0.0.1:8080", false, true, "own network"},
		{true, "t", "https://tp.example.com", false, false, "mail server"},
		{true, "t", "http://192.168.1.5:8080", false, false, "mail server"},
	} {
		err := openTo(c.signup, c.token, c.url, c.mail, c.private)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v", c, err)
		}
	}
}
