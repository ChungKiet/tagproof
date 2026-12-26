package worker_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

func setup(t *testing.T, results ...*report.Report) (*store.Store, *store.Project, *testutil.Scanner, *testutil.Notifier, *worker.Worker) {
	t.Helper()
	st := testutil.OpenStore(t)
	p := &store.Project{Name: "shop", Journeys: "journeys: []", Plan: "name: x", BaseURL: "https://staging.example.com", WebhookURL: "https://hooks.example.com/x"}
	if err := st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	sc := &testutil.Scanner{Results: results}
	n := &testutil.Notifier{}
	w := &worker.Worker{Name: "w1", Store: st, Scanner: sc, Notifier: n, DataDir: t.TempDir(), PublicURL: "https://tp.example.com",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return st, p, sc, n, w
}

func runScan(t *testing.T, st *store.Store, p *store.Project, w *worker.Worker) *store.Scan {
	t.Helper()
	ctx := context.Background()
	sc, _, err := st.Enqueue(ctx, p.ID, "api", "")
	if err != nil {
		t.Fatal(err)
	}
	if worked, err := w.RunNext(ctx); !worked || err != nil {
		t.Fatalf("RunNext: %v %v", worked, err)
	}
	got, _ := st.GetScan(ctx, sc.ID)
	return got
}

func TestAlertsOnChangeOnly(t *testing.T) {
	a, b, c := testutil.Issue("a", "missing_event", "error"), testutil.Issue("b", "pii_leak", "error"), testutil.Issue("c", "unplanned_event", "warning")
	st, p, sc, n, w := setup(t,
		testutil.Report(a, c),    // 1: first scan with an error -> alert
		testutil.Report(a, c),    // 2: same errors -> silent
		testutil.Report(a, b, c), // 3: new error b -> alert
		testutil.Report(c),       // 4: only a warning left -> passed, recovered
		testutil.Report(c),       // 5: still passing -> silent
	)
	for i := 0; i < 5; i++ {
		runScan(t, st, p, w)
	}
	if got, want := n.Kinds(), []string{"new_errors", "new_errors", "recovered"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("alerts = %v, want %v", got, want)
	}
	third := n.Events[1]
	if len(third.New) != 1 || third.New[0].Fingerprint != "b" || third.Errors != 2 {
		t.Fatalf("third scan alert: %+v", third)
	}
	if n.Events[2].ReportURL == "" || len(n.Events[2].Resolved) != 2 {
		t.Fatalf("recovered alert: %+v", n.Events[2])
	}
	// The project's settings reach the scanner.
	if job := sc.Jobs[0]; job.BaseURL != "https://staging.example.com" || job.Journeys != "journeys: []" {
		t.Fatalf("job: %+v", job)
	}
}

func TestAlertNamesTheChangesBeforeTheScan(t *testing.T) {
	st, p, _, n, w := setup(t, testutil.Report(testutil.Issue("a", "missing_event", "error")))
	ctx := context.Background()
	// The scan already waiting is the first one after both changes.
	for _, x := range [][2]string{{"schedule", ""}, {"deploy", "GTM-A version 42"}, {"deploy", "GTM-A version 42"}, {"deploy", "theme B"}} {
		if _, _, err := st.Enqueue(ctx, p.ID, x[0], x[1]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	if len(n.Events) != 1 || n.Events[0].After != "GTM-A version 42, theme B" || !strings.Contains(n.Events[0].Text, "\nFirst scan after: GTM-A version 42, theme B\n") {
		t.Fatalf("%+v", n.Events)
	}
}

func TestScanErrorIsStoredAndAlertedOnce(t *testing.T) {
	st, p, sc, n, w := setup(t, testutil.Report())
	sc.Errs = []error{&scanner.ConfigError{Msg: "plan: events[0].event is required"}, &scanner.ConfigError{Msg: "same"}, nil}
	first := runScan(t, st, p, w)
	if first.Status != store.StatusError || first.Message == "" {
		t.Fatalf("scan: %+v", first)
	}
	runScan(t, st, p, w) // second failure in a row: no new alert
	// The scan after that works again: one "recovered" alert.
	ok := runScan(t, st, p, w)
	if ok.Status != store.StatusPassed {
		t.Fatalf("third scan: %+v", ok)
	}
	if got, want := n.Kinds(), []string{"scan_error", "recovered"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("alerts = %v, want %v", got, want)
	}
	// The report files land in the scan's own folder.
	if _, err := os.Stat(filepath.Join(worker.ReportDir(w.DataDir, ok.ID), "report.json")); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyQueue(t *testing.T) {
	_, _, _, _, w := setup(t, testutil.Report())
	if worked, err := w.RunNext(context.Background()); worked || err != nil {
		t.Fatalf("empty queue: %v %v", worked, err)
	}
}

// The permission to place an order reaches the scanner for the scan that has it, and for no other.
func TestOrderPermissionReachesTheScanner(t *testing.T) {
	st, p, sc, _, w := setup(t, testutil.Report(), testutil.Report())
	if _, _, err := st.EnqueueOrder(context.Background(), p.ID, "manual", "", "first-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.RunNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	runScan(t, st, p, w)
	if len(sc.Jobs) != 2 || !sc.Jobs[0].AllowOrders || sc.Jobs[1].AllowOrders {
		t.Fatalf("%+v", sc.Jobs)
	}
}

// A scan that broke off after the permission may have ordered: that is said, and nothing is tried again by itself.
func TestBrokenOrderScanSaysSo(t *testing.T) {
	st, p, sc, _, w := setup(t)
	sc.Errs = []error{errors.New("scan timed out after 15m0s")}
	ctx := context.Background()
	x, _, err := st.EnqueueOrder(ctx, p.ID, "manual", "", "first-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetScan(ctx, x.ID); got.Status != store.StatusError || !strings.Contains(got.Message, "may have been placed already") {
		t.Fatalf("%+v", got)
	}
	if worked, _ := w.RunNext(ctx); worked {
		t.Fatal("tried again by itself")
	}
}
