package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// The real program, started on what a killed one left behind: a scan whose result is stored but was not told, a
// reconciliation the same, and a message that was on its way.
func TestARestartSendsWhatWasLeft(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	got := make(chan alert.Event, 10)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev alert.Event
		_ = json.NewDecoder(r.Body).Decode(&ev)
		got <- ev
	}))
	defer hook.Close()

	st, err := store.Open(filepath.Join(dir, "tagproof.db"))
	if err != nil {
		t.Fatal(err)
	}
	try := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p := &store.Project{Name: "shop", Journeys: "journeys: []", Plan: "name: x", WebhookURL: hook.URL}
	try(st.CreateProject(ctx, p))
	try(st.Tell(ctx, store.FromScan, 900, p.ID, "test", &alert.Event{Kind: "test", Text: "on its way"}, p.AlertTargets()))
	_, err = st.ClaimDelivery(ctx, time.Now().Add(time.Second))
	try(err)
	_, _, err = st.Enqueue(ctx, p.ID, "api", "")
	try(err)
	sc, err := st.Claim(ctx, "w")
	try(err)
	try(st.CompleteScan(ctx, sc.ID, testutil.Report(testutil.Issue("a", "missing_event", "error")), dir))
	_, _, err = st.EnqueueRecon(ctx, p.ID, "manual")
	try(err)
	run, err := st.ClaimRecon(ctx)
	try(err)
	try(st.FailRecon(ctx, run.ID, "orders: the file is empty", ""))
	_, err = st.BeginRun(ctx, store.RunScan, sc.ID, p.ID, time.Now())
	try(err)
	try(st.Close())

	bin := filepath.Join(dir, "server")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	kinds := map[string]int{}
	for start := range 2 { // the second start finds nothing left
		cmd := exec.Command(bin, "-addr", "127.0.0.1:0", "-data", dir, "-cli", "main.go")
		cmd.Stderr = os.Stderr
		try(cmd.Start())
		wait := time.After(20 * time.Second)
		if start == 1 {
			wait = time.After(4 * time.Second)
		}
		for waiting := true; waiting; {
			select {
			case ev := <-got:
				if kinds[ev.Kind]++; ev.DeliveryID == "" {
					t.Errorf("no id: %+v", ev)
				}
				if len(kinds) == 3 && start == 0 {
					wait = time.After(2 * time.Second) // more would come now
				}
			case <-wait:
				waiting = false
			}
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if len(kinds) != 3 || kinds["test"] != 1 || kinds["new_errors"] != 1 || kinds["recon_error"] != 1 {
			t.Fatalf("start %d, sent so far: %v", start+1, kinds)
		}
	}
	st, err = store.Open(filepath.Join(dir, "tagproof.db"))
	try(err)
	defer st.Close()
	if runs, err := st.Runs(ctx, time.Time{}); err != nil || len(runs) != 1 || runs[0].End != store.EndStopped {
		t.Fatalf("the run of the killed server: %+v %v", runs, err)
	}
}
