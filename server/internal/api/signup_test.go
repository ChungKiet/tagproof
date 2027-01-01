package api_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

const goodPassword = "four plain words here"

func newSignup(t *testing.T, mail bool) (*auditEnv, *testutil.Notifier) {
	n := &testutil.Notifier{}
	return newAuditEnv(t, func(s *api.Server) { s.SignUp, s.MailReady, s.Notifier = true, mail, n }), n
}

// jar is what the browser of one person holds.
type jar struct {
	e  *auditEnv
	at map[string]string
}

func (j *jar) do(method, path string, form url.Values) (*http.Response, string) {
	j.e.t.Helper()
	var all []string
	for k, v := range j.at {
		all = append(all, k+"="+v)
	}
	resp, body := j.e.anon(method, path, form, "Cookie", strings.Join(all, "; "), "Sec-Fetch-Site", "same-origin")
	for _, c := range resp.Cookies() {
		if c.MaxAge < 0 {
			delete(j.at, c.Name)
		} else {
			j.at[c.Name] = c.Value
		}
	}
	return resp, body
}

func person(e *auditEnv) *jar { return &jar{e: e, at: map[string]string{}} }

func (j *jar) want(code int, method, path string, form url.Values) (string, string) {
	j.e.t.Helper()
	resp, body := j.do(method, path, form)
	if resp.StatusCode != code {
		j.e.t.Fatalf("%s %s: %d, want %d\n%s", method, path, resp.StatusCode, code, body)
	}
	return body, resp.Header.Get("Location")
}

func ask(email, site string) url.Values {
	return url.Values{"email": {email}, "url": {site}, "password": {goodPassword}}
}

func TestSignupIsClosedUnlessAsked(t *testing.T) {
	e := newAuditEnv(t, nil)
	for _, path := range []string{"/signup", "/signup/x.y"} {
		person(e).want(404, "GET", path, nil)
		person(e).want(404, "POST", path, ask("a@shop.example", "shop.example"))
	}
	if body, _ := person(e).want(200, "GET", "/login", nil); strings.Contains(body, "/signup") {
		t.Error("the sign-in offers what is closed")
	}
	// Without a token everybody is the operator, so there is nothing to sign up for.
	open := newAuditEnv(t, func(s *api.Server) { s.SignUp, s.Token = true, "" })
	person(open).want(404, "GET", "/signup", nil)
}

