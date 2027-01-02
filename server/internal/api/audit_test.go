package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagproof/server/internal/api"
	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/testutil"
)

type auditEnv struct {
	*env
	aud *testutil.Auditor
	run *auditsvc.Runner
}

func newAuditEnv(t *testing.T, change func(*api.Server)) *auditEnv {
	st := testutil.OpenStore(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	data := t.TempDir()
	sc := &testutil.Scanner{}
	s := &api.Server{Store: st, Scanner: sc, Token: token, PublicURL: "https://tp.example.com", Log: log, DataDir: data}
	if change != nil {
		change(s)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	aud := &testutil.Auditor{}
	return &auditEnv{&env{t: t, srv: srv, st: st, sc: sc, data: data}, aud, &auditsvc.Runner{Store: st, Auditor: aud, DataDir: data, Log: log}}
}

func (e *auditEnv) work() {
	e.t.Helper()
	if ok, err := e.run.RunNext(context.Background()); !ok || err != nil {
		e.t.Fatal(ok, err)
	}
}

// anon sends a request without any sign-in.
func (e *auditEnv) anon(method, path string, form url.Values, hdr ...string) (*http.Response, string) {
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(form.Encode()))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return e.send(req)
}

func mustContain(t *testing.T, body string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(body, p) {
			t.Errorf("page lacks %q", p)
		}
	}
}

func TestAuditFromTheUI(t *testing.T) {
	e := newAuditEnv(t, nil)
	_, home := e.page("/")
	mustContain(t, home, "Check your first shop", `action="/audits"`)

	for _, bad := range []string{"", "not a site", "ftp://x.com", "https://user:pw@x.com", "localhost:3000", "http://10.0.0.5/", "http://[::1]/", "169.254.169.254", "shop"} {
		if resp, _ := e.form("/audits", url.Values{"url": {bad}}, "same-origin"); resp.StatusCode != 400 {
			t.Errorf("%q: %d, want 400", bad, resp.StatusCode)
		}
	}
	if resp, _ := e.form("/audits", url.Values{"url": {"shop.example.com"}}, "cross-site"); resp.StatusCode != 403 {
		t.Fatalf("cross-site post: %d", resp.StatusCode)
	}
	resp, _ := e.form("/audits", url.Values{"url": {" Mine.example "}}, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/audits/1" {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	_, body := e.page("/audits/1")
	mustContain(t, body, `http-equiv="refresh"`, "Starting in a moment")
	if a, _ := e.st.GetAudit(context.Background(), 1); a.URL != "https://mine.example" {
		t.Fatalf("address: %q", a.URL)
	}

	e.work()
	_, body = e.page("/audits/1")
	mustContain(t, body, "1 problem to fix", "Google Analytics runs before consent", "Cookie consent", "Check daily", "Create a share link", "Payment was not tested.", "1 problem to fix", "1 point needs a look", "Look in GA4 first", "From a click to an enquiry", "No tool was told", "&lt;b&gt;fix&lt;/b&gt;", "Shopify")
	if strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("a finished audit must not refresh")
	}
	_, list := e.page("/audits")
	mustContain(t, list, "mine.example", "1 to fix")

	a1, err := e.st.GetAudit(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a1.ReportDir, "verification.html"), []byte("worksheet"), 0600); err != nil {
		t.Fatal(err)
	}
	_, page := e.page("/audits/1")
	mustContain(t, page, "Fix verification")
	resp, body = e.page("/audits/1/files/verification.html")
	if body != "worksheet" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal(resp.StatusCode, body)
	}
	resp, body = e.page("/audits/1/files/audit.html")
	if resp.StatusCode != 200 || body != "<html>audit report<footer></footer></html>" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal(resp.StatusCode, body)
	}
	if resp, _ = e.page("/audits/1/files/audit.pdf"); resp.Header.Get("Content-Disposition") != `attachment; filename="tracking-audit-mine.example.pdf"` {
		t.Fatal(resp.Header.Get("Content-Disposition"))
	}
	for _, f := range []string{"..%2f..%2ftest.db", "screenshots", "other.txt"} {
		if resp, _ := e.page("/audits/1/files/" + f); resp.StatusCode != 404 {
			t.Errorf("%s: %d", f, resp.StatusCode)
		}
	}
	if resp, _ := e.anon("GET", "/audits/1", nil); resp.StatusCode != 303 {
		t.Fatal("audits need sign-in")
	}
}

