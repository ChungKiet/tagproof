package api_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

func TestDailyCheckAsksWhereToSendAlerts(t *testing.T) {
	n := &testutil.Notifier{}
	e := newAuditEnv(t, func(s *api.Server) { s.Notifier, s.MailReady = n, true })
	e.form("/audits", url.Values{"url": {"mine.example"}}, "same-origin")
	e.work()
	_, body := e.page("/audits/1")
	mustContain(t, body, "Who should be told when it breaks?", `name="alert_to"`, "No order is placed")
	for _, bad := range []string{"nobody", "ftp://x.com/a", "a@x.com, b"} {
		resp, body := e.form("/audits/1/monitor", url.Values{"approved": {"1"}, "alert_to": {bad}}, "same-origin")
		if resp.StatusCode != 400 || !strings.Contains(body, `value="`+bad+`"`) {
			t.Errorf("%q: %d", bad, resp.StatusCode)
		}
	}
	if resp, _ := e.form("/audits/1/monitor", url.Values{"approved": {"1"}, "alert_to": {" me@x.com "}}, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if p, _ := e.st.GetProject(context.Background(), 1); p.AlertEmail != "me@x.com" || p.WebhookURL != "" || !p.WatchChanges {
		t.Fatalf("%+v", p)
	}
	_, body = e.page("/projects/1")
	mustContain(t, body, "me@x.com", "Send a test")
	if resp, _ := e.form("/projects/1/alerts/test", nil, "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.form("/projects/1/alerts/test", nil, "same-origin"); resp.StatusCode != 303 || len(n.To) != 1 || n.To[0] != "mailto:me@x.com" {
		t.Fatal(resp.StatusCode, n.To)
	}
	n.Err = errors.New("mail server sign-in: 535 wrong")
	if resp, body := e.form("/projects/1/alerts/test", nil, "same-origin"); resp.StatusCode != 502 || !strings.Contains(body, "535 wrong") {
		t.Fatal(resp.StatusCode)
	}
	n.Err = nil

	// Without a destination the project says so and offers the field; the settings keep what they do not mention.
	e.form("/audits", url.Values{"url": {"b.example"}}, "same-origin")
	e.work()
	if resp, _ := e.do("POST", "/api/audits/2/monitor", `{"approved":true}`, true); resp.StatusCode != 201 {
		t.Fatal(resp.StatusCode)
	}
	_, body = e.page("/projects/2")
	mustContain(t, body, "nobody is told", "Save and send a test")
	if resp, _ := e.form("/projects/2/alerts", url.Values{"alert_to": {"https://hooks.example.com/SECRET"}}, "same-origin"); resp.StatusCode != 303 || n.To[len(n.To)-1] != "https://hooks.example.com/SECRET" {
		t.Fatal(resp.StatusCode, n.To)
	}
	if _, body = e.page("/projects/2"); !strings.Contains(body, "hooks.example.com") || strings.Contains(body, "SECRET") {
		t.Fatal("the page must name the host only")
	}
	put := func(alerts string) map[string]any {
		_, b := e.do("PUT", "/api/projects/1", strings.Replace(projectJSON, `{"name"`, `{`+alerts+`"name"`, 1), true)
		return b
	}
	if b := put(""); b["alert_email"] != "me@x.com" {
		t.Fatal("an update without alert_email changed it", b)
	}
	if b := put(`"alert_email":"x",`); b["error"] == nil {
		t.Fatal(b)
	}
	if b := put(`"alert_email":"",`); b["alert_email"] != nil {
		t.Fatal(b)
	}
}

func TestEmailNeedsAMailServer(t *testing.T) {
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"mine.example"}}, "same-origin")
	e.work()
	if resp, body := e.do("POST", "/api/audits/1/monitor", `{"alert_to":"me@x.com","approved":true}`, true); resp.StatusCode != 400 || !strings.Contains(e.raw, "not set up") {
		t.Fatal(resp.StatusCode, body)
	}
	if resp, _ := e.do("POST", "/api/audits/1/monitor", `{"alert_to":"https://hooks.example.com/x","approved":true}`, true); resp.StatusCode != 201 {
		t.Fatal(resp.StatusCode)
	}
	if e.do("PUT", "/api/projects/1", strings.Replace(projectJSON, `{"name"`, `{"alert_email":"me@x.com","name"`, 1), true); !strings.Contains(e.raw, "not set up") {
		t.Fatal(e.raw)
	}
}

