package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

const orderJourneys = "base_url: https://mine.example\njourneys:\n  - name: Order\n    places_order: true\n"

// keyed posts to the API with an Idempotency-Key.
func (e *env) keyed(path, body, key string) (*http.Response, string) {
	req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return e.send(req)
}

// orderKey is the confirmation a page carries.
func (e *env) orderKey(path string) string {
	e.t.Helper()
	_, page := e.page(path)
	m := regexp.MustCompile(`name="order_key" value="([0-9a-f]{40})"`).FindStringSubmatch(page)
	if m == nil {
		e.t.Fatal(path, "has no confirmation of its own")
	}
	return m[1]
}

// Only a request that says so places a test order: not a deploy, not a schedule, not a change of the steps.
func TestOrdersNeedPermission(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := &store.Project{Name: "Shop", Journeys: orderJourneys, Plan: "name: x\n"}
	if err := e.st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	// last takes the newest scan and empties the queue, so that the next request makes a scan of its own.
	last := func() *store.Scan {
		t.Helper()
		sc, err := e.st.LatestScan(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := e.st.Claim(ctx, "test"); errors.Is(err, store.ErrNotFound) {
				return sc
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		name, path, body, key string
		order                 bool
	}{
		{"deploy hook", "/hooks/deploy/" + p.DeployToken, `{"ref":"v1"}`, "", false},
		{"deploy hook that asks for it", "/hooks/deploy/" + p.DeployToken, `{"ref":"v1","allow_orders":true}`, "hook-key-1", false},
		{"API", "/api/projects/1/scans", `{}`, "", false},
		{"API that asks for it", "/api/projects/1/scans", `{"allow_orders":true}`, "api-key-01", true},
	} {
		if resp, out := e.keyed(c.path, c.body, c.key); resp.StatusCode >= 300 {
			t.Fatal(c.name, resp.StatusCode, out)
		}
		sc := last()
		if sc.AllowOrders != c.order {
			t.Errorf("%s: order allowed = %v", c.name, sc.AllowOrders)
		}
		if err := e.st.CompleteScan(ctx, sc.ID, testutil.Report(), ""); err != nil {
			t.Fatal(err)
		}
	}
	e.form("/projects/1/scan", url.Values{}, "same-origin")
	if last().AllowOrders {
		t.Error("the plain button placed an order")
	}
	// Pressed twice on one page: one scan, whether the first is waiting, running or finished.
	key := e.orderKey("/projects/1")
	press := func(key string) int64 {
		t.Helper()
		resp, body := e.form("/projects/1/scan", url.Values{"order": {"1"}, "order_key": {key}}, "same-origin")
		if resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode, body)
		}
		var id int64
		fmt.Sscanf(resp.Header.Get("Location"), "/scans/%d", &id)
		return id
	}
	first := press(key)
	if press(key) != first {
		t.Error("two orders while the first waits")
	}
	if sc, err := e.st.Claim(ctx, "w"); err != nil || sc.ID != first || !sc.AllowOrders {
		t.Fatal(sc, err)
	}
	if press(key) != first || press(e.orderKey("/scans/1")) != first {
		t.Error("two orders while the first runs")
	}
	if err := e.st.CompleteScan(ctx, first, testutil.Report(), ""); err != nil {
		t.Fatal(err)
	}
	if press(key) != first {
		t.Error("two orders for one confirmation")
	}
	next := press(e.orderKey("/projects/1")) // a new page is a new confirmation
	if next == first {
		t.Error("the project can never order again")
	}
	last()
	if err := e.st.CompleteScan(ctx, next, testutil.Report(), ""); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.form("/projects/1/scan", url.Values{"order": {"1"}}, "same-origin"); resp.StatusCode != 409 {
		t.Error("an order without a key:", resp.StatusCode)
	}
	if resp, out := e.keyed("/api/projects/1/scans", `{"allow_orders":true}`, ""); resp.StatusCode != 400 {
		t.Error("an API order without a key:", resp.StatusCode, out)
	}
	// A schedule that joins the waiting scan does not take the permission away, and does not add one of its own.
	if _, _, err := e.st.Enqueue(ctx, p.ID, "schedule", ""); err != nil {
		t.Fatal(err)
	}
	if last().AllowOrders {
		t.Error("the schedule placed an order")
	}
	_, page := e.page("/projects/1")
	mustContain(t, page, `name="order" value="1"`)

	// The permission was for the steps of that moment.
	if _, _, err := e.st.EnqueueOrder(ctx, p.ID, "manual", "", "store-key-1"); err != nil {
		t.Fatal(err)
	}
	p.Journeys += "  - name: Another\n"
	if err := e.st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if last().AllowOrders {
		t.Error("the permission survived new steps")
	}
}

// What was not checked is said on the pages, and is not a pass.
func TestRequirementNotCheckedInTheUI(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	is := testutil.Issue("n", "requirement_not_checked", "warning")
	is.Journey, is.Device = "(all)", "(all)"
	rep := testutil.Report(is)
	rep.Summary.Status = store.StatusIncomplete
	if err := json.Unmarshal([]byte(`[{"planEvent":"begin_checkout","devices":[{"device":"desktop","status":"sent"},{"device":"iphone","status":"not_checked","reason":"No visit on this device gets there."}]}]`), &rep.Coverage); err != nil {
		t.Fatal(err)
	}
	e.sc.Results = []*report.Report{rep}
	e.create()
	sc, _, err := e.st.Enqueue(ctx, 1, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := e.w.RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	b, _ := json.Marshal(rep)
	if err := os.WriteFile(filepath.Join(worker.ReportDir(e.w.DataDir, sc.ID), "report.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.st.GetScan(ctx, sc.ID); got.Status != store.StatusIncomplete {
		t.Fatalf("%+v", got)
	}
	for path, say := range map[string]string{"/scans/1": "The checkout was not checked", "/projects/1": "Not everything was checked"} {
		_, page := e.page(path)
		mustContain(t, page, say, "1 required event was not checked, because no visit gets to it.")
		if strings.Contains(page, "Release can go out") || strings.Contains(page, "Every step is told once") {
			t.Errorf("%s says passed", path)
		}
	}
	_, page := e.page("/scans/1")
	mustContain(t, page, "begin_checkout", "not checked", "No visit on this device gets there.")
}