// A visitor audits an address with a key in it and passes the report on: whoever opens it does not get the key.
func TestSharedPageHidesKeysOfTheAddress(t *testing.T) {
	e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit = true })
	e.anon("POST", "/audit", url.Values{"url": {"https://a.example/start?lang=en&access_token=SEEDKEY1&ref=anna%40seed.example"}, "product": {"https://a.example/p/1?variant=2&key=SEEDKEY2"}})
	e.work()
	a, err := e.st.GetAudit(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	_, body := e.anon("GET", "/r/"+a.ShareToken+"/", nil)
	mustContain(t, body, "https%3A%2F%2Fa.example%2Fstart%3Flang%3Den&amp;", "variant%3D2")
	for _, p := range []string{"/r/" + a.ShareToken + "/", "/r/" + a.ShareToken + "/monitor"} {
		if _, body := e.anon("GET", p, nil); strings.Contains(body, "SEEDKEY") || strings.Contains(body, "seed.example") {
			t.Errorf("%s shows the key: %s", p, body)
		}
	}
}

func TestSharedReportOmitsOldPictures(t *testing.T) {
	for _, public := range []bool{false, true} {
		e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit = public })
		if public {
			e.anon("POST", "/audit", url.Values{"url": {"shop.example"}})
		} else {
			e.form("/audits", url.Values{"url": {"shop.example"}}, "")
		}
		e.work()
		if !public {
			e.form("/audits/1/share", url.Values{"on": {"1"}}, "same-origin")
		}
		a, err := e.st.GetAudit(context.Background(), 1)
		if err != nil || a.ShareToken == "" {
			t.Fatalf("no shared audit: %v", err)
		}
		file := filepath.Join(a.ReportDir, "audit.html")
		page := `<html><div class="brand"><img src="data:image/png;base64,LOGO"></div><header></header><section class="visits"><img src="data:image/jpeg;base64,SECRET" alt="" loading="lazy">Visit one<img src="data:image/png;base64,SECRET"></section><figure class="shot"><img src="data:image/png;base64,SECRET"><figcaption>A caption without its picture</figcaption></figure><footer></footer></html>`
		if err := os.WriteFile(file, []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
		resp, body := e.anon("GET", "/r/"+a.ShareToken+"/", nil)
		if resp.StatusCode != 200 || strings.Contains(body, "SECRET") || strings.Contains(body, "A caption") {
			t.Fatal("shared page must omit screenshot bytes", resp.StatusCode)
		}
		mustContain(t, body, "LOGO", "Visit one")
		if raw, err := os.ReadFile(file); err != nil || string(raw) != page {
			t.Fatal("original report changed")
		}
	}
}

func TestAuditShareLink(t *testing.T) {
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"mine.example"}}, "")
	e.work()
	e.form("/audits/1/share", url.Values{"on": {"1"}}, "same-origin")
	a, _ := e.st.GetAudit(context.Background(), 1)
	link := "/r/" + a.ShareToken + "/"
	_, page := e.page("/audits/1")
	mustContain(t, page, "https://tp.example.com"+link)
	resp, body := e.anon("GET", link, nil)
	if resp.StatusCode != 200 || body != "<html>audit report<footer></footer></html>" || resp.Header.Get("X-Robots-Tag") != "noindex" {
		t.Fatal(resp.StatusCode, body)
	}
	if resp, _ := e.anon("GET", strings.TrimSuffix(link, "/"), nil); resp.Header.Get("Location") != link {
		t.Fatal("the link must work without the last slash:", resp.Header.Get("Location"))
	}
	if resp, _ := e.anon("GET", link+"summary.pdf", nil); resp.StatusCode != 200 || resp.Header.Get("Content-Disposition") != `attachment; filename="tracking-summary-mine.example.pdf"` {
		t.Error(resp.StatusCode, resp.Header)
	}
	if resp, _ := e.anon("GET", link+"audit.pdf", nil); resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	for _, p := range []string{link + "audit.json", link + "audit.log", "/r/wrong/"} {
		if resp, _ := e.anon("GET", p, nil); resp.StatusCode == 200 {
			t.Errorf("%s is readable without signing in", p)
		}
	}
	e.form("/audits/1/share", url.Values{}, "same-origin")
	if resp, _ := e.anon("GET", link, nil); resp.StatusCode != 404 {
		t.Fatal("the link still works after turning it off")
	}
}

