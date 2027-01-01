package api_test

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/pull/fakeapi"
	"tagproof/server/internal/testutil"
)

func newGoogle(t *testing.T, signup, mail bool) (*auditEnv, *fakeapi.API) {
	g := fakeapi.New("UTC")
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	e := newAuditEnv(t, func(s *api.Server) {
		s.SignUp, s.MailReady, s.Notifier = signup, mail, &testutil.Notifier{}
		s.GoogleIn = &pull.GoogleApp{ID: fakeapi.AppID, Secret: fakeapi.AppSecret, Base: srv.URL}
	})
	return e, g
}

// toGoogle presses the button and gives back where Google sends the browser.
func (j *jar) toGoogle(g *fakeapi.API, form url.Values, how string) string {
	j.e.t.Helper()
	_, at := j.want(303, "POST", "/login/google", form)
	back, err := g.Answer(at, how)
	if err != nil {
		j.e.t.Fatal(err)
	}
	return strings.TrimPrefix(back, "https://tp.example.com")
}

// withPassword makes an account that knows nothing of Google.
func withPassword(e *auditEnv, email string) {
	e.t.Helper()
	u, _, err := e.st.SignUp(context.Background(), email, "none yet", "w")
	if err != nil {
		e.t.Fatal(err)
	}
	link, err := e.st.NewReset(context.Background(), u.ID, time.Now().Add(time.Hour))
	if err != nil {
		e.t.Fatal(err)
	}
	person(e).want(303, "POST", "/reset/"+link, url.Values{"password": {goodPassword}})
}

func as(g *fakeapi.API, w fakeapi.Who) { g.Set(func(a *fakeapi.API) { a.Who = w }) }

func TestAnAccountWithGoogle(t *testing.T) {
	e, g := newGoogle(t, true, false)
	ann := person(e)
	body, _ := ann.want(200, "GET", "/signup", nil)
	mustContain(t, body, "Continue with Google", `action="/login/google"`)
	if strings.Contains(body, `name="password"`) || strings.Contains(body, `id="email"`) {
		t.Error("asks for more than Google")
	}
	ann.want(403, "POST", "/signup", ask("ann@gmail.example", "ann.example")) // nothing would prove the address
	back := ann.toGoogle(g, url.Values{}, "allow")
	if _, to := ann.want(303, "GET", back, nil); to != "/start" {
		t.Fatal(to)
	}
	ann.want(200, "GET", "/start", nil)
	body, _ = ann.want(200, "GET", "/account", nil)
	mustContain(t, body, "ann@gmail.example", "You sign in with your Google account", "Type your email address to confirm", "Sign out everywhere else")
	person(e).want(400, "GET", back, nil) // in another browser
	ann.want(400, "GET", back, nil)       // twice

	// The same person again, whose address is another one by now. Where they wanted to go is kept.
	as(g, fakeapi.Who{Subject: "1001", Email: "ann.new@gmail.example"})
	again := person(e)
	if _, to := again.want(303, "GET", again.toGoogle(g, url.Values{"next": {"/account"}}, "allow"), nil); to != "/account" {
		t.Fatal(to)
	}
	body, _ = again.want(200, "GET", "/account", nil)
	mustContain(t, body, "ann@gmail.example")

	// A site typed before is checked at once; an address outside is no place to go on to.
	as(g, fakeapi.Who{Subject: "1002", Email: "bob@gmail.example"})
	bob := person(e)
	if _, to := bob.want(303, "GET", bob.toGoogle(g, url.Values{"url": {"bob.example"}, "next": {"https://evil.example/"}}, "allow"), nil); to != "/audits/1/ready" {
		t.Fatal(to)
	}
	ann.want(404, "GET", "/audits/1", nil)

	// No password opens the account, not an empty one either.
	for _, p := range []string{"", goodPassword} {
		person(e).want(401, "POST", "/login", url.Values{"email": {"bob@gmail.example"}, "password": {p}})
	}
	bob.want(400, "POST", "/account/delete", url.Values{"email": {"ann@gmail.example"}})
	bob.want(400, "POST", "/account/delete", url.Values{"password": {""}})
	e.work()
	bob.want(303, "POST", "/account/delete", url.Values{"email": {"Bob@gmail.example"}})
	if _, err := e.st.UserByGoogle(context.Background(), "1002"); err == nil {
		t.Error("the Google account still opens something")
	}
}

