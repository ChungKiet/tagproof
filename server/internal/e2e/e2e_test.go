// End-to-end test: the real Go worker drives the real TagProof CLI (Node + Playwright) against the
// demo shop, first with broken tracking, then fixed. Needs `npm run build` and Playwright browsers.
//
//	TAGPROOF_E2E=1 go test ./internal/e2e/ -v
package e2e

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

var repo = filepath.Join("..", "..", "..")

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// startShop runs demo-shop/server.mjs and returns its base URL; the process is stopped at test end.
func startShop(t *testing.T, fixed bool) string {
	url, _ := shopAt(t, freePort(t), fixed)
	return url
}

// shopAt is startShop on a port of your choice, with a way to stop it before the test ends.
func shopAt(t *testing.T, port int, fixed bool) (url string, stop func()) {
	args := []string{filepath.Join(repo, "demo-shop", "server.mjs"), "--port", strconv.Itoa(port)}
	if fixed {
		args = append(args, "--fixed")
	}
	cmd := exec.Command("node", args...)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(stop)
	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "Demo shop") {
				close(ready)
				break
			}
		}
		_, _ = io.Copy(io.Discard, out)
	}()
	select {
	case <-ready:
	case <-time.After(15 * time.Second):
		t.Fatal("demo shop did not start")
	}
	return "http://127.0.0.1:" + strconv.Itoa(port), stop
}

func read(t *testing.T, rel string) string {
	b, err := os.ReadFile(filepath.Join(repo, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBrokenThenFixed(t *testing.T) {
	if os.Getenv("TAGPROOF_E2E") == "" {
		t.Skip("set TAGPROOF_E2E=1 to run (needs npm run build and Playwright browsers)")
	}
	cli := filepath.Join(repo, "dist", "cli.js")
	if _, err := os.Stat(cli); err != nil {
		t.Fatalf("build the CLI first: %v", err)
	}
	ctx := context.Background()
	sc := &scanner.CLI{Script: cli, Timeout: 5 * time.Minute}

	var cfg *scanner.ConfigError
	if err := sc.Validate(ctx, "journeys: nope", "name: x"); !errors.As(err, &cfg) {
		t.Fatalf("invalid config should be a ConfigError, got %v", err)
	}
	journeys, plan := read(t, "examples/demo-shop/journeys.yaml"), read(t, "examples/demo-shop/tracking-plan.yaml")
	if err := sc.Validate(ctx, journeys, plan); err != nil {
		t.Fatalf("example config rejected: %v", err)
	}

	st := testutil.OpenStore(t)
	n := &testutil.Notifier{}
	w := &worker.Worker{Name: "e2e", Store: st, Scanner: sc, AllowPrivate: true, DataDir: t.TempDir(),
		Log: slog.New(slog.NewTextHandler(os.Stderr, nil))}
	port := freePort(t)
	shop, stop := shopAt(t, port, false)
	p := &store.Project{Name: "demo", Journeys: journeys, Plan: plan, BaseURL: shop, WebhookURL: "https://hooks.example.com/x"}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	scanOnce := func() *store.Scan {
		s, _, _ := st.Enqueue(ctx, p.ID, "api", "")
		if worked, err := w.RunNext(ctx); !worked || err != nil {
			t.Fatalf("worker: %v %v", worked, err)
		}
		testutil.Deliver(t, st, n)
		got, _ := st.GetScan(ctx, s.ID)
		return got
	}

	broken := scanOnce()
	t.Logf("broken shop: %s, %d errors, %d warnings, %d hits", broken.Status, broken.Errors, broken.Warnings, broken.Hits)
	if broken.Status != store.StatusFailed || broken.Errors < 20 {
		t.Fatalf("broken shop should fail with many errors: %+v", broken)
	}
	runs, err := st.Runs(ctx, time.Time{})
	if err != nil || len(runs) != 1 || runs[0].End != store.EndDone || runs[0].CPU < time.Second || runs[0].Memory < 100<<20 {
		t.Errorf("what the scan took: %+v %v", runs, err)
	} else {
		t.Logf("the scan took %s of processor time and up to %d MB", runs[0].CPU, runs[0].Memory>>20)
	}
	for _, f := range []string{"report.html", "report.json", "report.md", "junit.xml", "scan.log"} {
		if _, err := os.Stat(filepath.Join(broken.ReportDir, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	fs, _ := st.Findings(ctx, broken.ID)
	rules := map[string]bool{}
	for _, f := range fs {
		rules[f.Rule] = true
		if f.Fingerprint == "" {
			t.Fatalf("finding without fingerprint: %+v", f)
		}
	}
	for _, r := range []string{"consent_violation", "missing_event", "duplicate_event", "duplicate_transaction", "value_mismatch", "wrong_type", "pii_leak", "cross_tool_mismatch", "missing_event_id"} {
		if !rules[r] {
			t.Errorf("rule %s not reported", r)
		}
	}

	// Same broken site again: nothing new, no second alert.
	again := scanOnce()
	if again.Errors != broken.Errors {
		t.Fatalf("rescan of the same site changed: %d -> %d errors (fingerprints unstable?)", broken.Errors, again.Errors)
	}

	// "Deploy" the fix, on the same address.
	stop()
	shopAt(t, port, true)
	fixed := scanOnce()
	if fixed.Status != store.StatusPassed || fixed.Errors != 0 || fixed.Warnings != 0 {
		t.Fatalf("fixed shop should pass cleanly: %+v", fixed)
	}
	kinds := n.Kinds()
	if len(kinds) != 2 || kinds[0] != "new_errors" || kinds[1] != "recovered" {
		t.Fatalf("alerts = %v, want [new_errors recovered]", kinds)
	}
	if got := len(n.Events[1].Resolved); got != broken.Errors {
		t.Fatalf("recovered alert lists %d fixed errors, want %d", got, broken.Errors)
	}
}
