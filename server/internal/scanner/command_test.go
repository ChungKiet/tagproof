package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func script(t *testing.T, js string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "cli.js")
	if err := os.WriteFile(f, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCLIDoesNotSeeTheToken(t *testing.T) {
	t.Setenv("TAGPROOF_API_TOKEN", "very-secret")
	c := &CLI{Script: script(t, `console.log(JSON.stringify(process.env)); process.exit(2)`)}
	var cfg *ConfigError
	if err := c.Validate(context.Background(), "a", "b"); !errors.As(err, &cfg) || strings.Contains(cfg.Msg, "very-secret") {
		t.Fatalf("token passed on, or no answer: %v", err)
	}
}

func TestHangingAuditIsStopped(t *testing.T) {
	c := &CLI{AuditTimeout: time.Second, Script: script(t, `setInterval(() => {}, 1000)`)}
	start := time.Now()
	_, err := c.Audit(context.Background(), AuditJob{URL: "https://x.example/", OutDir: t.TempDir()})
	var cfg *ConfigError
	if !errors.As(err, &cfg) || !strings.Contains(cfg.Msg, "slowly") {
		t.Fatalf("got %v", err)
	}
	if d := time.Since(start); d > 9*time.Second {
		t.Fatalf("stopped only after %s", d)
	}
}
