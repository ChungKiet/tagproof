package api_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagproof/server/internal/api"
	"tagproof/server/internal/report"
	"tagproof/server/internal/testutil"
)

const comparable = `{"url":"https://mine.example/","startedAt":"2026-12-25T10:00:00.000Z","visits":[{}],"findings":[],"areas":[],"summary":{"passed":true}%s}`

func (e *auditEnv) report(id int64, extra string) {
	e.t.Helper()
	a, err := e.st.GetAudit(e.t.Context(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.ReportDir, "audit.json"), fmt.Appendf(nil, comparable, extra), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func TestCheckAgain(t *testing.T) {
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"mine.example"}, "test_lead": {"1"}}, "same-origin")
	if res, _ := e.form("/audits/1/recheck", nil, "same-origin"); res.StatusCode != 409 {
		t.Fatal("an audit that has not finished was checked again:", res.StatusCode)
	}
	e.work()
	e.report(1, "")
	if _, page := e.page("/audits/1"); !strings.Contains(page, `action="/audits/1/recheck"`) || !strings.Contains(page, "No test enquiry is sent") {
		t.Error("no button to check again")
	}
	if res, _ := e.form("/audits/1/recheck", nil, "cross-site"); res.StatusCode != 403 {
		t.Error("another site can press the button:", res.StatusCode)
	}
	for range 2 { // pressed twice
		e.form("/audits/1/recheck", nil, "same-origin")
	}
	as, _ := e.st.ListAudits(t.Context(), 10)
	if len(as) != 2 || as[0].RecheckOf != 1 || as[0].TestLead {
		t.Fatalf("%+v", as)
	}
	e.work()
	job := e.aud.Jobs[1]
	if job.Compare != filepath.Join(e.data, "audits", "1", "audit.json") || job.TestLead {
		t.Fatalf("%+v", job)
	}
	e.report(2, `,"compared":{"at":"2026-12-25T10:00:00.000Z","fixed":[{"id":"a","title":"Was wrong","severity":"error"}],"open":[],"fresh":[],"unsure":[{"id":"b","title":"Who knows","severity":"error","why":"the step was not reached"}],"notes":["A note."]}`)
	_, page := e.page("/audits/2")
	mustContain(t, page, `id="compared"`, `href="/audits/1"><u>audit #1`, "Was wrong", "Who knows", "The step was not reached.", "Keep the ticket open", "A note.")

	// The earlier report is deleted while the next one waits: an audit all the same, and it says so.
	e.form("/audits/2/recheck", nil, "same-origin")
	e.form("/audits/2/delete", nil, "same-origin")
	e.work()
	if e.aud.Jobs[2].Compare != "" {
		t.Error("compared with a deleted report")
	}
	_, page = e.page("/audits/3")
	mustContain(t, page, "could not be compared", "audit #2 is gone")
}

func TestPublicCheckAgain(t *testing.T) {
	e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit = true })
	ask := func(v url.Values) string {
		res, _ := e.anon("POST", "/audit", v, "Sec-Fetch-Site", "same-origin")
		return strings.TrimPrefix(res.Header.Get("Location"), "https://tp.example.com")
	}
	first := ask(url.Values{"url": {"a.example"}})
	e.work()
	token := strings.Trim(strings.TrimPrefix(first, "/r/"), "/")
	_, page := e.anon("GET", first, nil)
	mustContain(t, page, "since="+token)
	_, form := e.anon("GET", "/audit?fresh=1&url=a.example&since="+token, nil)
	mustContain(t, form, `name="since" value="`+token+`"`)
	ask(url.Values{"url": {"a.example"}, "fresh": {"1"}, "since": {token}})
	ask(url.Values{"url": {"other.example"}, "fresh": {"1"}, "since": {token}}) // another site
	ask(url.Values{"url": {"a.example"}, "fresh": {"1"}, "since": {"made-up"}})
	as, _ := e.st.ListAudits(t.Context(), 10)
	if len(as) != 4 || as[2].RecheckOf != as[3].ID || as[1].RecheckOf != 0 || as[0].RecheckOf != 0 {
		t.Fatalf("%+v", as)
	}
}

// Findings that are gone after the project was edited are not called fixed.
func TestScanAfterEdit(t *testing.T) {
	e := newEnv(t)
	is := testutil.Issue("a", "duplicate_event", "error")
	e.create()
	run := func(rep *report.Report) string {
		e.sc.Results = []*report.Report{rep}
		e.form("/projects/1/scan", nil, "same-origin")
		if _, err := e.w.RunNext(t.Context()); err != nil {
			t.Fatal(err)
		}
		scans, _ := e.st.ListScans(t.Context(), 1, 1)
		_, page := e.page("/scans/" + jsonOf(scans[0].ID) + "?tab=unsure")
		return page
	}
	run(testutil.Report(is))
	p, _ := e.st.GetProject(context.Background(), 1)
	p.Name = "Renamed" // says nothing about what is checked
	if err := e.st.UpdateProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if page := run(testutil.Report()); strings.Contains(page, "cannot be compared") || !strings.Contains(page, "<b>1</b> fixed") {
		t.Error("same settings: the finding is fixed")
	}
	run(testutil.Report(is))
	p.Devices = append(p.Devices, "pixel")
	if err := e.st.UpdateProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	mustContain(t, run(testutil.Report()), "<b>0</b> fixed", "<b>1</b> cannot be compared", "were changed after scan #3", "keep these tickets open")
}
