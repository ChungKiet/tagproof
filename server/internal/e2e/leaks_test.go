package e2e

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

const seededPlan = `
name: seeded
consent: { required: false }
events:
  - { id: ga4.page_view, destination: ga4, event: page_view }
  - { id: ga4.lead, destination: ga4, event: generate_lead }
`

const seededJourneys = `
base_url: http://127.0.0.1
settle_ms: 150
late_events_ms: 300
vendor_scripts: stub
screenshots: true
journeys:
  - name: contact
    steps:
      - goto: /?token=seedurl4f9a1b7c2d8e3f60
        expect: [ga4.page_view]
      - goto: /contact?email=seed.anna%40leak-example.com
      - fill: { selector: '#who', value: 'Seedanna Typedname' }
      - fill: { selector: '#mail', value: 'seed.anna@leak-example.com' }
      - fill: { selector: '#pw', value: 'SeedPass!word9' }
      - click: '#send'
        expect: [ga4.lead]
`

// The service with the real CLI, on a shop full of made-up personal data and keys (test/fixtures/seeded.mjs): nothing of it
// is left in the files, the log, the findings it stores, or the message to a webhook.
func TestSeededDataStaysInside(t *testing.T) {
	if os.Getenv("TAGPROOF_E2E") == "" {
		t.Skip("set TAGPROOF_E2E=1 to run (needs npm run build and Playwright browsers)")
	}
	fixture := filepath.Join(repo, "test", "fixtures", "seeded.mjs")
	port := freePort(t)
	cmd := exec.Command("node", fixture, "--port", strconv.Itoa(port))
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || !strings.Contains(line, "seeds") {
		t.Fatal(line, err)
	}
	shop := fmt.Sprintf("http://127.0.0.1:%d", port)

	var sent, log bytes.Buffer
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(&sent, r.Body) }))
	t.Cleanup(hook.Close)

	ctx, dir := context.Background(), t.TempDir()
	sc := &scanner.CLI{Script: filepath.Join(repo, "dist", "cli.js"), Timeout: 5 * time.Minute}
	st, lg := testutil.OpenStore(t), slog.New(slog.NewTextHandler(&log, nil))
	p := &store.Project{Name: "seeded", Journeys: seededJourneys, Plan: seededPlan, BaseURL: shop, WebhookURL: hook.URL}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	w := &worker.Worker{Name: "e2e", Store: st, Scanner: sc, AllowPrivate: true, DataDir: dir, Log: lg}
	scan, _, _ := st.Enqueue(ctx, p.ID, "api", "")
	if _, err := w.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	testutil.Deliver(t, st, alert.Sender{})
	if scan, _ = st.GetScan(ctx, scan.ID); scan.Status != store.StatusFailed {
		t.Fatalf("%+v", scan)
	}
	if !strings.Contains(sent.String(), "personal data") {
		t.Fatalf("the leak is not reported any more: %s", sent.String())
	}
	a, _, _ := st.EnqueueOwnAudit(ctx, shop+"/?token=seedurl4f9a1b7c2d8e3f60", "", false)
	r := &auditsvc.Runner{Store: st, Auditor: sc, DataDir: dir, AllowPrivate: true, Log: lg}
	if _, err := r.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	if a, _ = st.GetAudit(ctx, a.ID); !a.Done() {
		t.Fatalf("%+v", a)
	}
	findings, _ := st.Findings(ctx, scan.ID)
	for name, text := range map[string]string{"webhook.txt": sent.String(), "server-log.txt": log.String(), "findings.txt": fmt.Sprintf("%+v", findings), "messages.txt": scan.Message + a.Message} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found, err := exec.Command("node", fixture, "--find", dir).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(found))
	}
	for _, line := range strings.Split(strings.TrimSpace(string(found)), "\n") {
		// The journeys are what a person set up: they type these values, and are not handed on.
		if line != "" && !strings.HasPrefix(line, "journeys.yaml: ") {
			t.Errorf("left in %s", line)
		}
	}
	if !strings.Contains(string(found), "journeys.yaml: ") {
		t.Error("the search finds nothing, not even in the journeys")
	}
}
