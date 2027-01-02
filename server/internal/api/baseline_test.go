package api_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"tagproof/server/internal/api"
	"tagproof/server/internal/store"
)

const basePlan = "name: p\nevents:\n  - id: ga4.purchase\n  - id: meta.Purchase\n"

func baselineEnv(t *testing.T) (*auditEnv, func() *store.Project, func(url.Values)) {
	e := newAuditEnv(t, func(s *api.Server) { s.MailReady = true })
	p := &store.Project{Name: "Shop", BaseURL: "https://shop.example", Devices: []string{"desktop-chrome"}, Journeys: "journeys:\n  - name: Customer\n", Plan: basePlan, Schedule: "0 6 * * *"}
	if err := e.st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	get := func() *store.Project {
		p, err := e.st.GetProject(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// save sends the settings form as a browser does, with some fields changed.
	save := func(change url.Values) {
		t.Helper()
		p := get()
		f := url.Values{"name": {p.Name}, "base_url": {p.BaseURL}, "devices": p.Devices, "journeys": {strings.ReplaceAll(p.Journeys, "\n", "\r\n")}, "plan": {strings.ReplaceAll(p.Plan, "\n", "\r\n")}, "preset": {"custom"}, "schedule": {p.Schedule}, "alert_email": {p.AlertEmail}}
		if p.IngestToken != "" {
			f.Set("server_events", "on")
		}
		for k, v := range change {
			f[k] = v
		}
		if resp, body := e.form("/projects/1/settings", f, "same-origin"); resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode, body)
		}
	}
	return e, get, save
}

func approve(t *testing.T, e *auditEnv, by string) {
	t.Helper()
	_, body := e.page("/projects/1/baseline")
	f := reviewed(t, body)
	f.Set("approved", "1")
	f.Set("by", by)
	if resp, body := e.form("/projects/1/baseline/approve", f, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode, body)
	}
}