func TestAuditToDailyProject(t *testing.T) {
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"www.mine.example"}}, "")
	if resp, _ := e.form("/audits/1/monitor", url.Values{"approved": {"1"}}, "same-origin"); resp.StatusCode != 409 {
		t.Fatalf("monitor before the end: %d", resp.StatusCode)
	}
	e.work()
	resp, _ := e.form("/audits/1/monitor", url.Values{"approved": {"1"}}, "same-origin")
	if resp.StatusCode != 303 || !strings.HasPrefix(resp.Header.Get("Location"), "/projects/1") {
		t.Fatal(resp.StatusCode, resp.Header.Get("Location"))
	}
	p, err := e.st.GetProject(context.Background(), 1)
	if err != nil || p.Name != "mine.example" || p.Schedule != "0 6 * * *" || p.NextRunAt == nil || !strings.Contains(p.Journeys, "Shop") {
		t.Fatalf("%+v %v", p, err)
	}
	if scans, _ := e.st.ListScans(context.Background(), 1, 5); len(scans) != 1 {
		t.Fatal("the first scan should start at once")
	}
	// Twice: the same project. A second audit of the site: another project with its own name.
	if resp, _ := e.form("/audits/1/monitor", url.Values{"approved": {"1"}}, "same-origin"); !strings.HasPrefix(resp.Header.Get("Location"), "/projects/1") {
		t.Fatal(resp.Header.Get("Location"))
	}
	e.form("/audits", url.Values{"url": {"www.mine.example"}}, "")
	e.work()
	e.form("/audits/2/monitor", url.Values{"approved": {"1"}}, "same-origin")
	if p, err := e.st.GetProject(context.Background(), 2); err != nil || p.Name != "mine.example (audit 2)" {
		t.Fatalf("%+v %v", p, err)
	}
	// Deleting the project keeps the audit.
	if err := e.st.DeleteProject(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	if _, body := e.page("/audits/1"); !strings.Contains(body, "Check daily") {
		t.Fatal("the daily check should be offered again")
	}

	e.aud.NoPlan = true
	e.form("/audits", url.Values{"url": {"bare.example"}}, "")
	e.work()
	_, body := e.page("/audits/3")
	mustContain(t, body, "nothing to repeat")
	if resp, _ := e.form("/audits/3/monitor", url.Values{"approved": {"1"}}, "same-origin"); resp.StatusCode != 409 {
		t.Fatal(resp.StatusCode)
	}
}

func TestAuditAPI(t *testing.T) {
	e := newAuditEnv(t, nil)
	if resp, _ := e.do("POST", "/api/audits", `{"url":"mine.example"}`, false); resp.StatusCode != 401 {
		t.Fatal(resp.StatusCode)
	}
	if resp, b := e.do("POST", "/api/audits", `{"url":"http://127.0.0.1"}`, true); resp.StatusCode != 400 || b["error"] == nil {
		t.Fatal(resp.StatusCode, b)
	}
	if resp, b := e.do("POST", "/api/audits", `{"url":"mine.example"}`, true); resp.StatusCode != 202 || b["status"] != "queued" || b["page_url"] != "https://tp.example.com/audits/1" {
		t.Fatal(resp.StatusCode, b)
	}
	if resp, _ := e.do("POST", "/api/audits", `{"url":"mine.example"}`, true); resp.StatusCode != 200 {
		t.Fatal("waiting already: 200")
	}
	e.work()
	_, b := e.do("GET", "/api/audits/1", "", true)
	if b["status"] != "done" || len(b["findings"].([]any)) != 2 || b["can_monitor"] != true || b["platform"] != "Shopify" || b["share_url"] != nil {
		t.Fatal(b)
	}
	_, b = e.do("PUT", "/api/audits/1/share", `{"shared":true}`, true)
	first := b["share_url"]
	if _, b = e.do("PUT", "/api/audits/1/share", `{"shared":true}`, true); first == nil || b["share_url"] != first {
		t.Fatal("asking twice must keep the link:", first, b["share_url"])
	}
	// The same rule as on the web page: somebody has to have read the report.
	for _, body := range []string{"", `{"approved":false}`} {
		if resp, _ := e.do("POST", "/api/audits/1/monitor", body, true); resp.StatusCode != 400 || !strings.Contains(e.raw, "Read the report first") {
			t.Fatal(resp.StatusCode, e.raw)
		}
	}
	if resp, b := e.do("POST", "/api/audits/1/monitor", `{"approved":true}`, true); resp.StatusCode != 201 || !strings.Contains(fmt.Sprint(b["deploy_url"]), "/hooks/deploy/") {
		t.Fatal(resp.StatusCode, b)
	}
	if e.do("GET", "/api/projects/1/scans", "", true); !strings.Contains(e.raw, `"trigger":"manual"`) && !strings.Contains(e.raw, `"trigger": "manual"`) {
		t.Fatal("the daily check starts with a scan now, as on the web page:", e.raw)
	}
	if resp, _ := e.do("GET", "/api/audits/1/files/audit.json", "", true); resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.do("DELETE", "/api/audits/1", "", true); resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.do("GET", "/api/audits/1", "", true); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	if e.do("GET", "/api/audits", "", true); strings.TrimSpace(e.raw) != "[]" {
		t.Fatal(e.raw)
	}
}