func TestVisitorAsksForDailyChecks(t *testing.T) {
	n := &testutil.Notifier{}
	e := newAuditEnv(t, func(s *api.Server) {
		s.PublicAudit, s.Notifier, s.MailReady, s.NotifyTo = true, n, true, "https://hooks.example.com/owner"
	})
	resp, _ := e.anon("POST", "/audit", url.Values{"url": {"a.example"}})
	link := resp.Header.Get("Location")
	ask := link + "monitor"
	mine := []string{"Cookie", strings.Split(resp.Header.Get("Set-Cookie"), ";")[0]} // of the browser that started it
	good := url.Values{"email": {"visitor@a.example"}, "note": {"<b>hi</b> <!channel>"}, "mine": {"1"}}
	if resp, _ := e.anon("GET", ask, nil, mine...); resp.StatusCode != 404 {
		t.Fatal("before the report is there:", resp.StatusCode)
	}
	e.work()
	if _, body := e.anon("GET", link, nil, mine...); !strings.Contains(body, `href="`+ask+`"`) || strings.Contains(body, "<form") {
		t.Fatal("the report leads to the request:", body)
	}
	_, body := e.anon("GET", ask, nil, mine...)
	mustContain(t, body, "Daily checks for a.example", "Send the request", "No order is placed")
	for _, bad := range []url.Values{{"email": {"x"}, "mine": {"1"}}, {"email": {"a@x.com, b@x.com"}, "mine": {"1"}}, {"email": {"a@x.com"}}, {"email": {"a@x.com"}, "mine": {"1"}, "note": {strings.Repeat("a", 501)}}} {
		if resp, _ := e.anon("POST", ask, bad, mine...); resp.StatusCode != 400 {
			t.Errorf("%v: %d", bad["email"], resp.StatusCode)
		}
	}
	if resp, _ := e.anon("POST", ask, good, append(mine, "Sec-Fetch-Site", "cross-site")...); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.anon("POST", ask, good, mine...); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	_, body = e.anon("GET", ask, nil, mine...)
	mustContain(t, body, "Your request has arrived", "visitor@a.example")

	// The visitor passes the link on. Whoever opens it reads the report, and neither sees nor changes the request.
	for _, other := range [][]string{nil, {"Cookie", "tagproof_own="}, {"Cookie", "tagproof_own=" + store.NewToken()}} {
		if resp, body := e.anon("GET", link, nil, other...); resp.StatusCode != 200 || !strings.Contains(body, "audit report") || strings.Contains(body, "daily") || strings.Contains(body, "visitor@") {
			t.Fatal("the link shows more than the report:", body)
		}
		for _, method := range []string{"GET", "POST"} {
			form := url.Values{"email": {"thief@b.example"}, "note": {"x"}, "mine": {"1"}}
			if method == "GET" {
				form = nil
			}
			for _, page := range []string{ask, ask + "?change=1"} {
				resp, body := e.anon(method, page, form, other...)
				if resp.StatusCode != 403 || strings.Contains(body, "visitor@") || strings.Contains(body, "channel") || strings.Contains(body, "<textarea") {
					t.Fatal(method, resp.StatusCode, body)
				}
			}
		}
	}
	if a, _ := e.st.GetAudit(context.Background(), 1); a.RequestEmail != "visitor@a.example" || a.RequestNote != "<b>hi</b> <!channel>" {
		t.Fatalf("changed through the link: %+v", a)
	}
	for i := 0; len(n.Kinds()) == 0 && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if k := n.Kinds(); len(k) != 1 || k[0] != "request" || n.To[0] != "https://hooks.example.com/owner" || strings.Contains(n.Events[0].Text, "channel") {
		t.Fatal(k, n.To)
	}
	if ps, _ := e.st.ListProjects(context.Background()); len(ps) != 0 {
		t.Fatal("a request must not start anything")
	}

	// The owner sees it, with the address filled in, and starts the checks.
	_, body = e.page("/audits")
	mustContain(t, body, "wants daily checks", `class="stop-n">1<`)
	_, body = e.page("/audits/1")
	mustContain(t, body, "A visitor asks for daily checks", "&lt;b&gt;hi&lt;/b&gt;", `value="visitor@a.example"`)
	if resp, _ := e.form("/audits/1/monitor", url.Values{"approved": {"1"}, "alert_to": {"visitor@a.example"}}, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if _, body = e.page("/audits"); strings.Contains(body, "stop-n") || strings.Contains(body, "wants daily checks") {
		t.Fatal("still waiting for an answer")
	}
	_, body = e.anon("GET", ask, nil, mine...)
	mustContain(t, body, "Daily checks are on")
	e.anon("POST", ask, url.Values{"email": {"other@a.example"}, "mine": {"1"}}, mine...)
	if a, _ := e.st.GetAudit(context.Background(), 1); a.RequestEmail != "visitor@a.example" || a.Asked() {
		t.Fatalf("%+v", a)
	}
	e.form("/audits/1/request/drop", nil, "same-origin")
	if a, _ := e.st.GetAudit(context.Background(), 1); a.RequestEmail != "" || a.RequestNote != "" {
		t.Fatal("the address is kept")
	}

	// A report the owner shares is not an offer to strangers.
	e.form("/audits", url.Values{"url": {"mine.example"}}, "same-origin")
	e.work()
	e.form("/audits/2/share", url.Values{"on": {"1"}}, "same-origin")
	a, _ := e.st.GetAudit(context.Background(), 2)
	if resp, _ := e.anon("GET", "/r/"+a.ShareToken+"/monitor", nil); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	// Nor is one of a site without tracking.
	e.aud.NoPlan = true
	resp, _ = e.anon("POST", "/audit", url.Values{"url": {"empty.example"}})
	e.work()
	if _, body := e.anon("GET", resp.Header.Get("Location"), nil, "Cookie", strings.Split(resp.Header.Get("Set-Cookie"), ";")[0]); strings.Contains(body, "daily") {
		t.Fatal("nothing to repeat there")
	}
}
