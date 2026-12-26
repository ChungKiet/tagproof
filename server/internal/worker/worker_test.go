package worker_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

// outbox gets the messages of the scans of runScan.
var outbox *testutil.Notifier

func setup(t *testing.T, results ...*report.Report) (*store.Store, *store.Project, *testutil.Scanner, *testutil.Notifier, *worker.Worker) {
	t.Helper()
	st := testutil.OpenStore(t)
	p := &store.Project{Name: "shop", Journeys: "journeys: []", Plan: "name: x", BaseURL: "https://staging.example.com", WebhookURL: "https://hooks.example.com/x"}
	if err := st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	sc := &testutil.Scanner{Results: results}
	n := &testutil.Notifier{}
	w := &worker.Worker{Name: "w1", Store: st, Scanner: sc, DataDir: t.TempDir(), PublicURL: "https://tp.example.com",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	outbox = n
	return st, p, sc, n, w
}

func runScan(t *testing.T, st *store.Store, p *store.Project, w *worker.Worker) *store.Scan {
	t.Helper()
	ctx := context.Background()
	sc, _, err := st.Enqueue(ctx, p.ID, "api", "")
	if err != nil {
		t.Fatal(err)
	}
	if worked, err := w.RunNext(ctx); !worked || err != nil && !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("RunNext: %v %v", worked, err)
	}
	testutil.Deliver(t, st, outbox)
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
	testutil.Deliver(t, st, n)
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

// running starts the next scan of the queue in the background and waits until its browsers are open.
func running(t *testing.T, sc *testutil.Scanner, w *worker.Worker) (ended chan error) {
	t.Helper()
	sc.Hold, w.StopCheck = true, 5*time.Millisecond
	open := make(chan struct{})
	sc.OnRun = func(string) { close(open) }
	ended = make(chan error, 1)
	go func() { _, err := w.RunNext(context.Background()); ended <- err }()
	select {
	case <-open:
	case <-time.After(10 * time.Second):
		t.Fatal("the scan did not start")
	}
	return ended
}

func stopped(t *testing.T, ended chan error) {
	t.Helper()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the browsers are still open")
	}
}

