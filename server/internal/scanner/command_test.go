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

// Browsers that open strangers' pages get what a program needs to start, and none of the server's secrets.
func TestCLIGetsNoSecrets(t *testing.T) {
	for _, name := range []string{"TAGPROOF_API_TOKEN", "TAGPROOF_SMTP_PASSWORD", "TAGPROOF_MAIL_SECRET", "TAGPROOF_FRONT_SECRET", "TAGPROOF_LOGIN_GOOGLE_SECRET", "TAGPROOF_SMTP_USER", "TAGPROOF_NOTIFY", "AWS_SECRET_ACCESS_KEY", "DATABASE_URL", "HTTPS_PROXY", "NODE_OPTIONS", "SOMETHING_NEW"} {
		value := "--title=very-secret" // valid as NODE_OPTIONS too
		t.Setenv(name, value)
	}
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "/browsers")
	t.Setenv("TZ", "UTC")
	c := &CLI{Script: script(t, `const e = process.env; console.log("PATH" in e || "Path" in e, e.TZ, e.PLAYWRIGHT_BROWSERS_PATH, Object.entries(e).filter(([k, v]) => v.includes("very-secret") || /TAGPROOF_(?!PARENT_PIPE)/.test(k)).map(([k]) => k).join()); process.exit(2)`)}
	var cfg *ConfigError
	if err := c.Validate(context.Background(), "a", "b"); !errors.As(err, &cfg) || cfg.Msg != "true UTC /browsers" {
		t.Fatalf("got %v", err)
	}
}

// Scans are kept out of private networks unless the server was told otherwise.
func TestScanIsPublicOnly(t *testing.T) {
	for _, allow := range []bool{false, true} {
		c := &CLI{Script: script(t, `console.log(process.argv.includes("--public-only")); process.exit(2)`)}
		_, err := c.Run(context.Background(), Job{OutDir: t.TempDir(), AllowPrivate: allow})
		var cfg *ConfigError
		if want := map[bool]string{false: "true", true: "false"}[allow]; !errors.As(err, &cfg) || cfg.Msg != want {
			t.Errorf("allowed %v: %v", allow, err)
		}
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
