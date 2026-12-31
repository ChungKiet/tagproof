package auditsvc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func setup(t *testing.T) (*Runner, *testutil.Auditor) {
	aud := &testutil.Auditor{}
	return &Runner{Store: testutil.OpenStore(t), Auditor: aud, DataDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, aud
}

func TestRun(t *testing.T) {
	ctx := context.Background()
	r, aud := setup(t)
	r.AllowPrivate = true
	_ = r.Store.SetSetting(ctx, BrandName, "My Agency")
	_ = r.Store.SetSetting(ctx, BrandLogo, "logo.png")
	_ = os.MkdirAll(BrandDir(r.DataDir, store.FirstWorkspace), 0o755)
	_ = os.WriteFile(filepath.Join(BrandDir(r.DataDir, store.FirstWorkspace), "logo.png"), []byte("x"), 0o644)
	own, _, _ := r.Store.EnqueueAudit(ctx, "https://mine.example/")
	pub, _ := r.Store.EnqueuePublicAudit(ctx, "https://visitor.example/", "", 9, "", 0)
	aud.During = func() {
		if a, _ := r.Store.GetAudit(ctx, own.ID); a.Progress != 50 || a.Stage != "Checked 3 pages" {
			t.Errorf("progress not visible while running: %+v", a)
		}
	}
	if ok, err := r.RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	a, _ := r.Store.GetAudit(ctx, own.ID)
	if !a.Done() || a.Errors != 1 || a.Warnings != 1 || len(a.Areas) != 2 {
		t.Fatalf("%+v", a)
	}
	job := aud.Jobs[0]
	if job.NoScreenshots || !job.AllowPrivate || job.BrandName != "My Agency" || filepath.Base(job.BrandLogo) != "logo.png" {
		t.Fatalf("job: %+v", job)
	}

	// Visitors never reach private networks, and see no server details when something breaks.
	aud.During, aud.Err = nil, errors.New(`spawn C:\secret\node failed`)
	_, _ = r.RunNext(ctx)
	if !aud.Jobs[1].NoScreenshots {
		t.Fatal("public audits must omit screenshots")
	}
	if aud.Jobs[1].AllowPrivate {
		t.Fatal("a visitor's audit may not reach private addresses")
	}
	a, _ = r.Store.GetAudit(ctx, pub.ID)
	if a.Status != "error" || strings.Contains(a.Message, "secret") {
		t.Fatalf("%+v", a)
	}
	aud.Err = &scanner.ConfigError{Msg: "nope.example does not exist"}
	pub2, _ := r.Store.EnqueuePublicAudit(ctx, "https://nope.example/", "", 9, "", 0)
	_, _ = r.RunNext(ctx)
	if a, _ = r.Store.GetAudit(ctx, pub2.ID); a.Message != "nope.example does not exist" {
		t.Fatalf("site errors are for the visitor: %+v", a)
	}
	if ok, _ := r.RunNext(ctx); ok {
		t.Fatal("queue should be empty")
	}
}

func TestFreeAuditCleanup(t *testing.T) {
	ctx := context.Background()
	r, aud := setup(t)
	now := time.Now()
	a, err := r.Store.EnqueueFreeAudit(ctx, "https://shop.example", "", 10, "a", 0, "visitor", now)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := r.RunNext(ctx); !ok || err != nil {
		t.Fatal(err)
	}
	if !aud.Jobs[0].SameOrigin || !aud.Jobs[0].NoScreenshots || aud.Jobs[0].AllowPrivate {
		t.Fatal("visitor audit policy missing")
	}
	if err := r.Prune(ctx, now.Add(23*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(r.DataDir, a.ID)); err != nil {
		t.Fatal(err)
	}
	if err := r.Prune(ctx, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(r.DataDir, a.ID)); !os.IsNotExist(err) {
		t.Fatal("expired files")
	}
	if _, err := r.Store.GetAudit(ctx, a.ID); err == nil {
		t.Fatal("expired row")
	}
}

func TestPrune(t *testing.T) {
	ctx := context.Background()
	r, _ := setup(t)
	own, _, _ := r.Store.EnqueueAudit(ctx, "https://mine.example/")
	pub, _ := r.Store.EnqueuePublicAudit(ctx, "https://visitor.example/", "", 9, "", 0)
	for range 2 {
		_, _ = r.RunNext(ctx)
	}
	if err := r.Prune(ctx, time.Now().Add(29*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(r.DataDir, pub.ID)); err != nil {
		t.Fatal("deleted too early")
	}
	if err := r.Prune(ctx, time.Now().Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir(r.DataDir, pub.ID)); !os.IsNotExist(err) {
		t.Fatal("old public audit kept its files")
	}
	if _, err := r.Store.GetAudit(ctx, pub.ID); err == nil {
		t.Fatal("old public audit still listed")
	}
	if _, err := r.Store.GetAudit(ctx, own.ID); err != nil {
		t.Fatal("the owner's audits are kept")
	}
}

// The report of a client carries the name and the logo of that client's workspace, never those of the first one.
func TestBrandOfTheWorkspace(t *testing.T) {
	ctx := context.Background()
	r, aud := setup(t)
	r.AllowPrivate = true
	ws, err := r.Store.CreateWorkspace(ctx, "Second")
	if err != nil {
		t.Fatal(err)
	}
	first, second := store.In(ctx, store.FirstWorkspace), store.In(ctx, ws.ID)
	_ = r.Store.SetSetting(first, BrandName, "First Agency")
	_ = r.Store.SetSetting(first, BrandLogo, "logo.png")
	_ = os.MkdirAll(BrandDir(r.DataDir, store.FirstWorkspace), 0o755)
	_ = os.WriteFile(filepath.Join(BrandDir(r.DataDir, store.FirstWorkspace), "logo.png"), []byte("x"), 0o644)
	for i, name := range []string{"", "Second Agency"} {
		if name != "" {
			_ = r.Store.SetSetting(second, BrandName, name)
		}
		if _, _, err := r.Store.EnqueueOwnAudit(second, "https://second.example/", "", false); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.RunNext(ctx); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if job := aud.Jobs[i]; job.BrandName != name || job.BrandLogo != "" {
			t.Errorf("brand %q, logo %q instead of %q and none", job.BrandName, job.BrandLogo, name)
		}
	}
}
