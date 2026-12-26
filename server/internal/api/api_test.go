package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"tagproof/server/internal/api"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/report"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

const token = "s3cret"

type env struct {
	t    *testing.T
	srv  *httptest.Server
	st   *store.Store
	sc   *testutil.Scanner
	w    *worker.Worker
	hub  *ingest.Hub
	data string // data directory (uploaded recon files)
	raw  string // body of the last response
}

func newEnv(t *testing.T) *env {
	st := testutil.OpenStore(t)
	sc := &testutil.Scanner{Results: []*report.Report{testutil.Report(testutil.Issue("a", "missing_event", "error"))}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := ingest.NewHub()
	data := t.TempDir()
	h := (&api.Server{Store: st, Scanner: sc, Token: token, PublicURL: "https://tp.example.com", Log: log, Ingest: hub, DataDir: data}).Handler()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	w := &worker.Worker{Name: "w", Store: st, Scanner: sc, DataDir: t.TempDir(), Log: log, Ingest: hub, PublicURL: "https://tp.example.com"}
	return &env{t: t, srv: srv, st: st, sc: sc, w: w, hub: hub, data: data}
}

func (e *env) do(method, path, body string, auth bool) (*http.Response, map[string]any) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if auth {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	e.raw = string(b)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp, out
}

const projectJSON = `{"name":"Demo shop","journeys":"base_url: http://x\njourneys: []","plan":"name: x","schedule":"@hourly","devices":["iphone"],"webhook_url":"https://hooks.example.com/a"}`

func (e *env) create() map[string]any {
	e.t.Helper()
	resp, body := e.do("POST", "/api/projects", projectJSON, true)
	if resp.StatusCode != 201 {
		e.t.Fatalf("create: %d %v", resp.StatusCode, body)
	}
	return body
}

func TestAuthRequired(t *testing.T) {
	e := newEnv(t)
	if resp, _ := e.do("GET", "/api/projects", "", false); resp.StatusCode != 401 {
		t.Fatalf("api without token: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/", nil)
	if resp, _ := e.send(req); resp.StatusCode != 303 || resp.Header.Get("Location") != "/login" {
		t.Fatalf("ui without auth: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	req.SetBasicAuth("me", token)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 200 {
		t.Fatalf("ui with auth: %d", resp.StatusCode)
	}
	if resp, _ := e.do("GET", "/healthz", "", false); resp.StatusCode != 200 {
		t.Fatal("healthz must be public")
	}
}

func TestProjectValidation(t *testing.T) {
	e := newEnv(t)
	bad := map[string]string{
		"missing name":    `{"journeys":"j","plan":"p"}`,
		"missing plan":    `{"name":"x","journeys":"j"}`,
		"bad schedule":    `{"name":"x","journeys":"j","plan":"p","schedule":"* * * * *"}`,
		"bad webhook":     `{"name":"x","journeys":"j","plan":"p","webhook_url":"file:///etc/passwd"}`,
		"unknown field":   `{"name":"x","journeys":"j","plan":"p","oops":1}`,
		"comma in device": `{"name":"x","journeys":"j","plan":"p","devices":["a,b"]}`,
	}
	for name, body := range bad {
		if resp, _ := e.do("POST", "/api/projects", body, true); resp.StatusCode != 400 {
			t.Errorf("%s: status %d, want 400", name, resp.StatusCode)
		}
	}
	e.sc.ValidateErr = &scanner.ConfigError{Msg: "plan: events: required"}
	if resp, body := e.do("POST", "/api/projects", projectJSON, true); resp.StatusCode != 422 || !strings.Contains(body["error"].(string), "events") {
		t.Fatalf("invalid plan: %d %v", resp.StatusCode, body)
	}
	e.sc.ValidateErr = nil
	e.create()
	if resp, _ := e.do("POST", "/api/projects", projectJSON, true); resp.StatusCode != 409 {
		t.Fatalf("duplicate: %d", resp.StatusCode)
	}
}

func TestScanFlow(t *testing.T) {
	e := newEnv(t)
	p := e.create()
	id := int64(p["id"].(float64))
	if p["next_run_at"] == nil || !strings.HasPrefix(p["deploy_url"].(string), "https://tp.example.com/hooks/deploy/") {
		t.Fatalf("project view: %v", p)
	}
	tok := p["deploy_token"].(string)

	// Listing projects never shows the deploy secret.
	e.do("GET", "/api/projects", "", true)
	if !strings.Contains(e.raw, "Demo shop") || strings.Contains(e.raw, tok) {
		t.Fatal("deploy token leaked in project list")
	}

	if resp, _ := e.do("POST", "/hooks/deploy/wrong", "", false); resp.StatusCode != 404 {
		t.Fatalf("wrong deploy token: %d", resp.StatusCode)
	}
	resp, body := e.do("POST", "/hooks/deploy/"+tok, `{"ref":"v1.2.3"}`, false)
	if resp.StatusCode != 202 || body["already_queued"] != false {
		t.Fatalf("deploy hook: %d %v", resp.StatusCode, body)
	}
	if _, body := e.do("POST", "/hooks/deploy/"+tok, "", false); body["already_queued"] != true {
		t.Fatalf("second deploy should coalesce: %v", body)
	}

	if worked, err := e.w.RunNext(context.Background()); !worked || err != nil {
		t.Fatalf("worker: %v %v", worked, err)
	}
	scanID := int64(body["scan"].(map[string]any)["id"].(float64))
	_, detail := e.do("GET", "/api/scans/"+itoa(scanID), "", true)
	sc := detail["scan"].(map[string]any)
	if sc["status"] != "failed" || sc["trigger"] != "deploy" || sc["trigger_ref"] != "v1.2.3" || len(detail["findings"].([]any)) != 1 {
		t.Fatalf("scan detail: %v", detail)
	}

	_, body = e.do("POST", "/api/projects/1/scans", `{"ref":"GTM\n version 42"}`, true)
	if sc := body["scan"].(map[string]any); sc["trigger"] != "deploy" || sc["trigger_ref"] != "GTM version 42" {
		t.Fatalf("scan with the name of a change: %v", sc)
	}

	// Report files are served, path traversal is not.
	req, _ := http.NewRequest("GET", e.srv.URL+"/scans/"+itoa(scanID)+"/files/report.html", nil)
	req.SetBasicAuth("", token)
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 200 {
		t.Fatalf("report.html: %d", r.StatusCode)
	}
	for _, evil := range []string{"..%2F..%2Ftest.db", "..%5C..%5Ctest.db", "%2E%2E/%2E%2E/test.db", "journeys.yaml", "tracking-plan.yaml", "screenshots"} {
		req, _ := http.NewRequest("GET", e.srv.URL+"/scans/"+itoa(scanID)+"/files/"+evil, nil)
		req.SetBasicAuth("", token)
		if r, _ := http.DefaultClient.Do(req); r.StatusCode == 200 {
			t.Fatalf("traversal %q served", evil)
		}
	}

	// Trend has one completed scan with its event volumes.
	_, trend := e.do("GET", "/api/projects/"+itoa(id)+"/trend", "", true)
	if len(trend["scans"].([]any)) != 1 || len(trend["event_volumes"].([]any)) != 2 {
		t.Fatalf("trend: %v", trend)
	}

	// UI pages render.
	for _, path := range []string{"/", "/projects/" + itoa(id), "/scans/" + itoa(scanID)} {
		req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		req.SetBasicAuth("", token)
		r, _ := http.DefaultClient.Do(req)
		html, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 || !strings.Contains(string(html), "Demo shop") {
			t.Fatalf("ui %s: %d\n%s", path, r.StatusCode, html)
		}
	}

	if resp, _ := e.do("DELETE", "/api/projects/"+itoa(id), "", true); resp.StatusCode != 204 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if resp, _ := e.do("GET", "/api/scans/"+itoa(scanID), "", true); resp.StatusCode != 404 {
		t.Fatal("scans must be deleted with their project")
	}
}

func TestUIScanButtonRejectsCrossSite(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(site string) int {
		req, _ := http.NewRequest("POST", e.srv.URL+"/projects/"+id+"/scan", nil)
		req.SetBasicAuth("", token)
		req.Header.Set("Sec-Fetch-Site", site)
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r.StatusCode
	}
	if code := post("cross-site"); code != 403 {
		t.Fatalf("cross-site post: %d", code)
	}
	if code := post("same-origin"); code != 303 {
		t.Fatalf("same-origin post: %d", code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
