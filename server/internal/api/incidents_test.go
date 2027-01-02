package api_test

import (
	"context"
	"strings"
	"testing"

	"tagproof/server/internal/report"
	"tagproof/server/internal/testutil"
)

func TestProblemsPage(t *testing.T) {
	e := newEnv(t)
	id, _ := projectWith(t, e, "")
	_, page := e.page("/projects/" + id + "/problems")
	mustContain(t, page, "Run a first scan")
	one, three := 1, 0
	leak := testutil.Issue("leak", "pii_leak", "error")
	leak.StepIndex, leak.Steps, leak.Message = &one, []int{1, 3}, `Email in <b>GA4</b>`
	miss := testutil.Issue("miss", "missing_event", "error")
	miss.StepIndex = &three
	left := testutil.Issue("left", "requirement_not_checked", "warning")
	left.Journey = "(all)" // a left-out visit would leave the missing event unproven
	for _, rep := range []*report.Report{testutil.Report(leak, miss, left), testutil.Report(leak, left)} {
		e.sc.Results = []*report.Report{rep}
		e.do("POST", "/api/projects/"+id+"/scans", "", true)
		if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	_, page = e.page("/projects/" + id + "/problems")
	mustContain(t, page, "1 problem is gone", "Email in &lt;b&gt;GA4&lt;/b&gt;", "steps 2, 4", `Since <a href="/scans/1">`, "seen in 2 scans", "<h3>Open <span>1</span>", "<h3>Not checked <span>1</span>", "<h3>Gone <span>1</span>", `Fixed in <a href="/scans/2">scan #2</a>`, "Fixed in scan #2, today.")
	if _, page = e.page("/projects/" + id); !strings.Contains(page, `Problems<span class="c">1</span>`) {
		t.Error("the tab does not count them")
	}
	resp, out := e.do("GET", "/api/projects/"+id+"/incidents", "", true)
	if resp.StatusCode != 200 || len(out["open"].([]any)) != 3 || len(out["ended"].([]any)) != 1 {
		t.Fatal(e.raw)
	}
	first := out["ended"].([]any)[0].(map[string]any)
	if first["state"] != "fixed" || first["rule"] != "missing_event" || first["first_scan"] != 1.0 || first["end_scan"] != 2.0 || first["step"] != 1.0 {
		t.Fatal(first)
	}
	if resp, _ = e.do("GET", "/api/projects/99/incidents", "", true); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ = e.page("/projects/99/problems"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}