func TestGoogleDoesNotTakeAnAccountThatIsThere(t *testing.T) {
	e, g := newGoogle(t, true, true)
	withPassword(e, "ann@gmail.example")
	ann := person(e)
	body, _ := ann.want(200, "GET", ann.toGoogle(g, nil, "allow"), nil)
	mustContain(t, body, "There is an account for ann@gmail.example already", `value="ann@gmail.example"`)
	if ann.at["tagproof_session"] != "" {
		t.Fatal("signed in without the password")
	}
	body, _ = ann.want(401, "POST", "/login", url.Values{"email": {"ann@gmail.example"}, "password": {"not the right one"}})
	mustContain(t, body, "There is an account for ann@gmail.example already")
	ann.want(303, "POST", "/login", url.Values{"email": {"ann@gmail.example"}, "password": {goodPassword}})
	if u, err := e.st.UserByGoogle(context.Background(), "1001"); err != nil || u.Email != "ann@gmail.example" {
		t.Fatal(u, err)
	}
	next := person(e)
	next.want(303, "GET", next.toGoogle(g, nil, "allow"), nil)
	next.want(200, "GET", "/account", nil)

	// Somebody else's password in the same browser joins nothing.
	as(g, fakeapi.Who{Subject: "1003", Email: "cem@gmail.example"})
	for _, m := range []string{"cem@gmail.example", "dan@dan.example"} {
		withPassword(e, m)
	}
	dan := person(e)
	dan.want(200, "GET", dan.toGoogle(g, nil, "allow"), nil)
	dan.want(303, "POST", "/login", url.Values{"email": {"dan@dan.example"}, "password": {goodPassword}})
	if u, err := e.st.UserByGoogle(context.Background(), "1003"); err == nil {
		t.Fatal("joined to", u.Email)
	}
}

func TestGoogleAnswersThatDoNotCount(t *testing.T) {
	e, g := newGoogle(t, false, false)
	j := person(e)
	body, _ := j.want(400, "GET", j.toGoogle(g, nil, "deny"), nil)
	mustContain(t, body, "You did not go on at Google")
	j.want(400, "GET", "/login/google/back?code=x&state=y", nil)
	body, _ = j.want(403, "GET", j.toGoogle(g, nil, "allow"), nil) // signup is off
	mustContain(t, body, "There is no account for ann@gmail.example here")
	for name, w := range map[string]fakeapi.Who{
		"unconfirmed":     {Subject: "1", Email: "a@x.example", Unconfirmed: true},
		"another app":     {Subject: "1", Email: "a@x.example", Change: func(c map[string]any) { c["aud"] = "other" }},
		"another sign-in": {Subject: "1", Email: "a@x.example", Change: func(c map[string]any) { c["nonce"] = "other" }},
		"another issuer":  {Subject: "1", Email: "a@x.example", Change: func(c map[string]any) { c["iss"] = "https://evil.example" }},
		"too old":         {Subject: "1", Email: "a@x.example", Change: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }},
		"nobody":          {Email: "a@x.example"},
	} {
		as(g, w)
		t.Run(name, func(t *testing.T) { j.want(502, "GET", j.toGoogle(g, nil, "allow"), nil) })
	}
	if yes, _ := e.st.HasUsers(context.Background()); yes {
		t.Fatal("somebody got an account")
	}
	if resp, _ := e.anon("POST", "/login/google", url.Values{}, "Sec-Fetch-Site", "cross-site"); resp.StatusCode != 403 {
		t.Error("another site can begin a sign-in:", resp.StatusCode)
	}
	off := newAuditEnv(t, nil)
	person(off).want(404, "POST", "/login/google", url.Values{})
	person(off).want(404, "GET", "/login/google/back", nil)
}

func TestAnAccountSeesWhatIsLeft(t *testing.T) {
	e, g := newGoogle(t, true, false)
	ann := person(e)
	ann.want(303, "GET", ann.toGoogle(g, nil, "allow"), nil)
	body, _ := ann.want(200, "GET", "/start", nil)
	mustContain(t, body, "5 of 5 audits left")
	for _, site := range []string{"a", "b", "c", "d", "e"} {
		ann.want(303, "POST", "/audits", url.Values{"url": {site + ".example"}, "from": {"start"}})
		e.work()
	}
	body, _ = ann.want(200, "GET", "/audits", nil)
	mustContain(t, body, "No audit left. The next one is free in 24 hours")
	body, _ = ann.want(429, "POST", "/audits", url.Values{"url": {"f.example"}, "from": {"start"}})
	mustContain(t, body, "You have used all 5 audits of the last 24 hours", `value="f.example"`, "What do you want to")
	ann.want(429, "POST", "/audits/1/recheck", nil)
	if _, own := e.page("/start"); strings.Contains(own, "audits left") {
		t.Error("the operator is counted")
	}
}
