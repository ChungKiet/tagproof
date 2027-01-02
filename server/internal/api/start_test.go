package api_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestStartOffersFourChecks(t *testing.T) {
	e := newAuditEnv(t, nil)
	_, body := e.page("/start")
	mustContain(t, body, `action="/audits"`, `href="/projects/new"`, "stops at the checkout and never orders", "permission to place test orders",
		"Two files for the same dates", "there is none yet", "There is no finished audit")
	if n := strings.Count(body, "<dt>It cannot see</dt>"); n != 4 {
		t.Fatalf("%d of 4 checks say what they leave out", n)
	}

	e.form("/audits", url.Values{"url": {"mine.example"}}, "same-origin")
	if _, body = e.page("/start"); strings.Contains(body, "/audits/1#daily") {
		t.Fatal("an unfinished audit is no baseline")
	}
	e.work()
	if _, body = e.page("/start"); !strings.Contains(body, "/audits/1#daily") || !strings.Contains(body, "1 to fix first") {
		t.Fatal("the finished audit is not offered")
	}
	if _, page := e.page("/audits/1"); !strings.Contains(page, `id="daily"`) {
		t.Fatal("the link leads nowhere")
	}

	// Nobody has read the report: no baseline, no project.
	resp, body := e.form("/audits/1/monitor", nil, "same-origin")
	if resp.StatusCode != 400 || !strings.Contains(body, "Read the report first") {
		t.Fatal(resp.StatusCode, body)
	}
	if _, body = e.page("/start"); !strings.Contains(body, "there is none yet") {
		t.Fatal("a project was made without approval")
	}
	if resp, _ = e.form("/audits/1/monitor", url.Values{"approved": {"1"}}, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if _, body = e.page("/start"); strings.Contains(body, "/audits/1#daily") || !strings.Contains(body, "/projects/1/recon") {
		t.Fatal("the audit is still offered, or its project is not")
	}
}
