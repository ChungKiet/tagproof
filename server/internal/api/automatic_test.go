package api_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/store"
)

func inZone(t *testing.T, zone string, at *time.Time) string {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil || at == nil {
		t.Fatal(err, at)
	}
	return at.In(loc).Format("Mon 15:04")
}

// projectWith makes the demo project with some settings of its own.
func projectWith(t *testing.T, e *env, more string) (id string, p func() *store.Project) {
	t.Helper()
	resp, out := e.do("POST", "/api/projects", strings.TrimSuffix(projectJSON, "}")+more+"}", true)
	if resp.StatusCode != 201 {
		t.Fatal(resp.StatusCode, e.raw)
	}
	n := int64(out["id"].(float64))
	return itoa(n), func() *store.Project {
		p, err := e.st.GetProject(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
}

func TestScheduleForm(t *testing.T) {
	e := newEnv(t)
	id, p := projectWith(t, e, "")
	save := func(want int, kv ...string) string {
		t.Helper()
		v := projectForm("Demo shop")
		v.Del("schedule")
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		resp, body := e.form("/projects/"+id+"/settings", v, "same-origin")
		if resp.StatusCode != want {
			t.Fatalf("%v: %d, want %d", kv, resp.StatusCode, want)
		}
		return body
	}
	for _, c := range []struct{ kind, at, day, spec, next, label string }{
		{"daily", "07:30", "", "30 7 * * *", " 07:30", "Daily 07:30"},
		{"weekdays", "23:05", "", "5 23 * * 1-5", " 23:05", "Weekdays 23:05"},
		{"weekly", "06:00", "0", "0 6 * * 0", "Sun 06:00", "Sundays 06:00"},
		{"weekly", "00:00", "3", "0 0 * * 3", "Wed 00:00", "Wednesdays 00:00"},
	} {
		save(303, "preset", c.kind, "at", c.at, "weekday", c.day, "schedule", "ignored", "timezone", " America/New_York ")
		got := p()
		if got.Schedule != c.spec || got.Timezone != "America/New_York" || !strings.HasSuffix(inZone(t, "America/New_York", got.NextRunAt), c.next) {
			t.Fatalf("%+v: %q %q %s", c, got.Schedule, got.Timezone, inZone(t, "America/New_York", got.NextRunAt))
		}
		// The page says it in words, in that zone, and the form shows the same choice again.
		_, page := e.page("/projects/" + id)
		mustContain(t, page, c.label, "America/New_York", got.NextRunAt.In(must(time.LoadLocation("America/New_York"))).Format("Mon 2 Jan, 15:04"), "</b>, then ")
		_, form := e.page("/projects/" + id + "/settings")
		mustContain(t, form, fmt.Sprintf(`name="preset" value="%s" checked`, c.kind), `value="`+c.at+`"`, `value="America/New_York"`)
	}
	save(303, "preset", "custom", "schedule", "15 9 1 * *")
	if got := p(); got.Schedule != "15 9 1 * *" || got.Timezone != "America/New_York" { // a form without the field keeps the zone
		t.Fatalf("%+v", got)
	}
	_, form := e.page("/projects/" + id + "/settings")
	mustContain(t, form, `value="custom" checked`, `value="15 9 1 * *"`)
	save(303, "preset", "", "timezone", "", "deploy_delay", "15")
	if got := p(); got.Schedule != "" || got.NextRunAt != nil || got.Timezone != "" || got.DeployDelay != 15 {
		t.Fatalf("%+v", got)
	}

	before := *p()
	for _, bad := range [][]string{
		{"preset", "daily", "at", ""}, {"preset", "daily", "at", "25:00"}, {"preset", "custom", "schedule", ""}, {"preset", "custom", "schedule", "* * * * *"},
		{"preset", "custom", "schedule", "0 6 31 2 *"}, {"preset", "weekly", "at", "06:00", "weekday", "9"}, {"preset", "daily", "at", "06:00", "timezone", "Mars/Base"},
		{"deploy_delay", "-1"}, {"deploy_delay", "1441"}, {"deploy_delay", "soon"},
	} {
		body := save(400, bad...)
		mustContain(t, body, `<li class="bad"><a href="#schedule">`)
		if bad[0] == "preset" && !strings.Contains(body, `value="`+bad[1]+`" checked`) {
			t.Errorf("%v: the choice was lost", bad)
		}
	}
	if after := *p(); after.UpdatedAt != before.UpdatedAt {
		t.Error("a refused form changed the project")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestZoneInTheAPI(t *testing.T) {
	e := newEnv(t)
	id, p := projectWith(t, e, `,"timezone":"Asia/Ho_Chi_Minh","deploy_delay":3`)
	base := strings.Replace(strings.TrimSuffix(projectJSON, "}"), `"@hourly"`, `"0 6 * * *"`, 1)
	if resp, _ := e.do("PUT", "/api/projects/"+id, base+"}", true); resp.StatusCode != 200 { // left out: they stay
		t.Fatal(e.raw)
	}
	if got := p(); got.Timezone != "Asia/Ho_Chi_Minh" || got.DeployDelay != 3 || !strings.HasSuffix(inZone(t, "Asia/Ho_Chi_Minh", got.NextRunAt), "06:00") {
		t.Fatalf("%+v", got)
	}
	// The reconciliation follows the zone.
	if resp, _ := e.do("PUT", "/api/projects/"+id+"/recon", `{"schedule":"0 8 * * *"}`, true); resp.StatusCode != 200 {
		t.Fatal(e.raw)
	}
	for _, zone := range []string{"Asia/Ho_Chi_Minh", "Europe/Berlin"} {
		if resp, _ := e.do("PUT", "/api/projects/"+id, base+`,"timezone":"`+zone+`"}`, true); resp.StatusCode != 200 {
			t.Fatal(e.raw)
		}
		cfg, err := e.st.GetReconConfig(t.Context(), p().ID)
		if err != nil || !strings.HasSuffix(inZone(t, zone, cfg.NextRunAt), "08:00") {
			t.Fatalf("%s: %v %v", zone, cfg.NextRunAt, err)
		}
	}
	for _, bad := range []string{`,"timezone":"Local"`, `,"timezone":"nowhere"`, `,"deploy_delay":-5`, `,"deploy_delay":9999`} {
		if resp, _ := e.do("PUT", "/api/projects/"+id, base+bad+"}", true); resp.StatusCode != 400 {
			t.Errorf("%s: %d", bad, resp.StatusCode)
		}
	}
}

func TestPause(t *testing.T) {
	e := newEnv(t)
	id, p := projectWith(t, e, `,"deploy_delay":10`)
	hook := "/hooks/deploy/" + p().DeployToken
	resp, out := e.do("POST", hook, `{"ref":"v1"}`, false)
	if resp.StatusCode != 202 || out["already_queued"] != false || out["scan"].(map[string]any)["not_before"] == nil {
		t.Fatal(resp.StatusCode, e.raw)
	}
	if _, out = e.do("POST", hook, `{"ref":"v2"}`, false); out["already_queued"] != true || out["scan"].(map[string]any)["trigger_ref"] != "v1, v2" {
		t.Fatal(e.raw)
	}
	_, page := e.page("/projects/" + id)
	mustContain(t, page, "Scan #1 starts", "10 minutes after the deploy of v1, v2", `action="/scans/1/now"`, `action="/scans/1/cancel"`, "No scan yet")
	if strings.Contains(page, "disabled") {
		t.Error("a scan that waits blocks the button")
	}
	_, page = e.page("/scans/1")
	mustContain(t, page, "Start now", "waits 10 minutes after a deploy")

	if resp, _ := e.form("/projects/"+id+"/pause", url.Values{"on": {"1"}}, "cross-site"); resp.StatusCode != 403 || p().PausedAt != nil {
		t.Fatal("paused from another site")
	}
	if resp, _ := e.form("/projects/"+id+"/pause", url.Values{"on": {"1"}}, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if p().PausedAt == nil || p().NextRunAt != nil {
		t.Fatalf("%+v", p())
	}
	_, page = e.page("/projects/" + id)
	mustContain(t, page, "Automatic checks are paused", "Resume", "cancelled")
	_, page = e.page("/")
	mustContain(t, page, "<b>Paused</b>")
	_, page = e.page("/scans/1")
	mustContain(t, page, "This scan was cancelled", "paused before it started")
	// The deploy goes on: no error, and it says why there is no scan.
	if resp, out = e.do("POST", hook, `{"ref":"v3"}`, false); resp.StatusCode != 200 || out["scan"] != nil || out["paused"] != true {
		t.Fatal(resp.StatusCode, e.raw)
	}
	// What a person starts still runs.
	if resp, _ = e.do("POST", "/api/projects/"+id+"/scans", "", true); resp.StatusCode != 202 {
		t.Fatal(resp.StatusCode)
	}
	if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if resp, out = e.do("POST", "/api/projects/"+id+"/resume", "", true); resp.StatusCode != 200 || out["paused_at"] != nil || out["next_run_at"] == nil {
		t.Fatal(resp.StatusCode, e.raw)
	}
	if resp, _ = e.do("POST", "/api/projects/"+id+"/pause", "", false); resp.StatusCode != 401 {
		t.Fatal("paused without the token")
	}
	if resp, _ = e.do("POST", "/api/projects/99/pause", "", true); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}

func TestCancelScan(t *testing.T) {
	e := newEnv(t)
	id, _ := projectWith(t, e, "")
	start := func() { e.do("POST", "/api/projects/"+id+"/scans", "", true) }
	start()
	if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	start()
	_, page := e.page("/scans/2")
	mustContain(t, page, `action="/scans/2/cancel"`)
	if resp, _ := e.form("/scans/2/cancel", url.Values{}, "cross-site"); resp.StatusCode != 403 {
		t.Fatal("cancelled from another site")
	}
	resp, _ := e.form("/scans/2/cancel", url.Values{}, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/scans/2?done=cancelled" {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	_, page = e.page("/scans/2")
	mustContain(t, page, "This scan was cancelled", "Cancelled before it started")
	if strings.Contains(page, `action="/scans/2/cancel"`) {
		t.Error("it can be cancelled again")
	}
	// The state of the project is the one of the last scan that ran.
	_, page = e.page("/")
	mustContain(t, page, `<tr data-status="blocked"`, `<a href="/scans/1" title="Scan #1, blocked">`)
	if resp, _ := e.do("POST", "/api/scans/2/cancel", "", true); resp.StatusCode != http.StatusConflict {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.do("POST", "/api/scans/99/cancel", "", true); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	start()
	if resp, out := e.do("POST", "/api/scans/3/cancel", "", true); resp.StatusCode != 200 || out["status"] != "cancelled" {
		t.Fatal(resp.StatusCode, e.raw)
	}
	if ok, _ := e.w.RunNext(context.Background()); ok {
		t.Fatal("a cancelled scan ran")
	}
}

// Daily checks made from an audit run at six where the person is, not where the server is.
func TestAuditMonitorZone(t *testing.T) {
	for zone, want := range map[string]string{"Asia/Tokyo": "Asia/Tokyo", "Mars/Base": "", "": ""} {
		e := newAuditEnv(t, func(s *api.Server) { s.MailReady = true })
		e.form("/audits", url.Values{"url": {"mine.example/en/"}}, "")
		e.work()
		if resp, body := e.form("/audits/1/monitor", url.Values{"alert_to": {"me@example.com"}, "approved": {"1"}, "tz": {zone}}, "same-origin"); resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode, body)
		}
		p, err := e.st.GetProject(t.Context(), 1)
		if err != nil || p.Timezone != want || p.NextRunAt == nil {
			t.Fatalf("%q: %+v %v", zone, p, err)
		}
		if want != "" && !strings.HasSuffix(inZone(t, want, p.NextRunAt), "06:00") {
			t.Errorf("%s: next run %v", zone, p.NextRunAt)
		}
	}
}