func TestBaselineApproval(t *testing.T) {
	e, get, save := baselineEnv(t)
	_, body := e.page("/projects/1/baseline")
	mustContain(t, body, "GA4 purchase", "META Purchase", "desktop-chrome", "Consent is not checked.", "shop.example", "not approved", "Approve version 1")
	seen := reviewed(t, body)

	// Not without having read it, not from another site.
	resp, body := e.form("/projects/1/baseline/approve", url.Values{"reviewed": seen["reviewed"], "by": {"<b>Anna</b>"}}, "same-origin")
	if resp.StatusCode != 400 || get().ApprovedAt != nil {
		t.Fatal(resp.StatusCode)
	}
	mustContain(t, body, "Read the list, then tick", "&lt;b&gt;Anna")
	seen.Set("approved", "1")
	if resp, _ := e.form("/projects/1/baseline/approve", seen, "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	// Not when it changed after it was read.
	save(url.Values{"plan": {basePlan + "  - id: ga4.view_item\n"}})
	if resp, body = e.form("/projects/1/baseline/approve", seen, "same-origin"); resp.StatusCode != 409 || get().ApprovedAt != nil {
		t.Fatal(resp.StatusCode)
	}
	mustContain(t, body, "Nothing was approved", "GA4 view_item")
	// Not under a name as long as a letter.
	long := reviewed(t, body)
	long.Set("approved", "1")
	long.Set("by", strings.Repeat("ă", 81))
	if resp, _ = e.form("/projects/1/baseline/approve", long, "same-origin"); resp.StatusCode != 400 || get().ApprovedAt != nil {
		t.Fatal(resp.StatusCode)
	}

	approve(t, e, " Anna,  marketing ")
	if p := get(); p.Version != 2 || p.ApprovedAt == nil || p.ApprovedBy != "Anna, marketing" {
		t.Fatalf("%+v", p)
	}
	_, body = e.page("/projects/1/baseline")
	mustContain(t, body, "Version 2 was approved on", "Anna, marketing")
	if strings.Contains(body, "Approve version") {
		t.Fatal("asks for it again")
	}

	// What does not change the checks leaves the approval alone, line ends and the order of the devices included.
	save(url.Values{"name": {"Shop 2"}, "schedule": {"0 7 * * *"}, "alert_email": {"a@example.com"}})
	if p := get(); p.Version != 2 || p.ApprovedAt == nil || p.Name != "Shop 2" || strings.Contains(p.Plan, "\r") {
		t.Fatalf("%+v", p)
	}
	// What does change them needs a new one: each of the four, and the switch for server events.
	for i, change := range []url.Values{{"base_url": {"https://staging.example"}}, {"devices": {"desktop-chrome", "iphone"}}, {"plan": {basePlan}}, {"journeys": {"journeys:\n  - name: Other\n"}}, {"server_events": {"on"}}} {
		save(change)
		if p := get(); p.Version != 3+i || p.ApprovedAt != nil || p.ApprovedBy != "" {
			t.Fatalf("%v: %+v", change, p)
		}
		approve(t, e, "")
	}
	if vs, _ := e.st.PlanVersions(context.Background(), 1, 100); len(vs) != 6 || vs[0].Version != 6 || vs[5].ApprovedAt != nil || vs[4].ApprovedBy != "Anna, marketing" {
		t.Fatalf("%+v", vs)
	}
}

func TestBaselineChangesAndRollback(t *testing.T) {
	e, get, save := baselineEnv(t)
	approve(t, e, "Anna")
	first := get()
	save(url.Values{"base_url": {"https://new.example"}, "devices": {"iphone"}, "plan": {"name: p\nevents:\n  - id: ga4.purchase\n  - id: tiktok.CompletePayment\n"}})
	save(url.Values{"alert_email": {"later@example.com"}, "schedule": {"15 9 * * *"}})

	// The changes in words, against what was approved last.
	_, body := e.page("/projects/1/baseline")
	mustContain(t, body, "What changed since version 1", "approved by Anna, ", "https://new.example", "https://shop.example", "TIKTOK CompletePayment", "META Purchase", "checked on iphone", "checked on desktop-chrome", "</b> removed", "</b> added", "</b> changed")

	// The version: in words, line by line, and in full.
	_, body = e.page("/projects/1/versions/1")
	mustContain(t, body, "Version 1", "by Anna", "What restoring it changes", "Everything version 1 checks", "Restore version 1", "Its approval comes back with it", "id: meta.Purchase", "id: tiktok.CompletePayment")
	if resp, _ := e.form("/projects/1/versions/1/restore", reviewed(t, body), "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	p := get()
	if p.Version != 3 || p.BaseURL != first.BaseURL || fmt.Sprint(p.Devices) != fmt.Sprint(first.Devices) || p.Plan != first.Plan || p.Journeys != first.Journeys {
		t.Fatalf("not what it was: %+v", p)
	}
	if p.ApprovedAt == nil || !p.ApprovedAt.Equal(*first.ApprovedAt) || p.ApprovedBy != "Anna" {
		t.Fatalf("the approval of exactly this list is gone: %+v", p)
	}
	if p.AlertEmail != "later@example.com" || p.Schedule != "15 9 * * *" {
		t.Fatalf("more than the list changed: %+v", p)
	}
	if sc, err := e.st.LatestScan(context.Background(), 1); err != nil || !strings.Contains(sc.TriggerRef, "version 1 restored") {
		t.Fatal(sc, err)
	}
	// And forward again: nothing is lost. That version was never approved.
	_, body = e.page("/projects/1/versions/2")
	mustContain(t, body, "It needs an approval")
	if resp, _ := e.form("/projects/1/versions/2/restore", reviewed(t, body), "same-origin"); resp.StatusCode != 303 || get().ApprovedAt != nil || get().BaseURL != "https://new.example" {
		t.Fatal(resp.StatusCode, get())
	}

	// With server events switched since, the old approval is not for what would be checked now.
	save(url.Values{"server_events": {"on"}})
	_, body = e.page("/projects/1/versions/1")
	mustContain(t, body, "server events were off then")
	if resp, _ := e.form("/projects/1/versions/1/restore", reviewed(t, body), "same-origin"); resp.StatusCode != 303 || get().ApprovedAt != nil || get().IngestToken == "" {
		t.Fatal(resp.StatusCode, get())
	}
	if resp, _ := e.page("/projects/1/versions/99"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}

// A list nobody can read cannot be approved, and the page still opens.
func TestBaselineThatCannotBeShown(t *testing.T) {
	e, get, save := baselineEnv(t)
	save(url.Values{"plan": {basePlan + "# undescribable\n"}})
	_, body := e.page("/projects/1/baseline")
	mustContain(t, body, "cannot be shown", "the test says no")
	if strings.Contains(body, "/baseline/approve") {
		t.Error("asks to approve what nobody can read")
	}
	resp, v := e.do("GET", "/api/projects/1/baseline", "", true)
	if resp.StatusCode != 409 || v["error"] == nil {
		t.Fatal(resp.StatusCode, v)
	}
	if get().ApprovedAt != nil {
		t.Fatal("approved")
	}
}

func TestBaselineAPI(t *testing.T) {
	e, _, save := baselineEnv(t)
	_, v := e.do("GET", "/api/projects/1/baseline", "", true)
	if v["version"] != 1.0 || v["approved_at"] != nil || len(v["requirements"].([]any)) != 2 {
		t.Fatal(v)
	}
	if resp, _ := e.do("POST", "/api/projects/1/baseline/approve", `{"reviewed":"no"}`, true); resp.StatusCode != 409 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.do("POST", "/api/projects/1/baseline/approve", fmt.Sprintf(`{"reviewed":%q}`, v["reviewed"]), false); resp.StatusCode != 401 {
		t.Fatal(resp.StatusCode)
	}
	resp, v := e.do("POST", "/api/projects/1/baseline/approve", fmt.Sprintf(`{"reviewed":%q,"approved_by":"Bo"}`, v["reviewed"]), true)
	if resp.StatusCode != 200 || v["approved_at"] == nil || v["approved_by"] != "Bo" || v["changes"] != nil {
		t.Fatal(resp.StatusCode, v)
	}
	save(url.Values{"devices": {"iphone"}})
	_, v = e.do("GET", "/api/projects/1/baseline", "", true)
	if v["version"] != 2.0 || v["changes_since"] != 1.0 || len(v["changes"].([]any)) == 0 {
		t.Fatal(v)
	}
	if _, v = e.do("GET", "/api/projects/1", "", true); v["version"] != 2.0 || v["approved_at"] != nil {
		t.Fatal(v)
	}
}

// Requirements that were approved in the form are an approved baseline, and an agreed upgrade of one stays approved.
func TestApprovalFromTheForms(t *testing.T) {
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"mine.example"}}, "")
	e.work()
	resp, body := e.form("/audits/1/plan", url.Values{"action": {"view_item"}, "device": {"computer"}, "consent": {"none"}, "name": {"Mine"}, "when": {"manual"}, "approved": {"1"}, "do": {"approve"}}, "same-origin")
	if resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode, body)
	}
	p, _ := e.st.GetProject(context.Background(), 1)
	if p.ApprovedAt == nil || p.Version != 1 {
		t.Fatalf("%+v", p)
	}
	e.form("/projects/1/upgrade", nil, "same-origin")
	e.work()
	_, body = e.page("/projects/1/upgrade")
	if resp, _ := e.form("/projects/1/upgrade/apply", reviewed(t, body), "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if p, _ = e.st.GetProject(context.Background(), 1); p.ApprovedAt == nil || p.Version != 2 {
		t.Fatalf("%+v", p)
	}
}

func TestScanSaysWhichVersion(t *testing.T) {
	e, get, save := baselineEnv(t)
	approve(t, e, "")
	ctx := context.Background()
	sc, _, _ := e.st.Enqueue(ctx, 1, "manual", "")
	_ = e.st.ScanSetup(ctx, sc.ID, get().Setup(), get().Version)
	_, body := e.page("/scans/1")
	mustContain(t, body, `<a href="/projects/1/baseline">Version 1</a> of the plan, approved`)
	save(url.Values{"devices": {"iphone"}})
	_, body = e.page("/scans/1")
	mustContain(t, body, `<a href="/projects/1/versions/1">Version 1</a> of the plan, approved`)
}
