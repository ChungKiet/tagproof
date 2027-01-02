package api_test

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/deliver"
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
	// Queued is not sent, and sent is not received: the page says which it is.
	if resp, _ := e.form("/projects/1/alerts/test", nil, "same-origin"); resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/1/messages?done=test-queued" || len(n.To) != 0 {
		t.Fatal(resp.StatusCode, resp.Header, n.To)
	}
	e.form("/projects/1/alerts/test", nil, "same-origin") // pressed twice
	_, body = e.page("/projects/1/messages?done=test-queued")
	mustContain(t, body, "A test message is on its way", "on its way</span>", "waiting to be sent", `name="live-refresh"`)
	if strings.Contains(body, "accepted by the mail server") || strings.Contains(body, "Test message sent") {
		t.Fatal("the page says more than is known")
	}
	testutil.Deliver(t, e.st, n)
	if len(n.To) != 1 || n.To[0] != "mailto:me@x.com" || n.Events[0].Kind != "test" {
		t.Fatal(n.To)
	}
	_, body = e.page("/projects/1/messages")
	mustContain(t, body, "accepted by the mail server just now")
	if strings.Contains(body, `name="live-refresh"`) {
		t.Fatal("nothing is on its way any more")
	}
	n.Err = errors.New("mail server sign-in: 535 wrong")
	e.form("/projects/1/alerts/test", url.Values{"to": {"me@x.com"}}, "same-origin")
	testutil.Deliver(t, e.st, n)
	_, body = e.page("/projects/1/messages")
	mustContain(t, body, "not delivered, given up after 1 try", "535 wrong") // a test is not tried for hours
	_, body = e.page("/projects/1")
	mustContain(t, body, "Alerts do not reach me@x.com.")
	n.Err = nil

	// Without a destination the project says so and offers the field; the settings keep what they do not mention.
	e.form("/audits", url.Values{"url": {"b.example"}}, "same-origin")
	e.work()
	if resp, _ := e.do("POST", "/api/audits/2/monitor", `{"approved":true}`, true); resp.StatusCode != 201 {
		t.Fatal(resp.StatusCode)
	}
	_, body = e.page("/projects/2")
	mustContain(t, body, "Nobody is told.", "Save and send a test")
	if resp, _ := e.form("/projects/2/alerts", url.Values{"alert_to": {"https://hooks.example.com/SECRET"}}, "same-origin"); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if testutil.Deliver(t, e.st, n); n.To[len(n.To)-1] != "https://hooks.example.com/SECRET" {
		t.Fatal(n.To)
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

func TestRecipientsComeAndGo(t *testing.T) {
	n := &testutil.Notifier{}
	e := newAuditEnv(t, func(s *api.Server) { s.MailReady = true })
	id, p := projectWith(t, e.env, `,"alert_email":"ann@x.com"`)
	base := "/projects/" + id
	add := func(to string, code int) string {
		t.Helper()
		resp, body := e.form(base+"/alerts", url.Values{"alert_to": {to}}, "same-origin")
		if resp.StatusCode != code {
			t.Fatal(to, resp.StatusCode, body)
		}
		return body
	}
	add("bob@x.com, ANN@x.com", 303)
	if p().AlertEmail != "ann@x.com, bob@x.com" || p().WebhookURL != "https://hooks.example.com/a" {
		t.Fatalf("%+v", p())
	}
	add("https://hooks.example.com/b", 303) // in the place of the other
	if p().AlertEmail != "ann@x.com, bob@x.com" || p().WebhookURL != "https://hooks.example.com/b" {
		t.Fatalf("%+v", p())
	}
	mustContain(t, add("c@x.com, d@x.com, e@x.com, f@x.com", 400), "5 email addresses at most", `value="c@x.com, d@x.com, e@x.com, f@x.com"`)
	mustContain(t, add("<script>", 400), "is not an email address", "&lt;script&gt;")
	testutil.Deliver(t, e.st, n)

	// One test for one of them.
	n.To = nil
	e.form(base+"/alerts/test", url.Values{"to": {"bob@x.com"}}, "same-origin")
	e.form(base+"/alerts/test", url.Values{"to": {"stranger@x.com"}}, "same-origin")
	if testutil.Deliver(t, e.st, n); len(n.To) != 1 || n.To[0] != "mailto:bob@x.com" {
		t.Fatal(n.To)
	}
	if resp, _ := e.form(base+"/alerts/remove", url.Values{"to": {"bob@x.com"}}, "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	// Taken off while a message waits: it is not sent.
	e.form(base+"/alerts/test", nil, "same-origin")
	e.form(base+"/alerts/remove", url.Values{"to": {"bob@x.com"}}, "same-origin")
	e.form(base+"/alerts/remove", url.Values{"to": {"webhook"}}, "same-origin")
	n.To = nil
	if testutil.Deliver(t, e.st, n); len(n.To) != 1 || n.To[0] != "mailto:ann@x.com" || p().WebhookURL != "" || p().AlertEmail != "ann@x.com" {
		t.Fatal(n.To, p())
	}
	_, body := e.page(base + "/messages")
	mustContain(t, body, "not sent: no longer a recipient of this project")
	e.form(base+"/alerts/remove", url.Values{"to": {"ann@x.com"}}, "same-origin")
	_, body = e.page(base + "/messages")
	mustContain(t, body, "Nobody is told", "A problem is only visible on these pages until you add somebody.")
	if resp, _ := e.form(base+"/alerts/test", nil, "same-origin"); resp.StatusCode != 409 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.do("POST", "/api"+base+"/alerts/test", "", true); resp.StatusCode != 409 {
		t.Fatal(resp.StatusCode)
	}
	add("https://hooks.example.com/c", 303)
	if resp, out := e.do("POST", "/api"+base+"/alerts/test", "", true); resp.StatusCode != 202 || out["state"] != "queued" {
		t.Fatal(resp.StatusCode, out)
	}
}

// The reader of an email ends the messages without an account, and only their own.
func TestAReaderStopsTheMessages(t *testing.T) {
	n := &testutil.Notifier{}
	e := newAuditEnv(t, func(s *api.Server) { s.MailReady = true })
	id, p := projectWith(t, e.env, `,"alert_email":"Ann@x.com, bob@x.com"`)
	base := "/projects/" + id
	send := func() []string {
		t.Helper()
		n.To, n.Events = nil, nil
		e.form(base+"/alerts/test", nil, "same-origin")
		r := &deliver.Runner{Store: e.st, Notifier: n, Log: slog.New(slog.DiscardHandler), PublicURL: "https://tp.example.com"}
		for ok := true; ok; {
			var err error
			if ok, err = r.RunNext(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(n.To)
		return n.To
	}
	if to := send(); len(to) != 3 {
		t.Fatal(to)
	}
	links := map[string]bool{}
	ann := ""
	for _, ev := range n.Events {
		links[ev.StopURL] = true
	}
	if len(links) != 3 || !links[""] { // the webhook has none
		t.Fatal(links)
	}
	ann, err := e.st.StopLink(t.Context(), p().ID, "ann@x.com")
	if err != nil || !links["https://tp.example.com/stop/"+ann] {
		t.Fatal(ann, links, err)
	}

	resp, body := e.anon("GET", "/stop/"+ann, nil)
	mustContain(t, body, "End these messages?", "ann@x.com", "Demo shop")
	if resp.Header.Get("X-Robots-Tag") != "noindex" || strings.Contains(body, "bob@x.com") {
		t.Fatal("the page tells about others, or can be found")
	}
	if len(send()) != 3 {
		t.Fatal("opening the link stopped the messages: mail programs open links by themselves")
	}
	if resp, _ = e.anon("POST", "/stop/"+ann, url.Values{"List-Unsubscribe": {"One-Click"}}); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if to := send(); len(to) != 2 || to[1] != "mailto:bob@x.com" {
		t.Fatal(to)
	}
	_, body = e.anon("GET", "/stop/"+ann, nil)
	mustContain(t, body, "No more messages", "Get them again")
	_, body = e.page(base + "/messages")
	mustContain(t, body, "The owner of this address ended the messages.")

	// The person who runs the checks cannot undo it by taking the address off and on.
	e.form(base+"/alerts/remove", url.Values{"to": {"Ann@x.com"}}, "same-origin")
	if resp, body := e.form(base+"/alerts", url.Values{"alert_to": {"ann@X.com"}}, "same-origin"); resp.StatusCode != 400 || !strings.Contains(body, "stopped these messages") {
		t.Fatal(resp.StatusCode)
	}
	e.do("PUT", "/api"+base, strings.Replace(projectJSON, `{"name"`, `{"alert_email":"ann@x.com, bob@x.com","name"`, 1), true)
	if to := send(); len(to) != 2 {
		t.Fatal(to)
	}
	e.anon("POST", "/stop/"+ann, url.Values{"again": {"1"}})
	if to := send(); len(to) != 3 {
		t.Fatal(to)
	}
	for _, method := range []string{"GET", "POST"} {
		if resp, _ = e.anon(method, "/stop/"+strings.Repeat("0", 40), url.Values{}); resp.StatusCode != 404 {
			t.Fatal(method, resp.StatusCode)
		}
	}
	e.do("DELETE", "/api"+base, "", true)
	if resp, _ = e.anon("GET", "/stop/"+ann, nil); resp.StatusCode != 404 {
		t.Fatal("the link outlives the project:", resp.StatusCode)
	}
}
