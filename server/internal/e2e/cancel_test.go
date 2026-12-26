package e2e

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

// Cancelling a scan closes its real browsers: the site hears nothing from them any more, and the next scan can start.
func TestCancelClosesTheBrowsers(t *testing.T) {
	if os.Getenv("TAGPROOF_E2E") == "" {
		t.Skip("set TAGPROOF_E2E=1 (needs npm run build and Playwright browsers)")
	}
	var beats atomic.Int64
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/beat" {
			beats.Add(1)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<title>Shop</title><h1>Shop</h1><script>setInterval(() => fetch("/beat"), 100)</script>`)
	}))
	defer site.Close()

	st, ctx := testutil.OpenStore(t), context.Background()
	p := &store.Project{Name: "shop", Journeys: "base_url: " + site.URL + "\ndevices: [desktop-chrome]\njourneys:\n  - name: Long visit\n    steps:\n      - goto: /\n      - wait: 60000\n",
		Plan: "name: x\nevents:\n  - id: ga4.page_view\n    destination: ga4\n    event: page_view\n"}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	sc, _, err := st.Enqueue(ctx, p.ID, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	w := &worker.Worker{Name: "w", Store: st, DataDir: t.TempDir(), AllowPrivate: true, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Scanner: &scanner.CLI{Script: filepath.Join(repo, "dist", "cli.js"), Timeout: 3 * time.Minute}}
	ended := make(chan error, 1)
	go func() { _, err := w.RunNext(ctx); ended <- err }()
	for deadline := time.Now().Add(time.Minute); beats.Load() < 5; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			got, _ := st.GetScan(ctx, sc.ID)
			t.Fatalf("the visit did not start: %+v", got)
		}
	}
	if ok, err := st.CancelScan(ctx, sc.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the scan goes on after it was cancelled")
	}
	time.Sleep(500 * time.Millisecond) // what was on its way
	before := beats.Load()
	time.Sleep(3 * time.Second)
	if n := beats.Load() - before; n > 0 {
		t.Fatalf("a browser is still open: %d more requests in 3 seconds", n)
	}
	if got, _ := st.GetScan(ctx, sc.ID); got.Status != store.StatusCancelled {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(worker.ReportDir(w.DataDir, sc.ID)); !os.IsNotExist(err) {
		t.Errorf("files of the cancelled scan are still there: %v", err)
	}
}
