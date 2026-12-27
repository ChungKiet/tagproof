package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/vault"
	"tagproof/server/internal/worker"
)

// two is a server for two agencies. North is the first workspace and has nothing; South has one of everything, and
// SOUTH or south.example stands in all of it.
type two struct {
	*auditEnv
	south   int64
	people  map[string]string // "north owner" -> the cookie of their session
	users   map[string]*store.User
	tokens  map[string]string
	ids     map[string]string // the number of South's thing of each kind
	project *store.Project
	share   string
	log     *bytes.Buffer
	mail    *testutil.Notifier
}

func newTwo(t *testing.T, more ...func(*api.Server)) *two {
	t.Helper()
	data, ctx := t.TempDir(), t.Context()
	st, err := store.Open(filepath.Join(data, "tagproof.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := &testutil.Scanner{Results: []*report.Report{testutil.Report(testutil.Issue("a", "missing_event", "error"))}}
	keys, err := vault.Open(data, "")
	if err != nil {
		t.Fatal(err)
	}
	s := &api.Server{Store: st, Scanner: sc, Token: token, PublicURL: "https://tp.example.com", Log: slog.New(slog.NewTextHandler(&out, nil)), Ingest: ingest.NewHub(), DataDir: data, PublicAudit: true, Vault: keys,
		Dial: pull.Dialer{Shopify: "http://127.0.0.1:1", Google: "http://127.0.0.1:1"}.Dial}
	mail := &testutil.Notifier{}
	s.Notifier = mail
	for _, change := range more {
		change(s)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	aud := &testutil.Auditor{}
	w := &worker.Worker{Name: "w", Store: st, Scanner: sc, DataDir: data, Log: log, PublicURL: "https://tp.example.com"}
	e := &two{auditEnv: &auditEnv{&env{t: t, srv: srv, st: st, sc: sc, w: w, data: data}, aud, &auditsvc.Runner{Store: st, Auditor: aud, DataDir: data, Log: log}},
		people: map[string]string{}, users: map[string]*store.User{}, tokens: map[string]string{}, log: &out, mail: mail}

	ws, err := st.CreateWorkspace(ctx, "SOUTH agency")
	if err != nil {
		t.Fatal(err)
	}
	e.south = ws.ID
	for place, id := range map[string]int64{"north": store.FirstWorkspace, "south": ws.ID} {
		for _, role := range store.Roles {
			who := place + " " + string(role)
			mail := string(role) + "@" + place + ".example"
			tok, err := st.NewInvite(ctx, id, mail, role, "test", time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			u, _, err := st.AcceptInvite(ctx, tok, nil, "", "none")
			if err != nil {
				t.Fatal(err)
			}
			session, err := st.NewSession(ctx, u.ID, time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			e.users[who], e.people[who] = u, "tagproof_session=u."+session
			if e.tokens[who], err = st.NewAccessToken(ctx, id, strings.ToUpper(who), role, "test"); err != nil {
				t.Fatal(err)
			}
		}
	}

	// One of everything for South, made the way its people make it.
	mine := e.tokens["south owner"]
	must := func(want int, method, path, body string) {
		t.Helper()
		if resp, got := e.as(mine, method, path, body); resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, got)
		}
	}
	must(202, "POST", "/api/audits", `{"url":"https://south.example"}`)
	e.work()
	must(200, "PUT", "/api/audits/1/share", `{"shared":true}`)
	must(201, "POST", "/api/projects", strings.NewReplacer("Demo shop", "SOUTH shop", "hooks.example.com", "south.example").Replace(projectJSON))
	must(200, "PUT", "/api/projects/1", strings.NewReplacer("Demo shop", "SOUTH shop", "hooks.example.com", "south.example", "name: x", "name: y").Replace(projectJSON)) // a second version
	must(202, "POST", "/api/projects/1/scans", "")
	if ok, err := w.RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, slot := range []string{"orders", "tracked-ga4"} {
		must(200, "PUT", "/api/projects/1/recon/files/"+slot, "order_id,created_at,total,currency\nSOUTH-1,2026-12-01T10:00:00Z,10,USD\n")
	}
	must(202, "POST", "/api/projects/1/recon/runs", "")
	if ok, err := e.runner().RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, of := range []string{"/api/projects/1/incidents/1", "/api/audits/1"} {
		must(200, "PUT", of+"/assignee", `{"email":"analyst@south.example"}`)
		must(200, "POST", of+"/notes", `{"text":"SOUTH private remark"}`)
	}
	must(200, "PUT", "/api/audits/1/approval", `{"approved":true}`)
	if _, err := st.NewInvite(ctx, ws.ID, "waiting@south.example", store.Viewer, "SOUTH", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	in := store.In(ctx, ws.ID)
	if e.project, err = st.GetProject(in, 1); err != nil {
		t.Fatal(err)
	}
	a, err := st.GetAudit(in, 1)
	if err != nil {
		t.Fatal(err)
	}
	e.share = a.ShareToken
	e.ids = map[string]string{"projects": "1", "audits": "1", "scans": "1", "recon-runs": "1"}
	return e
}

// ask opens an address the way a browser does. who is "north owner", "server" or "" for nobody.
func (e *two) ask(who, method, path string, form url.Values, hdr ...string) (*http.Response, string) {
	e.t.Helper()
	var body io.Reader
	if method != "GET" {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	switch who {
	case "":
	case "server":
		req.SetBasicAuth("", token)
	default:
		req.Header.Set("Cookie", e.people[who])
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Add(hdr[i], hdr[i+1])
	}
	return e.send(req)
}

var reWild = regexp.MustCompile(`\{([a-z]+)(\.\.\.)?\}`)

// address fills a pattern in with South's numbers.
func (e *two) address(row api.Row) (method, path string) {
	method, path, _ = strings.Cut(row.Pattern, " ")
	path = strings.ReplaceAll(path, "{$}", "")
	return method, reWild.ReplaceAllStringFunc(path, func(m string) string {
		switch strings.Trim(m, "{.}") {
		case "id":
			return e.ids[row.Kind]
		case "slot":
			return "orders"
		case "file":
			return map[string]string{"audits": "audit.json", "scans": "report.json", "recon-runs": "report.json"}[row.Kind]
		}
		return "1" // versions and messages are counted
	})
}

func southern(body string) bool {
	return strings.Contains(body, "SOUTH") || strings.Contains(body, "south.example")
}

// Every address with a number in it says what the number is of. Without that the gate would look at the workspace of the
// reader instead of at the owner of the thing.
func TestEveryNumberHasAnOwner(t *testing.T) {
	seen := 0
	for _, isAPI := range []bool{false, true} {
		for _, row := range api.Rows(isAPI) {
			if strings.Contains(row.Pattern, "{id}") {
				if seen++; row.Kind == "" {
					t.Errorf("%s: the gate does not know whose this is", row.Pattern)
				}
			}
			if row.Need == "" || row.Need != store.Operator && !row.Need.Member() {
				t.Errorf("%s needs %q, which is no role", row.Pattern, row.Need)
			}
		}
	}
	if seen < 60 {
		t.Fatalf("only %d addresses with a number: the tables are not what the server uses?", seen)
	}
}

// North asks for everything South has, by every address there is: with an account, with an API token, and with South's
// workspace named in the cookie and the header.
func TestNothingOfAnotherWorkspace(t *testing.T) {
	e := newTwo(t)
	before := e.snapshot()
	south := fmt.Sprint(e.south)
	for _, isAPI := range []bool{false, true} {
		for _, row := range api.Rows(isAPI) {
			method, path := e.address(row)
			for _, hdr := range [][]string{nil, {"Cookie", "tagproof_workspace=" + south, "X-TagProof-Workspace", south}} {
				var resp *http.Response
				var body string
				if isAPI {
					resp, body = e.as(e.tokens["north owner"], method, path, "{}", hdr...)
				} else if hdr == nil {
					resp, body = e.ask("north owner", method, path, url.Values{"id": {south}, "name": {"typed"}, "confirm": {"typed"}})
				} else {
					resp, body = e.ask("north owner", method, path, url.Values{"id": {south}}, "Cookie", hdr[1])
				}
				if southern(body) {
					t.Errorf("%s %v shows something of South:\n%.300s", row.Pattern, hdr, body)
				}
				if row.Kind != "" && resp.StatusCode != 404 {
					t.Errorf("%s %v: %d instead of 404", row.Pattern, hdr, resp.StatusCode)
				}
				if strings.Contains(resp.Header.Get("Set-Cookie"), "tagproof_workspace="+south) {
					t.Errorf("%s lets North choose South", row.Pattern)
				}
			}
		}
	}
	if after := e.snapshot(); after != before {
		t.Errorf("South was changed from outside:\n%s\n%s", before, after)
	}
	// The same addresses work for South itself, or the test above proves nothing.
	for _, isAPI := range []bool{false, true} {
		opened := 0
		for _, row := range api.Rows(isAPI) {
			method, path := e.address(row)
			if method != "GET" || row.Kind == "" || row.Need == store.Operator {
				continue
			}
			var resp *http.Response
			if isAPI {
				resp, _ = e.as(e.tokens["south owner"], method, path, "")
			} else {
				resp, _ = e.ask("south owner", method, path, nil)
			}
			if resp.StatusCode < 400 {
				opened++
			} else {
				t.Logf("%s: %d for South too", row.Pattern, resp.StatusCode)
			}
		}
		if opened < 9 {
			t.Errorf("only %d addresses open for South", opened)
		}
	}
}

// snapshot is what South has, as one text.
func (e *two) snapshot() string {
	e.t.Helper()
	in := store.In(context.Background(), e.south)
	p, err1 := e.st.GetProject(in, 1)
	a, err2 := e.st.GetAudit(in, 1)
	scans, err3 := e.st.ListScans(in, 1, 50)
	runs, err4 := e.st.ListReconRuns(in, 1, 50)
	members, err5 := e.st.Members(in, e.south)
	invites, err6 := e.st.Invites(in, e.south)
	tokens, err7 := e.st.AccessTokens(in, e.south)
	history, err8 := e.st.History(in, e.south, 0, 0, 100)
	ws, err9 := e.st.GetWorkspace(in, e.south)
	work, err10 := e.st.WorkOf(in, 0, 0)
	for _, err := range []error{err1, err2, err3, err4, err5, err6, err7, err8, err9, err10} {
		if err != nil {
			e.t.Fatal(err)
		}
	}
	kept, _ := json.Marshal([]any{work[store.Subject{Audit: 1}], work[store.Subject{Project: 1, Topic: e.topic()}], len(work)})
	return fmt.Sprintf("%+v\n%s %s %v\n%d %d %d %d %d %d %+v\n%s %s", *p, a.URL, a.ShareToken, a.ShareUntil, len(scans), len(runs), len(members), len(invites), len(tokens), len(history), *ws, a.ApprovedBy, kept)
}

// topic is what South's problem is known by.
func (e *two) topic() string {
	x, err := e.st.GetIncident(context.Background(), 1, 1)
	if err != nil {
		e.t.Fatal(err)
	}
	return x.Fingerprint
}

// A thing that belongs to somebody else and a thing that does not exist look the same.
func TestOthersLookLikeNothing(t *testing.T) {
	e := newTwo(t)
	for _, kind := range []string{"projects", "audits", "scans"} {
		r1, theirs := e.as(e.tokens["north owner"], "GET", "/api/"+kind+"/1", "")
		r2, nothing := e.as(e.tokens["north owner"], "GET", "/api/"+kind+"/999", "")
		if r1.StatusCode != r2.StatusCode || theirs != nothing {
			t.Errorf("%s: %d %q and %d %q", kind, r1.StatusCode, theirs, r2.StatusCode, nothing)
		}
	}
}

// Each role is refused everything the table says it may not do, on pages and in the API, and nothing happens.
func TestRolesAreRefusedOnTheServer(t *testing.T) {
	e := newTwo(t)
	before := e.snapshot()
	refused := 0
	for _, isAPI := range []bool{false, true} {
		for _, row := range api.Rows(isAPI) {
			method, path := e.address(row)
			for _, role := range store.Roles {
				call := func() int {
					var resp *http.Response
					if isAPI {
						resp, _ = e.as(e.tokens["south "+string(role)], method, path, "{}")
					} else {
						resp, _ = e.ask("south "+string(role), method, path, nil)
					}
					return resp.StatusCode
				}
				if !role.Can(row.Need) {
					if refused++; call() != 403 {
						t.Errorf("%s as %s: %d instead of 403", row.Pattern, role, call())
					}
				} else if method == "GET" {
					if code := call(); code == 403 || code >= 500 {
						t.Errorf("%s as %s: %d", row.Pattern, role, code)
					}
				}
			}
			if isAPI {
				if resp, _ := e.as("", method, path, "{}"); resp.StatusCode != 401 {
					t.Errorf("%s without a token: %d", row.Pattern, resp.StatusCode)
				}
			} else if resp, body := e.ask("", method, path, nil); resp.StatusCode != 303 && resp.StatusCode != 401 || southern(body) {
				t.Errorf("%s without signing in: %d", row.Pattern, resp.StatusCode)
			}
		}
	}
	if refused < 100 {
		t.Errorf("only %d refusals tried", refused)
	}
	if after := e.snapshot(); after != before {
		t.Errorf("changed by somebody who may not:\n%s\n%s", before, after)
	}
}

// A page offers nobody a link or a form that would be refused.
func TestPagesOfferOnlyWhatIsAllowed(t *testing.T) {
	e := newTwo(t)
	links := regexp.MustCompile(`<a [^>]*href="(/[^"#]*)`)
	forms := regexp.MustCompile(`<form\b([^>]*)>`)
	action := regexp.MustCompile(`action="([^"]*)"`)
	inside := regexp.MustCompile(`href="#([^"]+)"|<button\b[^>]*\bform="([^"]+)"`)
	pages := []string{"/", "/audits", "/about", "/audits/1", "/projects/1", "/projects/1/baseline", "/projects/1/problems", "/problems", "/scans/1", "/projects/1/recon", "/recon-runs/1", "/account"}
	for _, role := range []store.Role{store.Viewer, store.Analyst} {
		who := "south " + string(role)
		for _, page := range pages {
			resp, body := e.ask(who, "GET", page, nil)
			if resp.StatusCode != 200 {
				t.Errorf("%s as %s: %d", page, role, resp.StatusCode)
				continue
			}
			for _, m := range links.FindAllStringSubmatch(body, -1) {
				if resp, _ := e.ask(who, "GET", strings.ReplaceAll(m[1], "&amp;", "&"), nil); resp.StatusCode == 403 {
					t.Errorf("%s offers a %s the link %s", page, role, m[1])
				}
			}
			for _, m := range forms.FindAllStringSubmatch(body, -1) {
				to := page
				if a := action.FindStringSubmatch(m[1]); a != nil && a[1] != "" {
					to = a[1]
				}
				if strings.Contains(m[1], `method="post"`) && role == store.Viewer && to != "/logout" && to != "/theme" && to != "/workspace" && !strings.HasPrefix(to, "/account") {
					t.Errorf("%s offers a viewer the form for %s", page, to)
				}
			}
			// Nor a button or a jump to a part of the page that was taken out.
			for _, m := range inside.FindAllStringSubmatch(body, -1) {
				if !strings.Contains(body, ` id="`+m[1]+m[2]+`"`) {
					t.Errorf("%s offers a %s something that leads to #%s, which is not there", page, role, m[1]+m[2])
				}
			}
			if hollow := regexp.MustCompile(`<section[^>]*>\s*</section>`).FindString(body); hollow != "" {
				t.Errorf("%s shows a %s an empty box: %s", page, role, hollow)
			}
			for _, secret := range []string{"/hooks/deploy/", "/ingest/", "south.example/a", e.share, "private", "Approved by"} {
				if role == store.Viewer && strings.Contains(body, secret) {
					t.Errorf("%s shows a viewer %q", page, secret)
				}
			}
		}
	}
	// The API keeps the same things back.
	for _, path := range []string{"/api/projects", "/api/projects/1", "/api/audits", "/api/audits/1", "/api/incidents", "/api/projects/1/incidents"} {
		_, body := e.as(e.tokens["south viewer"], "GET", path, "")
		for _, secret := range []string{e.project.DeployToken, "hooks/deploy", "south.example/a", e.share, "private remark", "assignee", "approved_by"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s shows a viewer %q", path, secret)
			}
		}
	}
}

// What was taken away counts from the next request on, without anybody signing out.
func TestTakenAwayCountsAtOnce(t *testing.T) {
	e := newTwo(t)
	ctx, who, u := t.Context(), "south analyst", e.users["south analyst"]
	open := func(method, path string) int {
		resp, _ := e.ask(who, method, path, nil)
		return resp.StatusCode
	}
	if open("GET", "/projects/1/settings") != 200 {
		t.Fatal("an analyst cannot open the settings")
	}
	if err := e.st.SetRole(ctx, e.south, u.ID, store.Viewer); err != nil {
		t.Fatal(err)
	}
	if a, b := open("GET", "/projects/1/settings"), open("GET", "/projects/1"); a != 403 || b != 200 {
		t.Errorf("as a viewer now: settings %d, project %d", a, b)
	}
	// Removed by an owner, on the page.
	if resp, _ := e.ask("south owner", "POST", "/team/role", url.Values{"id": {fmt.Sprint(u.ID)}, "remove": {"1"}}); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	for _, p := range []string{"/", "/projects/1", "/scans/1/files/report.json", "/audits/1/files/audit.json"} {
		if resp, body := e.ask(who, "GET", p, nil); resp.StatusCode != 303 && resp.StatusCode != 404 || southern(body) {
			t.Errorf("%s after the removal: %d", p, resp.StatusCode)
		}
	}

	// An API token stops with the click that deletes it, a share link too.
	tokens, _ := e.st.AccessTokens(ctx, e.south)
	for _, tok := range tokens {
		if resp, _ := e.ask("south owner", "POST", "/team/tokens/drop", url.Values{"id": {fmt.Sprint(tok.ID)}}); resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode)
		}
	}
	if resp, _ := e.as(e.tokens["south owner"], "GET", "/api/projects", ""); resp.StatusCode != 401 {
		t.Errorf("a deleted token: %d", resp.StatusCode)
	}
	if resp, _ := e.anon("GET", "/r/"+e.share+"/", nil); resp.StatusCode != 200 {
		t.Fatal("the share link does not work", resp.StatusCode)
	}
	e.ask("south owner", "POST", "/audits/1/share", url.Values{"on": {"0"}})
	if resp, _ := e.anon("GET", "/r/"+e.share+"/", nil); resp.StatusCode != 404 && resp.StatusCode != 410 {
		t.Errorf("the share link after it was turned off: %d", resp.StatusCode)
	}

	// The last owner cannot leave the workspace without one.
	me := url.Values{"id": {fmt.Sprint(e.users["south owner"].ID)}, "role": {"viewer"}}
	if resp, body := e.ask("south owner", "POST", "/team/role", me); resp.StatusCode != 409 || !strings.Contains(body, "needs an owner") {
		t.Errorf("the last owner: %d", resp.StatusCode)
	}
	// Somebody of North cannot be changed from South.
	other := url.Values{"id": {fmt.Sprint(e.users["north viewer"].ID)}, "remove": {"1"}}
	if resp, _ := e.ask("south owner", "POST", "/team/role", other); resp.StatusCode != 404 {
		t.Errorf("a member of North removed from South: %d", resp.StatusCode)
	}
	if role, _ := e.st.RoleIn(ctx, store.FirstWorkspace, e.users["north viewer"].ID); role != store.Viewer {
		t.Error("the member of North is gone")
	}
}

// What comes in from outside reaches the workspace whose secret it carries, and nobody else's.
func TestHooksAndLinksStayInTheirWorkspace(t *testing.T) {
	e := newTwo(t)
	ctx := t.Context()
	north := e.tokens["north owner"]
	if resp, body := e.as(north, "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "North shop", 1)); resp.StatusCode != 201 {
		t.Fatal(body)
	}
	if err := e.st.SetSetting(store.In(ctx, store.FirstWorkspace), "brand_name", "Northern Lights"); err != nil {
		t.Fatal(err)
	}
	if resp, body := e.anon("POST", "/hooks/deploy/"+e.project.DeployToken, nil); resp.StatusCode >= 300 {
		t.Fatal(resp.StatusCode, body)
	}
	if scans, _ := e.st.ListScans(store.In(ctx, store.FirstWorkspace), 2, 10); len(scans) != 0 {
		t.Error("the hook of South started a scan of North")
	}
	if scans, _ := e.st.ListScans(store.In(ctx, e.south), 1, 10); len(scans) != 2 {
		t.Errorf("%d scans of South instead of 2", len(scans))
	}
	if _, body := e.anon("GET", "/r/"+e.share+"/", nil); strings.Contains(body, "Northern Lights") {
		t.Error("the report of South carries the name of North")
	}
	// The history of each names only its own.
	resp, body := e.ask("north owner", "GET", "/team", nil)
	if resp.StatusCode != 200 || southern(body) || !strings.Contains(body, "created a project") {
		t.Errorf("history of North: %d", resp.StatusCode)
	}
	if _, body = e.ask("south owner", "GET", "/team", nil); !strings.Contains(body, "started a scan") || !strings.Contains(body, "shared the report until") || strings.Contains(body, "north.example") {
		t.Error("history of South is not its own")
	}
	// The same name may exist in both.
	if resp, body := e.as(north, "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "SOUTH shop", 1)); resp.StatusCode != 201 {
		t.Errorf("North learns which names South uses: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(e.log.String(), e.project.DeployToken) || strings.Contains(e.log.String(), e.share) {
		t.Error("a secret stands in the log")
	}
}

// Everything somebody does with an account, through the pages.
func TestAnAccountFromInvitationToTheEnd(t *testing.T) {
	e := newTwo(t)
	ctx := t.Context()
	link := func(body, kind string) string {
		m := regexp.MustCompile(`https://tp\.example\.com(/` + kind + `/[A-Za-z0-9_-]+)`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no link for %s in\n%.500s", kind, body)
		}
		return m[1]
	}
	cookie := func(resp *http.Response) string {
		for _, c := range resp.Cookies() {
			if c.Name == "tagproof_session" {
				if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
					t.Errorf("the cookie is not guarded: %+v", c)
				}
				return c.Name + "=" + c.Value
			}
		}
		t.Fatal("nobody was signed in")
		return ""
	}
	const mail, pass = "new@south.example", "four words in a row"

	_, body := e.ask("south owner", "POST", "/team/invite", url.Values{"email": {"New@South.example"}, "role": {"analyst"}})
	first := link(body, "invite")
	_, body = e.ask("south owner", "POST", "/team/invite", url.Values{"email": {mail}, "role": {"viewer"}})
	invite := link(body, "invite")
	if resp, _ := e.anon("GET", first, nil); resp.StatusCode != 410 {
		t.Errorf("an invitation that was replaced: %d", resp.StatusCode)
	}
	_, body = e.anon("GET", invite, nil)
	mustContain(t, body, "Join SOUTH agency", "read projects, audits and reports", `autocomplete="new-password"`)
	for bad, says := range map[string]string{"short": "Use at least 10", mail: "too easy", "aaaaaaaaaaaa": "too easy"} {
		if resp, body := e.anon("POST", invite, url.Values{"password": {bad}}); resp.StatusCode != 400 || !strings.Contains(body, says) {
			t.Errorf("password %q: %d", bad, resp.StatusCode)
		}
	}
	resp, _ := e.anon("POST", invite, url.Values{"password": {pass}, "name": {"  New   Person "}})
	if resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	e.people["new"] = cookie(resp)
	resp, body = e.ask("new", "GET", "/", nil)
	mustContain(t, body, "SOUTH shop")
	if resp, _ := e.anon("GET", invite, nil); resp.StatusCode != 410 {
		t.Errorf("an invitation used twice: %d", resp.StatusCode)
	}
	if strings.Contains(e.onDisk(), pass) || strings.Contains(e.onDisk(), strings.Split(e.people["new"], "u.")[1]) {
		t.Error("the password or the session stands in the database as it is")
	}

	// In a second workspace with the same account: only signed in.
	tok, err := e.st.NewInvite(ctx, store.FirstWorkspace, mail, store.Owner, "North", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, body := e.anon("POST", "/invite/"+tok, url.Values{"password": {"another long password"}}); !strings.Contains(body, "has an account here") {
		t.Error("an invitation can be taken over by whoever has the link")
	}
	if resp, _ := e.ask("new", "POST", "/invite/"+tok, nil); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.ask("new", "GET", "/team", nil, "Cookie", "tagproof_workspace=1"); resp.StatusCode != 200 {
		t.Errorf("owner of North: %d", resp.StatusCode)
	}
	if resp, _ := e.ask("new", "GET", "/team", nil, "Cookie", fmt.Sprintf("tagproof_workspace=%d", e.south)); resp.StatusCode != 403 {
		t.Errorf("a viewer of South on the page of its team: %d", resp.StatusCode)
	}

	// Another device; a new password ends it.
	login := func(password string) *http.Response {
		resp, _ := e.anon("POST", "/login", url.Values{"email": {mail}, "password": {password}, "keep": {"1"}})
		return resp
	}
	e.people["phone"] = cookie(login(pass))
	if resp, _ := e.ask("new", "POST", "/account/password", url.Values{"old": {"wrong"}, "password": {"even longer words"}}); resp.StatusCode != 400 {
		t.Errorf("changed without the old password: %d", resp.StatusCode)
	}
	resp, _ = e.ask("new", "POST", "/account/password", url.Values{"old": {pass}, "password": {"even longer words"}})
	e.people["new"] = cookie(resp)
	if a, _ := e.ask("phone", "GET", "/", nil); a.StatusCode != 303 {
		t.Errorf("the other device after a new password: %d", a.StatusCode)
	}
	if login(pass).StatusCode != 401 || login("even longer words").StatusCode != 303 {
		t.Error("the old password works, or the new one does not")
	}

	// Lost it: the operator makes a link, an owner cannot.
	u, _ := e.st.UserByEmail(ctx, mail)
	id := url.Values{"id": {fmt.Sprint(u.ID)}}
	if resp, _ := e.ask("south owner", "POST", "/server/workspaces/reset", id); resp.StatusCode != 403 {
		t.Errorf("an owner made a link for a password: %d", resp.StatusCode)
	}
	_, body = e.ask("server", "POST", "/server/workspaces/reset", id)
	reset := link(body, "reset")
	resp, _ = e.anon("POST", reset, url.Values{"password": {"found it again now"}})
	e.people["phone"] = cookie(resp)
	if a, _ := e.ask("new", "GET", "/", nil); a.StatusCode != 303 {
		t.Errorf("signed in before the reset, still in: %d", a.StatusCode)
	}
	if resp, _ := e.anon("GET", reset, nil); resp.StatusCode != 410 {
		t.Errorf("a link for a password used twice: %d", resp.StatusCode)
	}

	// Signing out ends the session itself, not only the cookie.
	e.ask("phone", "POST", "/logout", nil)
	if a, _ := e.ask("phone", "GET", "/", nil); a.StatusCode != 303 {
		t.Errorf("a cookie kept after signing out: %d", a.StatusCode)
	}

	// Guessing is slowed down for the address, wherever it comes from.
	for range 5 {
		login("a wrong password")
	}
	if resp := login("found it again now"); resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("after five wrong tries: %d", resp.StatusCode)
	}
}

func TestSessionsEnd(t *testing.T) {
	e := newTwo(t)
	ctx, u := t.Context(), e.users["south viewer"]
	old, err := e.st.NewSession(ctx, u.ID, time.Now().Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"old": "u." + old, "made up": "u.AAAAAAAAAAAAAAAAAAAAAAAA", "empty": "u.", "a date": "u.99999999999.abc"} {
		e.people[name] = "tagproof_session=" + value
		if resp, _ := e.ask(name, "GET", "/projects/1", nil); resp.StatusCode != 303 {
			t.Errorf("session %s: %d", name, resp.StatusCode)
		}
	}
}

// Nobody finds out from outside who has an account.
func TestNoAnswerTellsWhoHasAnAccount(t *testing.T) {
	e := newTwo(t)
	var said []string
	for _, mail := range []string{"viewer@south.example", "nobody@south.example"} {
		_, body := e.anon("POST", "/login", url.Values{"email": {mail}, "password": {"not the password"}})
		_, forgot := e.anon("POST", "/forgot", url.Values{"email": {mail}})
		said = append(said, regexp.MustCompile(`\d (attempt)`).ReplaceAllString(strings.ReplaceAll(body+forgot, mail, "X"), "$1"))
	}
	if said[0] != said[1] {
		t.Error("the answers differ")
	}
}

// Without any account a server works as it did before there were accounts.
func TestOneWorkspaceWithoutAccounts(t *testing.T) {
	e := newEnv(t)
	e.create()
	_, body := e.page("/")
	mustContain(t, body, "Demo shop")
	for _, not := range []string{"wsbar", "Your account"} {
		if strings.Contains(body, not) {
			t.Errorf("a server with one workspace shows %q", not)
		}
	}
	if resp, _ := e.page("/team"); resp.StatusCode != 200 {
		t.Error(resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/login", nil)
	if _, body := e.send(req); strings.Contains(body, `name="email"`) || !strings.Contains(body, `name="token"`) {
		t.Error("the sign-in asks for an address nobody has")
	}
}
