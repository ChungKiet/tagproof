package e2e

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/testutil"
)

// The real CLI audits the broken demo shop from its address; the files it writes run as a project.
func TestAuditFromAddress(t *testing.T) {
	if os.Getenv("TAGPROOF_E2E") == "" {
		t.Skip("set TAGPROOF_E2E=1 to run (needs npm run build and Playwright browsers)")
	}
	ctx := context.Background()
	sc := &scanner.CLI{Script: filepath.Join(repo, "dist", "cli.js"), Timeout: 8 * time.Minute}
	st := testutil.OpenStore(t)
	r := &auditsvc.Runner{Store: st, Auditor: sc, DataDir: t.TempDir(), AllowPrivate: true, Log: slog.New(slog.NewTextHandler(os.Stderr, nil))}
	_ = st.SetSetting(ctx, auditsvc.BrandName, "--headed") // a name that looks like an option is still a name

	shop := startShop(t, false)
	a, _, _ := st.EnqueueAudit(ctx, shop+"/")
	if _, err := r.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ = st.GetAudit(ctx, a.ID)
	if !a.Done() || a.Errors < 3 || len(a.Areas) != 5 {
		t.Fatalf("audit of the broken shop: %+v", a)
	}
	for _, f := range []string{"audit.html", "audit.pdf", "audit.json", "audit.log", "journeys.yaml", "tracking-plan.yaml"} {
		if fi, err := os.Stat(filepath.Join(a.ReportDir, f)); err != nil || fi.Size() == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	html, _ := os.ReadFile(filepath.Join(a.ReportDir, "audit.html"))
	if !strings.Contains(string(html), "<span>--headed</span>") || !strings.Contains(string(html), `href="audit.pdf"`) {
		t.Error("report lacks the brand name or the PDF link")
	}
	j, _ := os.ReadFile(filepath.Join(a.ReportDir, "journeys.yaml"))
	p, _ := os.ReadFile(filepath.Join(a.ReportDir, "tracking-plan.yaml"))
	rep, err := sc.Run(ctx, scanner.Job{Journeys: string(j), Plan: string(p), OutDir: t.TempDir()})
	if err != nil || rep.Summary.Errors == 0 {
		t.Fatalf("the daily check should find the same broken tracking: %+v %v", rep, err)
	}

	// The same address without permission for private networks: a sentence for the person who typed it.
	_, err = sc.Audit(ctx, scanner.AuditJob{URL: shop, OutDir: t.TempDir()})
	var cfg *scanner.ConfigError
	if !errors.As(err, &cfg) || strings.Contains(cfg.Msg, "\n") {
		t.Fatalf("private address: %v", err)
	}
	t.Log(cfg.Msg)
}
