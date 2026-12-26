package api_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/tidy"
	"tagproof/server/internal/worker"
)

// newClient is a whole server for one client: its own token, and one data directory for the database and all files.
func newClient(t *testing.T, token string) *auditEnv {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(filepath.Join(data, "tagproof.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := &testutil.Scanner{Results: []*report.Report{testutil.Report(testutil.Issue("a", "missing_event", "error"))}}
	s := &api.Server{Store: st, Scanner: sc, Token: token, PublicURL: "https://tp.example.com", Log: log, Ingest: ingest.NewHub(), DataDir: data, PublicAudit: true}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	aud := &testutil.Auditor{}
	w := &worker.Worker{Name: "w", Store: st, Scanner: sc, DataDir: data, Log: log, PublicURL: "https://tp.example.com"}
	return &auditEnv{&env{t: t, srv: srv, st: st, sc: sc, w: w, data: data}, aud, &auditsvc.Runner{Store: st, Auditor: aud, DataDir: data, Log: log}}
}

func (e *auditEnv) as(token, method, path, body string, hdr ...string) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return e.send(req)
}

func keeper(e *auditEnv, keep time.Duration) *tidy.Keeper {
	return &tidy.Keeper{Store: e.st, DataDir: e.data, Keep: keep, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// where lists the files of a data directory, the database included, that hold a text.
func where(t *testing.T, dir, text string) (found []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if bytes.Contains(b, []byte(text)) || strings.Contains(p, text) {
			found = append(found, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestShareLinkEnds(t *testing.T) {
	ctx := context.Background()
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"mine.example"}}, "")
	e.work()
	in := func(a *store.Audit) int { return int(time.Until(*a.ShareUntil).Round(time.Hour) / (24 * time.Hour)) }

	// Without a word about time a link works for 30 days, and the page says until when.
	e.form("/audits/1/share", url.Values{"on": {"1"}}, "same-origin")
	a, _ := e.st.GetAudit(ctx, 1)
	link := "/r/" + a.ShareToken + "/"
	if in(a) != 30 {
		t.Fatal("ends in", in(a), "days")
	}
	_, page := e.page("/audits/1")
	mustContain(t, page, a.ShareUntil.UTC().Format("2 Jan"), "Turn the link off")

	// Asked for again it stays as it is; with a number of days it gets a new end. The address stays.
	for _, c := range []struct {
		body string
		days int
	}{{`{"shared":true,"days":7}`, 7}, {`{"shared":true}`, 7}, {`{"shared":true,"days":90}`, 90}} {
		if resp, _ := e.do("PUT", "/api/audits/1/share", c.body, true); resp.StatusCode != 200 {
			t.Fatal(c.body, resp.StatusCode, e.raw)
		}
		if b, _ := e.st.GetAudit(ctx, 1); b.ShareToken != a.ShareToken || in(b) != c.days {
			t.Errorf("%s: ends in %d days, same link %v", c.body, in(b), b.ShareToken == a.ShareToken)
		}
	}
	for _, days := range []string{"0", "-1", "91", "1.5", `"7"`} {
		if resp, _ := e.do("PUT", "/api/audits/1/share", `{"shared":true,"days":`+days+`}`, true); resp.StatusCode != 400 {
			t.Errorf("days %s: %d", days, resp.StatusCode)
		}
	}
	for _, days := range []string{"0", "91", "x"} {
		if resp, _ := e.form("/audits/1/share", url.Values{"on": {"1"}, "days": {days}}, "same-origin"); resp.StatusCode != 400 {
			t.Errorf("days %s from the page: %d", days, resp.StatusCode)
		}
	}

	// Its time is over: nothing behind it opens, and the owner sees that.
	past := time.Now().Add(-time.Second)
	if _, err := e.st.ShareAudit(ctx, 1, &past); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, link + "audit.pdf", link + "summary.pdf", link + "audit.json", link + "monitor"} {
		if resp, body := e.anon("GET", p, nil); resp.StatusCode < 300 || strings.Contains(body, "audit report") || strings.Contains(body, "mine.example") {
			t.Errorf("%s after the end: %d %s", p, resp.StatusCode, body)
		}
	}
	resp, body := e.anon("GET", link, nil)
	if resp.StatusCode != http.StatusGone {
		t.Error(resp.StatusCode)
	}
	mustContain(t, body, "This link has ended")
	_, page = e.page("/audits/1")
	mustContain(t, page, "The last link ended on", "Create a share link")
	if _, list := e.page("/audits"); !strings.Contains(list, "link ended") || strings.Contains(list, a.ShareToken) {
		t.Error("the list still offers a link that has ended")
	}
	if e.do("GET", "/api/audits/1", "", true); strings.Contains(e.raw, a.ShareToken) {
		t.Error("the API still gives a link that has ended")
	}

	// A new link is another one. The old one stays dead.
	e.form("/audits/1/share", url.Values{"on": {"1"}, "days": {"7"}}, "same-origin")
	b, _ := e.st.GetAudit(ctx, 1)
	if b.ShareToken == a.ShareToken || in(b) != 7 {
		t.Fatal("the link that had ended came back")
	}
	if resp, _ := e.anon("GET", "/r/"+b.ShareToken+"/", nil); resp.StatusCode != 200 {
		t.Error("the new link does not work:", resp.StatusCode)
	}
	if resp, _ := e.anon("GET", link, nil); resp.StatusCode != 404 {
		t.Error("the old link:", resp.StatusCode)
	}

	// Somebody with the link has no way to change anything.
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if resp, _ := e.anon(m, "/r/"+b.ShareToken+"/", url.Values{}); resp.StatusCode < 400 {
			t.Errorf("%s on the link: %d", m, resp.StatusCode)
		}
	}
	// 303: to the sign-in page.
	for _, p := range []string{"/audits/1/share", "/audits/1/delete"} {
		if resp, _ := e.anon("POST", p, url.Values{}, "Referer", "https://tp.example.com/r/"+b.ShareToken+"/"); resp.StatusCode != 401 && resp.Header.Get("Location") != "/login" {
			t.Errorf("%s: %d %s", p, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if c, _ := e.st.GetAudit(ctx, 1); c.ShareToken != b.ShareToken {
		t.Error("changed without signing in")
	}
}

// Deleting a project leaves nothing of it on the disk: not in files, not in the database, not in its log.
func TestDeletedProjectIsGone(t *testing.T) {
	const name, buyer, note = "SEEDSHOP", "SEEDBUYER", "SEEDNOTE"
	ctx := context.Background()
	e := newClient(t, token)

	// An audit asked for by a visitor becomes a project with a scan, a second audit, order files and a comparison.
	e.anon("POST", "/audit", url.Values{"url": {"https://seedshop.example"}})
	e.work()
	if err := e.st.RequestMonitoring(ctx, 1, "seedmail@seedshop.example", note); err != nil {
		t.Fatal(err)
	}
	resp, body := e.as(token, "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", name, 1))
	if resp.StatusCode != 201 {
		t.Fatal(body)
	}
	if err := e.st.LinkAudit(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.Enqueue(ctx, 1, "manual", ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.w.RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	orders := []byte("order_id,created_at,total,currency,email\n" + buyer + "1,2026-12-01T10:00:00Z,10,USD,x@example.com\n")
	for _, slot := range []string{"orders", "tracked-ga4"} {
		if resp, body := e.put("/api/projects/1/recon/files/"+slot+"?run=1", "text/csv", orders); resp.StatusCode != 200 {
			t.Fatal(body)
		}
	}
	if ok, err := e.runner().RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// Another project and its files are not touched.
	e.as(token, "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "Other", 1))
	e.put("/api/projects/2/recon/files/orders", "text/csv", []byte("order_id,created_at,total,currency\nKEEPME,2026-12-01T10:00:00Z,1,USD\n"))

	for _, dir := range []string{"reports/1", "audits/1", "recon/1/files", "recon/runs/1"} {
		if _, err := os.Stat(filepath.Join(e.data, dir)); err != nil {
			t.Fatal("the test is not set up as meant:", err)
		}
	}
	for _, seed := range []string{name, buyer, note, "seedshop.example"} {
		if len(where(t, e.data, seed)) == 0 {
			t.Fatal("not stored at all:", seed)
		}
	}
	// A scan runs while the project is deleted and writes its report afterwards.
	e.sc.OnRun = func(string) {
		if resp, body := e.as(token, "DELETE", "/api/projects/1?audits=1", ""); resp.StatusCode != 204 && resp.StatusCode != 202 {
			t.Error(resp.StatusCode, body)
		}
	}
	if _, _, err := e.st.Enqueue(ctx, 1, "manual", ""); err != nil {
		t.Fatal(err)
	}
	e.w.RunNext(ctx)
	if err := keeper(e, 0).Run(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, seed := range []string{name, buyer, note, "seedshop.example", "seedmail"} {
		if at := where(t, e.data, seed); len(at) > 0 {
			t.Errorf("%s is still in %v", seed, at)
		}
	}
	for _, dir := range []string{"reports/1", "reports/2", "audits/1", "recon/1", "recon/runs/1"} {
		if _, err := os.Stat(filepath.Join(e.data, dir)); err == nil {
			t.Error("still there:", dir)
		}
	}
	if len(where(t, filepath.Join(e.data, "recon", "2"), "KEEPME")) != 1 {
		t.Error("the files of the other project are gone too")
	}

	// The next project does not get the number of the deleted one, whichever was deleted last.
	e.as(token, "DELETE", "/api/projects/2", "")
	_, body = e.as(token, "POST", "/api/projects", projectJSON)
	if !strings.Contains(body, `"id":3`) && !strings.Contains(body, `"id": 3`) {
		t.Error("a number was given out again:", body)
	}
}

func TestDeletingAProjectAsksAboutItsAudits(t *testing.T) {
	ctx := context.Background()
	for _, with := range []bool{false, true} {
		e := newClient(t, token)
		e.form("/audits", url.Values{"url": {"mine.example"}}, "")
		e.work()
		e.as(token, "POST", "/api/projects", projectJSON)
		e.st.LinkAudit(ctx, 1, 1)
		_, page := e.page("/projects/1/settings")
		mustContain(t, page, "Also delete the audits it was made from")
		v := url.Values{"confirm": {"Demo shop"}}
		if with {
			v.Set("audits", "1")
		}
		if resp, body := e.form("/projects/1/delete", v, "same-origin"); resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode, body)
		}
		_, err := e.st.GetAudit(ctx, 1)
		_, file := os.Stat(filepath.Join(e.data, "audits", "1", "audit.html"))
		if (err != nil) != with || (file != nil) != with {
			t.Errorf("with audits %v: row %v, file %v", with, err, file)
		}
	}
}

// A file that no source uses any more is deleted, and one that was read is not kept a second time with each comparison.
func TestOrderFilesAreNotLeftBehind(t *testing.T) {
	e := newClient(t, token)
	e.create()
	csv := []byte("order_id,created_at,total,currency\nSEEDROW,2026-12-01T10:00:00Z,1,USD\n")
	for _, slot := range []string{"orders", "tracked-ga4", "tracked-meta"} {
		if resp, body := e.put("/api/projects/1/recon/files/"+slot, "text/csv", csv); resp.StatusCode != 200 {
			t.Fatal(body)
		}
	}
	if at := where(t, e.data, "SEEDROW"); len(at) != 3 {
		t.Fatal(at)
	}
	if resp, _ := e.do("PUT", "/api/projects/1/recon", `{"sources":[{"role":"orders"},{"role":"tracked","name":"ga4"}]}`, true); resp.StatusCode != 200 {
		t.Fatal(e.raw)
	}
	if at, _ := filepath.Glob(filepath.Join(e.data, "recon", "1", "files", "*")); len(at) != 2 {
		t.Error("the removed source is still there:", at)
	}
	e.st.EnqueueRecon(context.Background(), 1, "manual")
	if ok, err := e.runner().RunNext(context.Background()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if at := where(t, filepath.Join(e.data, "recon", "runs"), "x"); len(at) == 0 {
		t.Fatal("no result")
	}
	if _, err := os.Stat(filepath.Join(e.data, "recon", "runs", "1", "inputs")); err == nil {
		t.Error("the comparison keeps its own copy of the order files")
	}
}

// Several exports arrive at the same moment: each is recorded, and none removes the file of another.
func TestUploadsAtTheSameTime(t *testing.T) {
	e := newClient(t, token)
	e.create()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			body := fmt.Appendf(nil, "order_id,created_at,total,currency\nROW%d,2026-12-01T10:00:00Z,1,USD\n", i)
			if resp, out := e.put(fmt.Sprintf("/api/projects/1/recon/files/tracked-tool%d", i), "text/csv", body); resp.StatusCode != 200 {
				t.Error(resp.StatusCode, out)
			}
		})
	}
	wg.Wait()
	cfg, err := e.st.GetReconConfig(context.Background(), 1)
	if err != nil || len(cfg.Sources) != 8 {
		t.Fatal(err, cfg)
	}
	for _, src := range cfg.Sources {
		if _, err := os.Stat(filepath.Join(e.data, "recon", "1", "files", src.File)); err != nil {
			t.Error(err)
		}
	}
}

// Two clients, two servers. Nothing that opens one opens the other, although both count their projects from 1.
func TestClientsAreSeparate(t *testing.T) {
	ctx := context.Background()
	a, b := newClient(t, "token-of-a"), newClient(t, "token-of-b")
	for _, c := range []struct {
		e     *auditEnv
		token string
	}{{a, "token-of-a"}, {b, "token-of-b"}} {
		if resp, body := c.e.as(c.token, "POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "shop "+c.token, 1)); resp.StatusCode != 201 {
			t.Fatal(body)
		}
	}
	started, _ := a.anon("POST", "/audit", url.Values{"url": {"https://a.example"}})
	own := strings.Split(started.Header.Get("Set-Cookie"), ";")[0]
	a.work()
	audit, _ := a.st.GetAudit(ctx, 1)
	project, _ := a.st.GetProject(ctx, 1)
	signin, _ := a.anon("POST", "/login", url.Values{"token": {"token-of-a"}})
	session := strings.Split(signin.Header.Get("Set-Cookie"), ";")[0]
	if !strings.HasPrefix(session, "tagproof_session=") {
		t.Fatal("not signed in:", signin.StatusCode, signin.Header)
	}

	// Each of these opens a …
	tries := []struct {
		what, method, path, token string
		hdr                       []string
	}{
		{"token", "GET", "/api/projects", "token-of-a", nil},
		{"token", "GET", "/api/projects/1", "token-of-a", nil},
		{"session", "GET", "/projects/1", "", []string{"Cookie", session}},
		{"share link", "GET", "/r/" + audit.ShareToken + "/", "", nil},
		{"owner of an audit", "GET", "/r/" + audit.ShareToken + "/monitor", "", []string{"Cookie", own}},
		{"deploy link", "POST", "/hooks/deploy/" + project.DeployToken, "", nil},
	}
	for _, c := range tries {
		if resp, body := a.as(c.token, c.method, c.path, "", c.hdr...); resp.StatusCode >= 300 {
			t.Errorf("%s %s does not open its own server: %d %s", c.what, c.path, resp.StatusCode, body)
		}
		// … and not b.
		if resp, body := b.as(c.token, c.method, c.path, "", c.hdr...); resp.StatusCode < 300 || strings.Contains(body, "token-of-") {
			t.Errorf("%s of a opens %s of b: %d %s", c.what, c.path, resp.StatusCode, body)
		}
	}
	if at := where(t, b.data, "a.example"); len(at) != 0 {
		t.Error("b holds data of a:", at)
	}
	if at := where(t, a.data, "shop token-of-b"); len(at) != 0 {
		t.Error("a holds data of b:", at)
	}
}

// Results that are older than agreed go by themselves. What is newer, what runs, and the settings stay.
func TestOldResultsAreDeleted(t *testing.T) {
	ctx := context.Background()
	e := newClient(t, token)
	e.create()
	scan := func() {
		e.st.Enqueue(ctx, 1, "manual", "")
		if ok, err := e.w.RunNext(ctx); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	e.form("/audits", url.Values{"url": {"mine.example"}}, "")
	e.work()
	scan()
	csv := []byte("order_id,created_at,total,currency\nSEEDROW,2026-12-01T10:00:00Z,1,USD\n")
	e.put("/api/projects/1/recon/files/orders", "text/csv", csv)
	e.put("/api/projects/1/recon/files/tracked-ga4?run=1", "text/csv", csv)
	if ok, err := e.runner().RunNext(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(e.data, p)); return err == nil }
	all := []string{"reports/1", "audits/1", "recon/runs/1", "recon/1/files/orders.csv"}
	check := func(when string, want bool) {
		t.Helper()
		for _, p := range all {
			if exists(p) != want {
				t.Errorf("%s: %s exists: %v", when, p, !want)
			}
		}
	}
	day := 24 * time.Hour
	run := func(keep time.Duration, in time.Duration) {
		t.Helper()
		if err := keeper(e, keep).Run(ctx, time.Now().Add(in)); err != nil {
			t.Fatal(err)
		}
	}
	run(0, 1000*day)
	check("without a limit", true)
	run(30*day, 29*day)
	check("after 29 of 30 days", true)

	// One more waits and one runs: they are not finished, so they are not old.
	e.st.Enqueue(ctx, 1, "manual", "")
	if _, err := e.st.Claim(ctx, "w"); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(e.data, "reports", "2"), 0o755)
	e.form("/audits", url.Values{"url": {"waits.example"}}, "")
	run(30*day, 31*day)
	check("after 31 of 30 days", false)
	if !exists("reports/2") {
		t.Error("the files of a running scan are gone")
	}
	if a, err := e.st.GetAudit(ctx, 2); err != nil || !a.Active() {
		t.Error("a waiting audit is gone:", err)
	}
	if p, err := e.st.GetProject(ctx, 1); err != nil || p.Journeys == "" || p.Schedule != "@hourly" {
		t.Error("the settings are gone:", err, p)
	}
	if _, page := e.page("/projects/1"); !strings.Contains(page, "Demo shop") {
		t.Error("the project page does not open")
	}
	if resp, _ := e.page("/projects/1/recon"); resp.StatusCode != 200 {
		t.Error("the order page does not open:", resp.StatusCode)
	}
	if at := where(t, e.data, "SEEDROW"); len(at) != 0 {
		t.Error("orders are still in", at)
	}
	// Running a comparison now says what is missing instead of passing with nothing.
	e.st.EnqueueRecon(ctx, 1, "manual")
	e.runner().RunNext(ctx)
	if r, err := e.st.ListReconRuns(ctx, 1, 1); err != nil || len(r) == 0 || r[0].Status != store.ReconError {
		t.Errorf("%v %+v", err, r)
	}
}