func TestCancelRunningScan(t *testing.T) {
	st, p, sc, n, w := setup(t, testutil.Report(testutil.Issue("a", "missing_event", "error")))
	ctx := context.Background()
	first := runScan(t, st, p, w)
	x, _, err := st.EnqueueOrder(ctx, p.ID, "manual", "", "first-key")
	if err != nil {
		t.Fatal(err)
	}
	ended := running(t, sc, w)
	if ok, err := st.CancelScan(ctx, x.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	stopped(t, ended)
	got, _ := st.GetScan(ctx, x.ID)
	if got.Status != store.StatusCancelled || got.FinishedAt == nil || !strings.Contains(got.Message, "may have been placed already") || got.ReportDir != "" {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(worker.ReportDir(w.DataDir, x.ID)); !os.IsNotExist(err) {
		t.Error("half a report was left behind")
	}
	if len(n.Events) != 1 { // of the first scan
		t.Fatalf("alerts: %v", n.Kinds())
	}
	if ok, _ := st.CancelScan(ctx, x.ID); ok {
		t.Error("cancelled twice")
	}
	if ok, _ := st.CancelScan(ctx, first.ID); ok {
		t.Error("a finished scan was cancelled")
	}
	// The next scan is compared with the last one that finished: the same error, so no alert.
	sc.Hold, sc.OnRun = false, nil
	if last := runScan(t, st, p, w); last.Status != store.StatusFailed || len(n.Events) != 1 {
		t.Fatalf("%+v %v", last, n.Kinds())
	}
}

func TestDeletedProjectStopsItsScan(t *testing.T) {
	st, p, sc, n, w := setup(t, testutil.Report())
	if _, _, err := st.Enqueue(context.Background(), p.ID, "api", ""); err != nil {
		t.Fatal(err)
	}
	ended := running(t, sc, w)
	if err := st.DeleteProject(context.Background(), p.ID, false); err != nil {
		t.Fatal(err)
	}
	stopped(t, ended)
	if len(n.Events) != 0 {
		t.Fatalf("alerts: %v", n.Kinds())
	}
}

// What a person reads over three weeks of an unsteady shop: each change once, and nothing in between.
func TestAlertsFollowIncidents(t *testing.T) {
	a, b := testutil.Issue("a", "missing_event", "error"), testutil.Issue("b", "pii_leak", "error")
	stop := testutil.Issue("s", "step_failed", "error")
	left := testutil.Issue("n", "requirement_not_checked", "warning")
	st, p, sc, n, w := setup(t, testutil.Report())
	incomplete := func(is ...report.Issue) *report.Report {
		r := testutil.Report(is...)
		r.Summary.Status = store.StatusIncomplete
		return r
	}
	for _, c := range []struct {
		name string
		rep  *report.Report
		err  error
		kind string // of the message, "" for none
		says string
	}{
		{"a breaks", testutil.Report(a), nil, "new_errors", "1 new tracking error in scan #1 (1 open in total)"},
		{"a step before it breaks and hides it", incomplete(stop), nil, "incomplete", "could not be checked to the end"},
		{"the step works, a is still there", testutil.Report(a), nil, "recovered", "1 error fixed in scan #3, 1 still open"},
		{"no result", nil, errors.New("timed out"), "scan_error", "timed out"},
		{"no result again", nil, errors.New("timed out"), "", ""},
		{"b breaks as well", testutil.Report(a, b), nil, "new_errors", "1 new tracking error in scan #6 (2 open in total)"},
		{"b is repaired", testutil.Report(a), nil, "recovered", "1 error fixed in scan #7, 1 still open"},
		{"a is repaired", testutil.Report(), nil, "recovered", "pass again in scan #8 (1 error fixed)"},
		{"a is back", testutil.Report(a), nil, "new_errors", "[came back, it was gone in scan #8]"},
		{"away", testutil.Report(), nil, "", ""},
		{"back", testutil.Report(a), nil, "", ""},
		{"clean 1", testutil.Report(), nil, "", ""},
		{"clean 2", testutil.Report(), nil, "", ""},
		{"clean 3", testutil.Report(), nil, "recovered", "pass again in scan #14 (1 error fixed)"},
		{"the order is left out", incomplete(left), nil, "incomplete", "could not be checked"},
		{"the order was tested", testutil.Report(), nil, "", ""},
		{"left out again, as planned", incomplete(left), nil, "", ""},
	} {
		sc.Errs = []error{c.err}
		if c.rep != nil {
			sc.Results = []*report.Report{c.rep}
		}
		before := len(n.Events)
		runScan(t, st, p, w)
		var kind, text string
		if len(n.Events) > before {
			kind, text = n.Events[before].Kind, n.Events[before].Text
		}
		if kind != c.kind || !strings.Contains(text, c.says) || len(n.Events) > before+1 {
			t.Errorf("%s: %s %q, want %s %q", c.name, kind, text, c.kind, c.says)
		}
	}
}

// How a scan ended for the server is one thing, what it found is another.
func TestRunLogTellsServerFromSite(t *testing.T) {
	st, p, sc, _, w := setup(t, testutil.Report(testutil.Issue("a", "missing_event", "error")))
	sc.Errs = []error{nil, &scanner.TimeoutError{What: "scan", After: time.Minute}, &scanner.ConfigError{Msg: "plan"}, errors.New("tagproof CLI failed: exit status 1: out of memory")}
	for range 4 {
		runScan(t, st, p, w)
	}
	runs, err := st.Runs(t.Context(), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var ends []string
	for _, r := range runs {
		ends = append(ends, r.End)
	}
	if want := []string{store.EndDone, store.EndTimeout, store.EndConfig, store.EndCrashed}; !reflect.DeepEqual(ends, want) {
		t.Fatalf("%v, want %v", ends, want)
	}
	if got, _ := st.Outcomes(t.Context(), time.Now().Add(-time.Hour)); !reflect.DeepEqual(got, map[string]int{store.StatusFailed: 1}) {
		t.Fatalf("only a scan with a result says something about the site: %v", got)
	}
}

// A result that cannot be stored does not leave a scan that runs for ever.
func TestResultThatCannotBeStored(t *testing.T) {
	_, p, _, _, w := setup(t, testutil.Report(testutil.Issue("a", "missing_event", "error")))
	file := filepath.Join(t.TempDir(), "broken.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TRIGGER broken BEFORE INSERT ON issues BEGIN SELECT RAISE(FAIL, 'disk full'); END`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	w.Store = st
	got := runScan(t, st, p, w)
	if got.Status != store.StatusError || !strings.Contains(got.Message, "could not be stored") {
		t.Fatalf("%+v", got)
	}
	if runs, _ := st.Runs(t.Context(), time.Time{}); len(runs) != 1 || runs[0].End != store.EndInternal {
		t.Fatalf("%+v", runs)
	}
}