func TestSignupWithoutMail(t *testing.T) {
	e, _ := newSignup(t, false)
	ann := person(e)
	body, _ := ann.want(200, "GET", "/signup?url=ann.example", nil)
	mustContain(t, body, `name="password"`, `value="ann.example"`)
	for want, form := range map[string]url.Values{
		"Type one email address":  ask("a@x.example, b@x.example", "ann.example"),
		"private network":         ask("ann@ann.example", "http://127.0.0.1:8080"),
		"Use at least":            {"email": {"ann@ann.example"}, "url": {"ann.example"}, "password": {"short"}},
		"That password is too ea": {"email": {"ann@ann.example"}, "url": {"ann.example"}, "password": {"ann@ann.example"}},
	} {
		if body, _ := ann.want(400, "POST", "/signup", form); !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	_, to := ann.want(303, "POST", "/signup", ask("Ann@ann.example", "ann.example"))
	if to != "/audits/1/ready" {
		t.Fatal(to)
	}
	e.work()
	body, _ = ann.want(200, "GET", "/audits/1", nil)
	mustContain(t, body, "ann.example")

	// The same address again, by somebody who does not know the password.
	eve := person(e)
	body, _ = eve.want(409, "POST", "/signup", ask("ann@ANN.example", "eve.example"))
	mustContain(t, body, "There is an account for this address already")
	if eve.at["tagproof_session"] != "" {
		t.Fatal("signed in as somebody else")
	}

	// Another person sees nothing of it, and neither of them anything of the first workspace.
	bob := person(e)
	bob.want(303, "POST", "/signup", ask("bob@bob.example", "bob.example"))
	bob.want(404, "GET", "/audits/1", nil)
	ann.want(404, "GET", "/audits/2", nil)
	for _, page := range []string{"/server/workspaces", "/server"} {
		if resp, _ := ann.do("GET", page, nil); resp.StatusCode == 200 {
			t.Errorf("a stranger opens %s", page)
		}
	}
	ann.do("POST", "/workspace", url.Values{"id": {"1"}})
	if body, _ := ann.want(200, "GET", "/audits", nil); strings.Contains(body, "bob.example") {
		t.Error("reads the audits of others")
	}
	ws, err := e.st.GetWorkspace(context.Background(), 2)
	if err != nil || ws.Name != "ann.example" || ws.MaxRunning != 1 || ws.MaxWaiting == 0 || ws.MaxDaily != 5 {
		t.Fatalf("%+v %v", ws, err)
	}
	ann.want(303, "GET", "/signup", nil) // is in already
}

var signupLinkRe = regexp.MustCompile(`https://tp\.example\.com(/signup/\S+)`)

func lastMail(t *testing.T, n *testutil.Notifier, count int) (to, text string) {
	t.Helper()
	for range 100 {
		if n.Count() >= count {
			return n.Last()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%d messages, want %d", n.Count(), count)
	return
}

func TestSignupProvesTheAddress(t *testing.T) {
	e, mails := newSignup(t, true)
	ann := person(e)
	body, _ := ann.want(200, "GET", "/signup", nil)
	if strings.Contains(body, `name="password"`) {
		t.Error("asks for a password before the address is proved")
	}
	first, _ := ann.want(200, "POST", "/signup", ask("ann@ann.example", "ann.example"))
	to, text := lastMail(t, mails, 1)
	if to != "mailto:ann@ann.example" {
		t.Fatal(to)
	}
	if yes, _ := e.st.HasUsers(context.Background()); yes || ann.at["tagproof_session"] != "" {
		t.Fatal("an account before the link was opened")
	}
	m := signupLinkRe.FindStringSubmatch(text)
	if m == nil {
		t.Fatal(text)
	}
	link := m[1]
	body, _ = ann.want(200, "GET", link, nil)
	mustContain(t, body, "Choose a password", "ann@ann.example", "ann.example")

	// A link is no use after a change of a single letter.
	for _, bad := range []string{link[:len(link)-2] + "AA", strings.Replace(link, "/signup/e", "/signup/f", 1), "/signup/x.", "/signup/" + strings.Split(strings.TrimPrefix(link, "/signup/"), ".")[0]} {
		person(e).want(410, "GET", bad, nil)
		person(e).want(410, "POST", bad, url.Values{"password": {goodPassword}})
	}
	ann.want(400, "POST", link, url.Values{"password": {"short"}})
	// What the form adds counts for nothing: the address is the one that was proved.
	_, to = ann.want(303, "POST", link, ask("victim@other.example", "other.example"))
	if to != "/audits/1/ready" {
		t.Fatal(to)
	}
	if _, err := e.st.UserByEmail(context.Background(), "victim@other.example"); err == nil {
		t.Fatal("made an account for an address nobody proved")
	}
	person(e).want(410, "POST", link, url.Values{"password": {"another long password"}}) // once

	// Asked for an address that has an account, the page says the same, and the mail helps its owner.
	again, _ := person(e).want(200, "POST", "/signup", ask("ann@ann.example", "ann.example"))
	if again != first {
		t.Error("the page tells who has an account")
	}
	if _, text = lastMail(t, mails, 2); signupLinkRe.MatchString(text) || !strings.Contains(text, "already have a TagProof account") {
		t.Fatal(text)
	}
}

func TestSignupIsNoMailCannon(t *testing.T) {
	e, mails := newSignup(t, true)
	for i := range 5 {
		person(e).want(200, "POST", "/signup", ask("victim@v.example", "v.example"))
		lastMail(t, mails, min(i+1, 3))
	}
	person(e).want(429, "POST", "/signup", ask("other@v.example", "v.example"))
	time.Sleep(100 * time.Millisecond)
	if n := mails.Count(); n != 3 {
		t.Fatalf("%d mails to one address", n)
	}
}

func TestSignupFromAnotherSite(t *testing.T) {
	e, _ := newSignup(t, false)
	if resp, _ := e.anon("POST", "/signup", ask("a@a.example", "a.example"), "Sec-Fetch-Site", "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
}

// Test orders and enquiries arrive at a shop. Somebody nobody knows must not send them, the operator may.
func TestStrangersPlaceNoOrders(t *testing.T) {
	e, _ := newSignup(t, false)
	ann := person(e)
	ann.want(303, "POST", "/signup", ask("ann@ann.example", "ann.example"))
	body, _ := ann.want(200, "GET", "/audits", nil)
	if strings.Contains(body, "test_lead") {
		t.Error("offers a test enquiry")
	}
	ann.want(403, "POST", "/audits", url.Values{"url": {"victim.example"}, "test_lead": {"1"}})
	in := store.In(context.Background(), 2)
	p := &store.Project{Name: "Shop", BaseURL: "https://victim.example", Journeys: "x", Plan: "x"}
	if err := e.st.CreateProject(in, p); err != nil {
		t.Fatal(err)
	}
	ann.want(403, "POST", "/projects/1/scan", url.Values{"order": {"1"}, "order_key": {"0123456789abcdef"}})
	if scans, _ := e.st.ListScans(in, 1, 5); len(scans) != 0 {
		t.Fatal("a scan was queued")
	}
	if resp, body := e.keyed("/api/projects/1/scans", `{"allow_orders":true}`, "0123456789abcdef"); resp.StatusCode != 202 {
		t.Fatal(resp.StatusCode, body)
	}
}

func TestDeleteAccount(t *testing.T) {
	e, _ := newSignup(t, false)
	ctx := context.Background()
	ann, bob := person(e), person(e)
	ann.want(303, "POST", "/signup", ask("ann@ann.example", "ann.example"))
	e.work()
	bob.want(303, "POST", "/signup", ask("bob@bob.example", "bob.example"))
	e.work()
	bye := url.Values{"password": {goodPassword}}

	// Bob is in Ann's workspace too: she cannot leave him without an owner.
	u, _ := e.st.UserByEmail(ctx, "bob@bob.example")
	tok, err := e.st.NewInvite(ctx, 2, u.Email, store.Viewer, "t", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.AcceptInvite(ctx, tok, u, "", ""); err != nil {
		t.Fatal(err)
	}
	body, _ := ann.want(409, "POST", "/account/delete", bye)
	mustContain(t, body, "You are the only owner of ann.example")
	ann.want(400, "POST", "/account/delete", url.Values{"password": {"not the password"}})

	_, to := bob.want(303, "POST", "/account/delete", bye)
	if to != "/login?done=deleted" || bob.at["tagproof_session"] != "" {
		t.Fatal(to, bob.at)
	}
	if _, err := e.st.UserByEmail(ctx, "bob@bob.example"); err == nil {
		t.Error("the account is still there")
	}
	if _, err := e.st.GetWorkspace(ctx, 3); err == nil {
		t.Error("the workspace is still there")
	}
	ann.want(200, "GET", "/audits/1", nil) // hers is untouched
	ann.want(303, "POST", "/account/delete", bye)
	if yes, _ := e.st.HasUsers(ctx); yes {
		t.Error("somebody is left")
	}
	if _, err := e.st.GetWorkspace(ctx, store.FirstWorkspace); err != nil {
		t.Error("the first workspace went too")
	}
}
