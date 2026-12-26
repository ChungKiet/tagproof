package main

import "testing"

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
