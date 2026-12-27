package api_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"tagproof/server/internal/api"
	"tagproof/server/internal/store"
)

var reReviewed = regexp.MustCompile(`name="reviewed" value="([0-9a-f]{64})"`)

func reviewed(t *testing.T, body string) url.Values {
	t.Helper()
	m := reReviewed.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("the page has nothing to confirm")
	}
	return url.Values{"reviewed": {m[1]}}
}

// oldProject is one made by an audit, with everything a client may have set up on it since.
func oldProject(t *testing.T) (*auditEnv, func() *store.Project) {
	e := newAuditEnv(t, func(s *api.Server) { s.MailReady = true })
	e.form("/audits", url.Values{"url": {"mine.example/en/"}}, "")
	e.work()
	if resp, body := e.form("/audits/1/monitor", url.Values{"approved": {"1"}, "alert_to": {"client@example.com"}}, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode, body)
	}
	get := func() *store.Project {
		p, err := e.st.GetProject(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := get()
	p.Plan = "# agreed with the client\n" + p.Plan
	p.Schedule = "30 7 * * 1"
	if err := e.st.UpdateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return e, get
}

// sameSetup fails when anything but the two files has changed.
func sameSetup(t *testing.T, when string, a, b *store.Project) {
	t.Helper()
	x, y := *a, *b
	for _, p := range []*store.Project{&x, &y} {
		p.Journeys, p.Plan, p.BaseAudit, p.UpdatedAt = "", "", 0, p.CreatedAt
		p.Version, p.ApprovedAt, p.ApprovedBy = 0, nil, ""
	}
	if fmt.Sprintf("%+v", x.NextRunAt) != fmt.Sprintf("%+v", y.NextRunAt) {
		t.Fatalf("%s: next run moved", when)
	}
	x.NextRunAt, y.NextRunAt = nil, nil
	if fmt.Sprintf("%+v", x) != fmt.Sprintf("%+v", y) {
		t.Fatalf("%s: more than the plan changed:\n%+v\n%+v", when, x, y)
	}
}

func TestPlanUpgrade(t *testing.T) {
	e, get := oldProject(t)
	ctx := context.Background()
	before := get()
	scans, _ := e.st.ListScans(ctx, 1, 50)

	resp, _ := e.form("/projects/1/upgrade", nil, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/1/upgrade" {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	e.form("/projects/1/upgrade", nil, "same-origin") // twice: the same audit
	if as, _ := e.st.ListAudits(ctx, 10); len(as) != 2 || as[0].ForProject != 1 || as[0].URL != "https://mine.example/en/" {
		t.Fatalf("audits: %+v", as)
	}
	_, body := e.page("/projects/1/upgrade")
	mustContain(t, body, "Starting in a moment", `http-equiv="refresh"`)
	e.work()

	// The proposal: on the project, then line by line. Looking and cancelling write nothing.
	_, body = e.page("/projects/1")
	mustContain(t, body, "A newer tracking plan is available", "GA4 page_view: checked at 3 more steps", "Your existing settings will be preserved.", "Review changes", "Upgrade plan")
	_, body = e.page("/projects/1/upgrade")
	mustContain(t, body, "# new check", "# new event", "GA4 purchase: still checked", "client@example.com", "Cancel")
	if len(e.sc.Upgrades) != 1 || !strings.Contains(e.sc.Upgrades[0].Plan, "agreed with the client") || filepath.Base(e.sc.Upgrades[0].From) != "2" || filepath.Base(e.sc.Upgrades[0].Base) != "1" {
		t.Fatalf("merge: %+v", e.sc.Upgrades)
	}
	ok := reviewed(t, body)
	if p := get(); p.Plan != before.Plan || p.Journeys != before.Journeys {
		t.Fatal("looking at the proposal changed the plan")
	}

	// Without the confirmation, or after a change nobody has looked at, nothing is written.
	if resp, _ := e.form("/projects/1/upgrade/apply", nil, "same-origin"); resp.StatusCode != 409 {
		t.Fatal("applied without a review:", resp.StatusCode)
	}
	if resp, _ := e.form("/projects/1/upgrade/apply", ok, "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	edited := get()
	edited.Plan += "# edited meanwhile\n"
	_ = e.st.UpdateProject(ctx, edited)
	resp, body = e.form("/projects/1/upgrade/apply", ok, "same-origin")
	if resp.StatusCode != 409 || get().Plan != edited.Plan {
		t.Fatal("overwrote an edit:", resp.StatusCode)
	}
	mustContain(t, body, "has changed since you looked")

	// Agreed.
	resp, _ = e.form("/projects/1/upgrade/apply", reviewed(t, body), "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/1?done=upgraded" {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	up := get()
	if up.Plan != edited.Plan+"# new event\n" || up.Journeys != before.Journeys+"# new check\n" {
		t.Fatalf("files:\n%s\n%s", up.Plan, up.Journeys)
	}
	sameSetup(t, "upgrade", before, up)
	now, _ := e.st.ListScans(ctx, 1, 50)
	if len(now) < len(scans) || !strings.Contains(now[0].TriggerRef, "plan upgrade") {
		t.Fatalf("history: %d scans before, now %+v", len(scans), now)
	}
	_, body = e.page("/projects/1")
	if strings.Contains(body, "A newer tracking plan is available") {
		t.Fatal("still offered after it was applied")
	}
	mustContain(t, body, "/projects/1/baseline", "version 4")
	_, body = e.page("/projects/1/baseline") // the monitor's plan, two edits, the upgrade
	mustContain(t, body, "Version 4", "/projects/1/versions/3", "new checks were added", "the settings were changed")

	// Back again: exactly the files there were, and the upgraded ones are kept too.
	_, body = e.page("/projects/1/versions/3")
	mustContain(t, body, "Restore version 3", "# new check")
	if resp, _ := e.form("/projects/1/versions/3/restore", nil, "same-origin"); resp.StatusCode != 409 {
		t.Fatal("restored without a review:", resp.StatusCode)
	}
	if resp, _ := e.form("/projects/1/versions/3/restore", reviewed(t, body), "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	back := get()
	if back.Plan != edited.Plan || back.Journeys != before.Journeys || back.BaseAudit != 0 {
		t.Fatal("not the files there were")
	}
	sameSetup(t, "restore", before, back)
	if _, body = e.page("/projects/1"); strings.Contains(body, "A newer tracking plan is available") {
		t.Fatal("the upgrade that was undone is offered again")
	}
	if vs, _ := e.st.PlanVersions(ctx, 1, 10); len(vs) != 4 || vs[0].Plan != up.Plan || vs[0].Reason != "restore" {
		t.Fatalf("versions: %+v", vs)
	}
	if resp, _ := e.page("/projects/1/versions/99"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}

func TestPlanUpgradeOtherEnds(t *testing.T) {
	e, get := oldProject(t)
	before := get()
	start := func() { e.form("/projects/1/upgrade", nil, "same-origin"); e.work() }

	e.sc.Nothing = true
	start()
	_, body := e.page("/projects/1")
	mustContain(t, body, "Your plan is up to date")
	e.form("/projects/1/upgrade/drop", nil, "same-origin")
	if _, body = e.page("/projects/1"); strings.Contains(body, "Your plan is up to date") {
		t.Fatal("the message stays after OK")
	}

	// Everything is broken on the site: no reason to touch the plan.
	e.aud.NoPlan = true
	start()
	_, body = e.page("/projects/1")
	mustContain(t, body, "saw no tracking tool", "Your plan is unchanged")
	if resp, _ := e.form("/projects/1/upgrade/apply", url.Values{"reviewed": {""}}, "same-origin"); resp.StatusCode != 409 {
		t.Fatal(resp.StatusCode)
	}
	if after := get(); after.Plan != before.Plan || after.Journeys != before.Journeys {
		t.Fatal("changed without an upgrade")
	}

	// Without the files of the first audit the merge still works, only without knowing what was taken out.
	e.aud.NoPlan, e.sc.Nothing = false, false
	a, _ := e.st.GetAudit(context.Background(), 1)
	os.RemoveAll(a.ReportDir)
	start()
	e.page("/projects/1")
	if last := e.sc.Upgrades[len(e.sc.Upgrades)-1]; last.Base != "" {
		t.Fatalf("%+v", last)
	}
	// The audit belongs to this project: it does not offer to make a second one.
	_, body = e.page("/audits/4")
	mustContain(t, body, "This site is checked by the project")
	if err := e.st.DeleteProject(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	if a, err := e.st.GetAudit(context.Background(), 4); err != nil || a.ForProject != 0 {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestOldPlanIsRecognised(t *testing.T) {
	e, get := oldProject(t)
	p := get()
	p.Plan = "name: x\ndescription: Written by a TagProof audit from the events the site sends.\nevents:\n  - id: ga4.page_view\n    destination: ga4\n    event: page_view\n"
	_ = e.st.UpdateProject(context.Background(), p)
	_, body := e.page("/projects/1")
	mustContain(t, body, "from an older version", "no step of the journeys expects one")
	p.Journeys += "        expect:\n          - event: ga4.page_view\n"
	_ = e.st.UpdateProject(context.Background(), p)
	if _, body = e.page("/projects/1"); strings.Contains(body, "from an older version") {
		t.Fatal("a plan that expects page views is not old")
	}
}

func TestPlanUpgradeAPI(t *testing.T) {
	e, get := oldProject(t)
	before := get()
	if _, v := e.do("GET", "/api/projects/1/plan-upgrade", "", true); v["status"] != "none" {
		t.Fatal(v)
	}
	if resp, v := e.do("POST", "/api/projects/1/plan-upgrade", "", true); resp.StatusCode != 202 || v["status"] != "checking" {
		t.Fatal(resp.StatusCode, v)
	}
	e.work()
	_, v := e.do("GET", "/api/projects/1/plan-upgrade", "", true)
	if v["status"] != "ready" || len(v["added"].([]any)) != 1 || !strings.Contains(v["journeys"].(string), "# new check") {
		t.Fatal(v)
	}
	if resp, _ := e.do("POST", "/api/projects/1/plan-upgrade/apply", `{"reviewed":"no"}`, true); resp.StatusCode != 409 {
		t.Fatal(resp.StatusCode)
	}
	if resp, v := e.do("POST", "/api/projects/1/plan-upgrade/apply", fmt.Sprintf(`{"reviewed":%q}`, v["reviewed"]), true); resp.StatusCode != 200 || v["base_audit"] != 2.0 {
		t.Fatal(resp.StatusCode, v)
	}
	e.do("GET", "/api/projects/1/plan-versions", "", true)
	m := regexp.MustCompile(`"reviewed": "([0-9a-f]+)"`).FindStringSubmatch(e.raw)
	if m == nil {
		t.Fatal(e.raw)
	}
	if resp, _ := e.do("POST", "/api/projects/1/plan-versions/2/restore", fmt.Sprintf(`{"reviewed":%q}`, m[1]), true); resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	if after := get(); after.Plan != before.Plan || after.Journeys != before.Journeys {
		t.Fatal("not the files there were")
	}
}
