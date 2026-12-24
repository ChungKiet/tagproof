package scanner

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTailHidesServerPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scan-7")
	out := "Invalid " + filepath.ToSlash(dir) + "/tracking-plan.yaml:\n  - events: required\nsee " + dir + string(filepath.Separator) + "journeys.yaml"
	got := tail([]byte(out), 2000, dir)
	if strings.Contains(got, dir) || strings.Contains(got, filepath.ToSlash(dir)) {
		t.Fatalf("path leaked: %q", got)
	}
	if !strings.HasPrefix(got, "Invalid tracking-plan.yaml:") || !strings.HasSuffix(got, "see journeys.yaml") {
		t.Fatalf("got %q", got)
	}
	if long := tail([]byte(strings.Repeat("x", 50)), 10, dir); long != "…xxxxxxxxxx" {
		t.Fatalf("truncation: %q", long)
	}
}