func TestPublicAudit(t *testing.T) {
	off := newAuditEnv(t, nil)
	if resp, _ := off.anon("POST", "/audit", url.Values{"url": {"a.example"}}); resp.StatusCode != 404 {
		t.Fatalf("off by default: %d", resp.StatusCode)
	}

	e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit, s.AuditAllowPrivate = true, true })
	if resp, _ := e.anon("GET", "/", nil); resp.Header.Get("Location") != "/audit" {
		t.Fatal("visitors start at the audit page:", resp.Header.Get("Location"))
	}
	if resp, body := e.anon("GET", "/audit?url=%22%3E%3Cscript%3E", nil); resp.StatusCode != 200 || strings.Contains(body, `"><script>`) {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.anon("POST", "/audit", url.Values{"url": {"http://127.0.0.1:8080/"}}); resp.StatusCode != 400 {
		t.Fatal("visitors may not audit private addresses, whatever the owner's setting")
	}
	if resp, _ := e.anon("POST", "/audit", url.Values{"url": {"a.example"}}, "Sec-Fetch-Site", "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	resp, _ := e.anon("POST", "/audit", url.Values{"url": {"a.example"}})
	link := resp.Header.Get("Location")
	if resp.StatusCode != 303 || !strings.HasPrefix(link, "/r/") {
		t.Fatal(resp.StatusCode, link)
	}
	if _, body := e.anon("GET", link, nil); !strings.Contains(body, "Starting in a moment") || !strings.Contains(body, `http-equiv="refresh"`) {
		t.Fatal("no progress page")
	}
	e.work()
	if _, body := e.anon("GET", link, nil); !strings.HasPrefix(body, "<html>audit report") || !strings.Contains(body, `<a href="/audit?fresh=1&amp;url=https%3A%2F%2Fa.example`) {
		t.Fatal("the report, with a way to check again:", body)
	}
	if resp, body := e.anon("GET", "/audit/example", nil); resp.StatusCode != 200 || !strings.Contains(body, "This is an example") || strings.Contains(body, "<script") {
		t.Fatal("example report:", resp.StatusCode)
	}
	// A made-up X-Forwarded-For does not get around the limit.
	for i := 2; i <= 6; i++ {
		resp, _ := e.anon("POST", "/audit", url.Values{"url": {fmt.Sprintf("s%d.example", i)}}, "X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i))
		if want := map[bool]int{true: 303, false: 429}[i <= 5]; resp.StatusCode != want {
			t.Fatalf("audit %d: %d, want %d", i, resp.StatusCode, want)
		}
	}

	px := newAuditEnv(t, func(s *api.Server) { s.PublicAudit, s.TrustProxy = true, true })
	post := func(site, xff string) int {
		resp, _ := px.anon("POST", "/audit", url.Values{"url": {site}}, "X-Forwarded-For", xff)
		return resp.StatusCode
	}
	for i := range 5 {
		if c := post(fmt.Sprintf("s%d.example", i), fmt.Sprintf("1.1.1.%d, 2001:db8::%d", i, i)); c != 303 {
			t.Fatal(c)
		}
	}
	if c := post("x.example", "9.9.9.9, 2001:db8::ffff"); c != 429 {
		t.Fatalf("same /64 network: %d", c)
	}
	if c := post("x.example", "203.0.113.9"); c != 303 {
		t.Fatalf("another visitor: %d", c)
	}
}

// A link shared with many people opens the site once; everybody gets a private copy, and can still ask for a new look.
func TestPublicAuditIsReused(t *testing.T) {
	e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit = true })
	ask := func(form url.Values) string {
		resp, _ := e.anon("POST", "/audit", form)
		return resp.Header.Get("Location")
	}
	first := ask(url.Values{"url": {"a.example"}})
	e.work()
	second := ask(url.Values{"url": {"https://A.example/"}})
	if second == first || !strings.HasPrefix(second, "/r/") {
		t.Fatal("a link of one's own:", first, second)
	}
	if _, body := e.anon("GET", second, nil); !strings.Contains(body, "audit report") || strings.Contains(body, "Starting in a moment") {
		t.Fatal(body)
	}
	if n := len(e.aud.Jobs); n != 1 {
		t.Fatalf("%d visits to the site", n)
	}
	// The copy lives on when the first one is deleted.
	if resp, _ := e.do("DELETE", "/api/audits/1", "", true); resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.anon("GET", second+"audit.pdf", nil); resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	if _, body := e.anon("GET", ask(url.Values{"url": {"a.example"}, "fresh": {"1"}}), nil); !strings.Contains(body, "Starting in a moment") || !strings.Contains(body, "in about 1 minute.") && !strings.Contains(body, "in about 2 minutes.") {
		t.Fatal("a fresh audit, with its waiting time:", body)
	}
}

