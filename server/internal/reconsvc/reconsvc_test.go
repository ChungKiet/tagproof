package reconsvc_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/recon/demo"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

type notifier struct {
	mu     sync.Mutex
	events []*alert.Event
}

func (n *notifier) Send(_ context.Context, _ string, ev *alert.Event) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, ev)
	return nil
}

// demoFiles writes the generated demo shop (with its planted problems) and returns the file paths.
func demoFiles(t *testing.T, dir string, days int) (orders, ga4, meta string) {
	t.Helper()
	d := demo.Generate(7, days)
	write := func(name string, fn func(io.Writer) error) string {
		var b bytes.Buffer
		if err := fn(&b); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	return write("orders.csv", d.WriteOrdersCSV), write("ga4.jsonl", d.WriteGA4Export),
		write("meta.csv", func(w io.Writer) error { return demo.WriteHitsCSV(w, d.Meta) })
}

func TestRunnerReconcilesUploadsAndURLs(t *testing.T) {
	ctx := context.Background()
	st := testutil.OpenStore(t)
	data := t.TempDir()
	p := &store.Project{Name: "shop", Journeys: "j", Plan: "p", WebhookURL: "https://hooks.example.com/x"}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	orders, ga4, meta := demoFiles(t, src, 63)

	// Orders and GA4 uploaded; Meta from a URL (local test server, so private addresses are allowed).
	up := reconsvc.UploadDir(data, p.ID)
	os.MkdirAll(up, 0o755)
	for from, to := range map[string]string{orders: "orders.csv", ga4: "tracked-ga4.jsonl"} {
		b, _ := os.ReadFile(from)
		os.WriteFile(filepath.Join(up, to), b, 0o644)
	}
	metaBody, _ := os.ReadFile(meta)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sig") != "s3cret" {
			http.Error(w, "denied", 403)
			return
		}
		w.Write(metaBody)
	}))
	defer srv.Close()
	cfg := &store.ReconConfig{ProjectID: p.ID, WindowDays: 0, Sources: []store.ReconSource{
		{Role: "orders", File: "orders.csv"},
		{Role: "tracked", Name: "ga4", File: "tracked-ga4.jsonl"},
		{Role: "tracked", Name: "meta", URL: srv.URL + "/meta.csv?sig=s3cret"},
	}}
	if err := st.SaveReconConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	n := &notifier{}
	r := &reconsvc.Runner{Store: st, DataDir: data, PublicURL: "https://tp.example.com",
		Fetcher: &reconsvc.Fetcher{AllowPrivate: true}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	run1, _, _ := st.EnqueueRecon(ctx, p.ID, "manual")
	if ok, err := r.RunNext(ctx); !ok || err != nil {
		t.Fatalf("run: %v %v", ok, err)
	}
	testutil.Deliver(t, st, n)
	got, _ := st.GetReconRun(ctx, run1.ID)
	if got.Status != store.ReconDone || got.Orders == 0 || len(got.Summary.Destinations) != 2 {
		t.Fatalf("run 1: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(got.ReportDir, "report.html")); err != nil {
		t.Fatal("no report.html")
	}
	issues, _ := st.ReconIssues(ctx, run1.ID)
	kinds := map[string]int{}
	fps := map[string]bool{}
	for _, i := range issues {
		kinds[i.Kind]++
		if fps[i.Fingerprint] {
			t.Fatalf("two problems share fingerprint %q", i.Fingerprint)
		}
		fps[i.Fingerprint] = true
	}
	if !fps["finding|meta|segment_low_match|browser=Safari"] {
		t.Fatalf("segment findings need their segment in the fingerprint: %v", fps)
	}
	if kinds["finding"] == 0 || kinds["incident"] == 0 {
		t.Fatalf("expected findings and incidents from the planted problems: %v", kinds)
	}
	// The demo's incidents are weeks before the end of the data: the first run alerts nothing.
	if len(n.events) != 0 {
		t.Fatalf("first run alerted: %s", n.events[0].Text)
	}

	// Same data again: nothing new, no alert.
	st.EnqueueRecon(ctx, p.ID, "schedule")
	r.RunNext(ctx)
	testutil.Deliver(t, st, n)
	if len(n.events) != 0 {
		t.Fatalf("unchanged data alerted: %s", n.events[0].Text)
	}

	// A broken URL fails the run, alerts once, and says which source without its signature.
	cfg.Sources[2].URL = srv.URL + "/meta.csv?sig=wrong"
	st.SaveReconConfig(ctx, cfg)
	for range 2 {
		st.EnqueueRecon(ctx, p.ID, "schedule")
		r.RunNext(ctx)
		testutil.Deliver(t, st, n)
	}
	runs, _ := st.ListReconRuns(ctx, p.ID, 1)
	if runs[0].Status != store.ReconError || !strings.Contains(runs[0].Message, "meta purchases") || strings.Contains(runs[0].Message, "wrong") {
		t.Fatalf("failed run: %+v", runs[0])
	}
	if len(n.events) != 1 || n.events[0].Kind != "recon_error" {
		t.Fatalf("error alerts: %d", len(n.events))
	}
}

func TestDecideAlertsOnlyNewRecentProblems(t *testing.T) {
	sum := store.ReconSummary{LastDay: "2026-12-20"}
	old := store.ReconIssue{Fingerprint: "incident|purchase|drop|2026-11-02", Kind: "incident", Severity: "serious", Text: "old", Start: "2026-11-02", End: "2026-11-04"}
	recent := store.ReconIssue{Fingerprint: "incident|purchase|drop|2026-12-18", Kind: "incident", Severity: "serious", Text: "purchase drop", Start: "2026-12-18", End: "2026-12-20"}
	finding := store.ReconIssue{Fingerprint: "finding|meta|segment", Kind: "finding", Severity: "serious", Text: "Meta misses Safari"}
	minor := store.ReconIssue{Fingerprint: "finding|ga4|orphans", Kind: "finding", Severity: "warning", Text: "test orders"}

	if ev := reconsvc.Decide("shop", 1, "", sum, []store.ReconIssue{old, finding, minor}, nil, false); ev != nil {
		t.Fatalf("first run with old history only: %s", ev.Text)
	}
	ev := reconsvc.Decide("shop", 1, "https://tp/x", sum, []store.ReconIssue{old, recent, finding}, nil, false)
	if ev == nil || ev.Kind != "recon_new" || !strings.Contains(ev.Text, "purchase drop") || strings.Contains(ev.Text, "Meta misses") {
		t.Fatalf("recent incident on first run: %+v", ev)
	}
	ev = reconsvc.Decide("shop", 2, "", sum, []store.ReconIssue{recent, finding, minor}, []store.ReconIssue{recent}, true)
	if ev == nil || !strings.Contains(ev.Text, "Meta misses") || strings.Contains(ev.Text, "test orders") || strings.Contains(ev.Text, "purchase drop") {
		t.Fatalf("new serious finding: %+v", ev)
	}
	if ev := reconsvc.Decide("shop", 3, "", sum, []store.ReconIssue{recent, finding}, []store.ReconIssue{recent, finding}, true); ev != nil {
		t.Fatalf("nothing new: %s", ev.Text)
	}
	worse := finding
	worse.Severity, worse.Text = "critical", "Meta misses more Safari"
	if ev := reconsvc.Decide("shop", 4, "", sum, []store.ReconIssue{worse}, []store.ReconIssue{finding}, true); ev == nil || !strings.Contains(ev.Text, "more Safari") {
		t.Fatalf("a problem that got worse must alert: %+v", ev)
	}
}

func TestFetcherRefusesInternalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "a,b\n") }))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "x.csv")
	f := &reconsvc.Fetcher{}
	if err := f.Fetch(context.Background(), srv.URL+"/x.csv", dst); err == nil || !strings.Contains(err.Error(), "internal address") {
		t.Fatalf("loopback must be refused: %v", err)
	}
	if err := f.Fetch(context.Background(), "file:///etc/passwd", dst); err == nil {
		t.Fatal("non-http URL must be refused")
	}
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "192.168.0.1", "169.254.169.254", "100.64.0.1", "::1", "fd00::1", "0.0.0.0", "0.1.2.3", "172.31.255.255", "192.0.0.192", "198.18.0.1", "224.0.0.1", "240.0.0.1", "255.255.255.255", "168.63.129.16",
		"::", "fe80::1", "::ffff:10.0.0.1", "64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1"} {
		if !reconsvc.Internal(net.ParseIP(ip)) {
			t.Errorf("%s should count as internal", ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "168.63.129.17", "172.32.0.1", "100.128.0.1", "2606:4700:4700::1111"} {
		if reconsvc.Internal(net.ParseIP(ip)) {
			t.Errorf("public address %s refused", ip)
		}
	}
	// A public name that forwards to an internal address: the second connection is checked too.
	client := reconsvc.SafeClient(false, time.Second)
	if err := client.CheckRedirect(&http.Request{URL: &url.URL{Scheme: "file", Path: "/etc/passwd"}}, nil); err == nil {
		t.Error("redirect to a file followed")
	}
	if err := (&reconsvc.Fetcher{AllowPrivate: true}).Fetch(context.Background(), srv.URL+"/x.csv", dst); err != nil {
		t.Fatalf("allowed private: %v", err)
	}
}

func TestRedact(t *testing.T) {
	got := reconsvc.Redact("https://user:pw@storage.example.com/exports/orders.csv?X-Goog-Signature=abc&X-Goog-Expires=600")
	if strings.Contains(got, "pw") || strings.Contains(got, "abc") || !strings.Contains(got, "storage.example.com/exports/orders.csv") {
		t.Fatalf("redact: %s", got)
	}
}
