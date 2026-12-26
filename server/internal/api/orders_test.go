package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

const orderJourneys = "base_url: https://mine.example\njourneys:\n  - name: Order\n    places_order: true\n"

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
		name, path, body string
		order            bool
	}{
		{"deploy hook", "/hooks/deploy/" + p.DeployToken, `{"ref":"v1"}`, false},
		{"deploy hook that asks for it", "/hooks/deploy/" + p.DeployToken, `{"ref":"v1","allow_orders":true}`, false},
		{"API", "/api/projects/1/scans", `{}`, false},
		{"API that asks for it", "/api/projects/1/scans", `{"allow_orders":true}`, true},
	} {
		if resp, out := e.do("POST", c.path, c.body, true); resp.StatusCode >= 300 {
			t.Fatal(c.name, resp.StatusCode, out)
		}
		if sc := last(); sc.AllowOrders != c.order {
			t.Errorf("%s: order allowed = %v", c.name, sc.AllowOrders)
		}
	}
	e.form("/projects/1/scan", url.Values{}, "same-origin")
	if last().AllowOrders {
		t.Error("the plain button placed an order")
	}
	// Pressed twice: one scan, one order.
	_, _ = e.form("/projects/1/scan", url.Values{"order": {"1"}}, "same-origin")
	one, _ := e.st.LatestScan(ctx, p.ID)
	_, _ = e.form("/projects/1/scan", url.Values{"order": {"1"}}, "same-origin")
	two, _ := e.st.LatestScan(ctx, p.ID)
	if !one.AllowOrders || one.ID != two.ID {
		t.Errorf("two clicks: %+v %+v", one, two)
	}
	// A schedule that joins the waiting scan does not take the permission away, and does not add one of its own.
	last()
	if _, _, err := e.st.Enqueue(ctx, p.ID, "schedule", ""); err != nil {
		t.Fatal(err)
	}
	if last().AllowOrders {
		t.Error("the schedule placed an order")
	}
	_, page := e.page("/projects/1")
	mustContain(t, page, `name="order" value="1"`)

	// The permission was for the steps of that moment.
	if _, _, err := e.st.EnqueueOrder(ctx, p.ID, "manual", ""); err != nil {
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
	for _, path := range []string{"/scans/1", "/projects/1"} {
		_, page := e.page(path)
		mustContain(t, page, "Not fully checked", "1 required event was not checked, because no visit gets to it.")
		if strings.Contains(page, "Passed</") {
			t.Errorf("%s says passed", path)
		}
	}
	_, page := e.page("/scans/1")
	mustContain(t, page, "begin_checkout", "not checked", "No visit on this device gets there.")
}
