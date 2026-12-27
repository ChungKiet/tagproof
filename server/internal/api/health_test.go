package api_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func TestServerPage(t *testing.T) {
	e := newEnv(t)
	_, page := e.page("/server")
	mustContain(t, page, "Does its work", "Nothing. Every run in this time came to a result", "0 runs in 7 days")
	id, _ := projectWith(t, e, "")
	e.sc.Results = []*report.Report{testutil.Report(testutil.Issue("a", "missing_event", "error"))}
	e.sc.Errs = []error{nil, errors.New("tagproof CLI failed: exit status 134")}
	for range 2 {
		e.do("POST", "/api/projects/"+id+"/scans", "", true)
		if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	_, page = e.page("/server?days=1")
	mustContain(t, page, "needs you", "1 scan ended without a result: the scanner or its browser broke off.", `href="/scans/2"`, "1 scanner broke off", "slowest of 1",
		"<dt>Tracking problems</dt><dd>1</dd>", "2 runs in 24 hours", `href="?days=1" class="on"`)
	_, page = e.page("/")
	mustContain(t, page, "This server needs you.", `href="/server"`)
	resp, out := e.do("GET", "/api/health?days=30", "", true)
	if resp.StatusCode != 200 || out["ok"] != false || out["sites"].(map[string]any)["failed"] != 1.0 {
		t.Fatal(e.raw)
	}
	scans := out["runs"].([]any)[0].(map[string]any)
	if scans["kind"] != "scan" || scans["done"] != 1.0 || scans["failed"] != 1.0 || scans["ends"].(map[string]any)["crashed"] != 1.0 {
		t.Fatal(scans)
	}
	if strings.Contains(e.raw, "Demo shop") {
		t.Fatal("the numbers name a project")
	}
	if resp, _ := e.do("GET", "/api/health", "", false); resp.StatusCode != 401 {
		t.Fatal(resp.StatusCode)
	}

	// A site with errors alone is no reason to worry about the server.
	e = newEnv(t)
	projectWith(t, e, "")
	e.do("POST", "/api/projects/1/scans", "", true)
	if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, out := e.do("GET", "/api/health", "", true); out["ok"] != true || len(out["advice"].([]any)) != 0 {
		t.Fatal(e.raw)
	}
	if _, page = e.page("/"); strings.Contains(page, "This server needs you") {
		t.Fatal("a wrong alarm")
	}
	if runs, _ := e.st.Runs(t.Context(), time.Time{}); len(runs) != 1 || runs[0].End != store.EndDone {
		t.Fatal(runs)
	}
}

// A scan that has to wait says how many come first and about how long that takes.
func TestBusyServerSaysHowLong(t *testing.T) {
	e := newEnv(t)
	for i := range 4 {
		p := &store.Project{Name: string(rune('A' + i)), Journeys: "base_url: http://x\njourneys: []", Plan: "name: x"}
		if err := e.st.CreateProject(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.st.Enqueue(t.Context(), p.ID, "manual", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, page := e.page("/scans/1"); strings.Contains(page, "server is busy") {
		t.Fatal("the first one is told to wait")
	}
	_, page := e.page("/scans/4") // nobody knows yet how long one takes: two minutes
	mustContain(t, page, "The server is busy.", "At most 3 scans come before this one, about 6 minutes")
	if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	_, page = e.page("/scans/3")
	mustContain(t, page, "At most 1 scan comes before this one, about 1 minute.")
	for range 3 {
		if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	if _, page := e.page("/scans/4"); strings.Contains(page, "server is busy") {
		t.Fatal("it still waits when it is done")
	}
}
