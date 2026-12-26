package recon

import "testing"

func TestQuotedLeavesOutPeople(t *testing.T) {
	for in, want := range map[string]string{
		"anna@example.com": "(an email address)", "Mary Nguyen, 7 Garden Road": `"… …, 7 … …"`,
		"25 Decembre 2026": `"25 … 2026"`, "25 December 2026": `"25 December 2026"`, "12.5.7": `"12.5.7"`, "31/31/2026": `"31/31/2026"`,
	} {
		if got := quoted(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}
