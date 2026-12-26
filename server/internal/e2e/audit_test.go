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
	a, _, _ := st.EnqueueOwnAudit(ctx, shop+"/", shop+"/product.html?id=p2", false)
	if _, err := r.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ = st.GetAudit(ctx, a.ID)
	if !a.Done() || a.Errors < 3 || len(a.Areas) != 6 {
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
	if rep, err := scanner.LoadAudit(filepath.Join(a.ReportDir, "audit.json")); err != nil || rep.Product == nil || rep.Product.Path != "/product.html?id=p2" || !rep.Product.Chosen {
		t.Errorf("the chosen product was not used: %+v %v", rep, err)
	}
	// Checked again without a repair: the real CLI finds everything still there.
	b, _, err := st.EnqueueRecheck(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	b, _ = st.GetAudit(ctx, b.ID)
	if rep, err := scanner.LoadAudit(filepath.Join(b.ReportDir, "audit.json")); err != nil || rep.Compared == nil || len(rep.Compared.Open) != len(rep.Findings) || len(rep.Compared.Fixed)+len(rep.Compared.Unsure)+len(rep.Compared.Fresh) != 0 {
		t.Errorf("checked again: %+v %v", rep, err)
	}
	// Requirements chosen in the form become files the CLI accepts.
	d, err := sc.DraftPlan(ctx, filepath.Join(a.ReportDir, "audit.json"), scanner.PlanChoices{Actions: []string{"view_item", "begin_checkout"}, Consent: "strict"})
	if err != nil || d.Result == nil || len(d.Result.Requirements) != 2 || len(d.Result.Visits) != 3 || len(d.GA4IDs) == 0 {
		t.Fatalf("draft: %+v %v", d, err)
	}
	if err := sc.Validate(ctx, d.Result.Journeys, d.Result.Plan); err != nil {
		t.Fatal(err)
	}
	// They are also the start for a second shop.
	if p, err := sc.Preset(ctx, d.Result.Journeys, d.Result.Plan, "https://second.example"); err != nil || sc.Validate(ctx, p.Journeys, p.Plan) != nil || strings.Contains(p.Journeys, "127.0.0.1") || len(p.Choices.Actions) != 2 || p.Choices.Consent != "strict" || len(p.LeftOut) == 0 {
		t.Fatalf("for a second shop: %+v %v", p, err)
	}
	var unread *scanner.ConfigError
	if _, err := sc.Preset(ctx, "journeys: none", d.Result.Plan, ""); !errors.As(err, &unread) {
		t.Fatalf("files that cannot be read: %v", err)
	}
	if b, err := sc.Describe(ctx, scanner.DescribeJob{Journeys: d.Result.Journeys, Plan: d.Result.Plan, Devices: []string{"iphone"}}); err != nil || len(b.Requirements) != 2 || len(b.Visits) != 3 || b.Devices[0] != "iPhone" || len(b.Requirements[0].Gaps) == 0 {
		t.Fatalf("in words: %+v %v", b, err)
	}
	if d, err := sc.DraftPlan(ctx, filepath.Join(a.ReportDir, "audit.json"), scanner.PlanChoices{}); err != nil || d.Result != nil || len(d.Errors) != 2 {
		t.Fatalf("nothing chosen: %+v %v", d, err)
	}
	j, _ := os.ReadFile(filepath.Join(a.ReportDir, "journeys.yaml"))
	p, _ := os.ReadFile(filepath.Join(a.ReportDir, "tracking-plan.yaml"))
	rep, err := sc.Run(ctx, scanner.Job{Journeys: string(j), Plan: string(p), OutDir: t.TempDir(), AllowPrivate: true})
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