// Only a signed-in user can have an enquiry sent, and an audit that is interrupted never sends a second one.
func TestAuditTestEnquiry(t *testing.T) {
	ctx := context.Background()
	e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit = true })
	e.anon("POST", "/audit", url.Values{"url": {"a.example"}, "test_lead": {"1"}})
	e.work()
	e.form("/audits", url.Values{"url": {"mine.example"}, "test_lead": {"1"}}, "same-origin")
	e.do("POST", "/api/audits", `{"url":"mine.example"}`, true) // without: another audit
	e.aud.During = func() {
		_, body := e.page("/audits/2")
		mustContain(t, body, "Known so far", "Cookie banner: OneTrust")
	}
	e.work()
	e.aud.During = nil
	e.work()
	var got []bool
	for _, j := range e.aud.Jobs {
		got = append(got, j.TestLead)
	}
	if fmt.Sprint(got) != "[false true false]" {
		t.Fatal(got)
	}
	_, _, _ = e.st.EnqueueOwnAudit(ctx, "https://b.example", "", true)
	if a, _ := e.st.ClaimAudit(ctx); !a.TestLead {
		t.Fatal("not asked for")
	}
	_, _ = e.st.RecoverInterruptedAudits(ctx)
	if a, _ := e.st.ClaimAudit(ctx); a.TestLead {
		t.Fatal("the enquiry would be sent twice")
	}
}

func TestBranding(t *testing.T) {
	e := newAuditEnv(t, nil)
	post := func(name string, logo []byte, extra ...string) (*http.Response, string) {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		_ = m.WriteField("brand_name", name)
		for _, x := range extra {
			_ = m.WriteField(x, "1")
		}
		if logo != nil {
			f, _ := m.CreateFormFile("brand_logo", "../../evil.html")
			_, _ = f.Write(logo)
		}
		m.Close()
		req, _ := http.NewRequest("POST", e.srv.URL+"/audits/branding", &b)
		req.SetBasicAuth("", token)
		req.Header.Set("Content-Type", m.FormDataContentType())
		return e.send(req)
	}
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if resp, _ := post("My <Agency>", png); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	_, page := e.page("/audits")
	mustContain(t, page, "My &lt;Agency&gt;", "/brand/logo")
	if resp, body := e.page("/brand/logo"); resp.Header.Get("Content-Type") != "image/png" || body != string(png) {
		t.Fatal(resp.Header)
	}
	for _, bad := range [][]byte{[]byte("<html>x</html>"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), append(bytes.Clone(png), make([]byte, 1<<20)...)} {
		if resp, _ := post("x", bad); resp.StatusCode != 400 {
			t.Fatalf("bad logo accepted: %d", resp.StatusCode)
		}
	}
	e.form("/audits", url.Values{"url": {"mine.example"}}, "")
	e.work()
	if j := e.aud.Jobs[0]; j.BrandName != "My <Agency>" || !strings.HasSuffix(j.BrandLogo, "logo.png") {
		t.Fatalf("%+v", j)
	}
	post("", nil, "remove_logo")
	if resp, _ := e.page("/brand/logo"); resp.StatusCode != 404 {
		t.Fatal("logo not removed")
	}
}
