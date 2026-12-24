package api_test

import (
	"bytes"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"tagproof/server/internal/recon/demo"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
)

func demoCSV(t *testing.T) (orders, ga4 []byte) {
	t.Helper()
	d := demo.Generate(7, 63)
	var o, g bytes.Buffer
	if err := d.WriteOrdersCSV(&o); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteGA4Export(&g); err != nil {
		t.Fatal(err)
	}
	return o.Bytes(), g.Bytes()
}

func (e *env) runner() *reconsvc.Runner {
	return &reconsvc.Runner{Store: e.st, DataDir: e.data, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func (e *env) put(path, contentType string, body []byte) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest("PUT", e.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	return e.send(req)
}

func TestReconThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	orders, ga4 := demoCSV(t)

	if resp, body := e.put("/api/projects/"+id+"/recon/files/orders", "text/csv", orders); resp.StatusCode != 200 {
		t.Fatalf("upload orders: %d %s", resp.StatusCode, body)
	}
	if resp, body := e.put("/api/projects/"+id+"/recon/files/tracked-ga4?filename=ga4.jsonl&run=1", "application/x-ndjson", ga4); resp.StatusCode != 200 || !strings.Contains(body, `"run"`) {
		t.Fatalf("upload ga4 and queue: %d %s", resp.StatusCode, body)
	}
	for _, bad := range []string{"tracked-GA4", "tracked-", "secrets", "../orders"} {
		if resp, _ := e.put("/api/projects/"+id+"/recon/files/"+bad, "text/csv", orders); resp.StatusCode < 300 {
			t.Fatalf("slot %q accepted: %d", bad, resp.StatusCode)
		}
	}
	if resp, _ := e.put("/api/projects/"+id+"/recon/files/orders?filename=orders.exe", "text/csv", orders); resp.StatusCode != 400 {
		t.Fatalf("bad extension accepted: %d", resp.StatusCode)
	}

	// Options and a URL source through PUT; a source listed without URL keeps its upload.
	cfgBody := `{"sources":[{"role":"orders"},{"role":"tracked","name":"ga4"},{"role":"tracked","name":"meta","url":"https://exports.example.com/meta.csv?sig=x"}],"window_days":0,"schedule":"@daily"}`
	resp, cfg := e.do("PUT", "/api/projects/"+id+"/recon", cfgBody, true)
	if resp.StatusCode != 200 {
		t.Fatalf("save config: %d %s", resp.StatusCode, e.raw)
	}
	if srcs := cfg["config"].(map[string]any)["sources"].([]any); len(srcs) != 3 || srcs[1].(map[string]any)["file"] != "tracked-ga4.jsonl" {
		t.Fatalf("sources: %v", srcs)
	}
	if resp, _ := e.do("PUT", "/api/projects/"+id+"/recon", `{"sources":[{"role":"tracked","name":"tiktok"}]}`, true); resp.StatusCode != 400 {
		t.Fatalf("a source with neither file nor URL: %d", resp.StatusCode)
	}
	// Drop the URL source again: the test runner has no network.
	e.do("PUT", "/api/projects/"+id+"/recon", `{"sources":[{"role":"orders"},{"role":"tracked","name":"ga4"}]}`, true)

	if ok, err := e.runner().RunNext(t.Context()); !ok || err != nil {
		t.Fatalf("run: %v %v", ok, err)
	}
	_, runs := e.do("GET", "/api/projects/"+id+"/recon/runs", "", true)
	_ = runs
	if !strings.Contains(e.raw, `"status": "done"`) && !strings.Contains(e.raw, `"status":"done"`) {
		t.Fatalf("runs: %s", e.raw)
	}
	r, _ := e.st.ListReconRuns(t.Context(), mustID(t, id), 1)
	resp, out := e.do("GET", "/api/recon-runs/"+itoa(r[0].ID), "", true)
	if resp.StatusCode != 200 || len(out["issues"].([]any)) == 0 {
		t.Fatalf("run detail: %d %s", resp.StatusCode, e.raw)
	}

	// The page shows what each tool received and the problems; the report is served, the inputs are not.
	_, page := e.page("/projects/" + id + "/recon")
	for _, want := range []string{"Orders received by each tool", "GA4", "Problems in real data", "tracked-ga4.jsonl", "/recon-runs/" + itoa(r[0].ID) + "/files/report.html"} {
		if !strings.Contains(page, want) {
			t.Fatalf("recon page lacks %q", want)
		}
	}
	if resp, body := e.page("/recon-runs/" + itoa(r[0].ID) + "/files/report.html"); resp.StatusCode != 200 || !strings.Contains(body, "<html") {
		t.Fatalf("report: %d", resp.StatusCode)
	}
	if resp, _ := e.page("/recon-runs/" + itoa(r[0].ID) + "/files/inputs"); resp.StatusCode != 404 {
		t.Fatalf("inputs must not be served: %d", resp.StatusCode)
	}
	if resp, _ := e.do("GET", "/api/projects/"+id+"/recon", "", false); resp.StatusCode != 401 {
		t.Fatalf("recon API without token: %d", resp.StatusCode)
	}
}

func mustID(t *testing.T, s string) int64 {
	var n int64
	for _, c := range s {
		n = n*10 + int64(c-'0')
	}
	return n
}

func TestReconForm(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	orders, ga4 := demoCSV(t)

	form := func(fields map[string]string, files map[string][]byte, site string) (*http.Response, string) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for k, v := range fields {
			mw.WriteField(k, v)
		}
		for k, v := range files {
			name := "orders.csv"
			if strings.HasPrefix(k, "tracked") {
				name = "ga4.jsonl"
			}
			fw, _ := mw.CreateFormFile(k, name)
			fw.Write(v)
		}
		mw.Close()
		req, _ := http.NewRequest("POST", e.srv.URL+"/projects/"+id+"/recon", &b)
		req.SetBasicAuth("", token)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Sec-Fetch-Site", site)
		return e.send(req)
	}
	base := map[string]string{"tracked0_name": "ga4", "exclude": "cancelled,test", "ratios": "purchase/begin_checkout", "window_days": "0", "preset": "@daily", "and_run": "1"}
	if resp, _ := form(base, map[string][]byte{"orders_file": orders, "tracked0_file": ga4}, "cross-site"); resp.StatusCode != 403 {
		t.Fatalf("cross-site form: %d", resp.StatusCode)
	}
	resp, body := form(base, map[string][]byte{"orders_file": orders, "tracked0_file": ga4}, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/"+id+"/recon?done=recon-saved" {
		t.Fatalf("save: %d %q %s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	cfg, err := e.st.GetReconConfig(t.Context(), mustID(t, id))
	if err != nil || len(cfg.Sources) != 2 || cfg.Schedule != "@daily" || cfg.NextRunAt == nil || cfg.Exclude != "cancelled,test" {
		t.Fatalf("config: %+v %v", cfg, err)
	}
	runs, _ := e.st.ListReconRuns(t.Context(), mustID(t, id), 5)
	if len(runs) != 1 || runs[0].Status != store.ReconQueued {
		t.Fatalf("save and run should queue: %+v", runs)
	}

	// Renaming a tool row moves its file; "remove" deletes a source; bad names are refused.
	r2 := map[string]string{"tracked0_name": "ga4-web", "tracked0_old": "ga4", "window_days": "63", "preset": ""}
	if resp, body := form(r2, nil, "same-origin"); resp.StatusCode != 303 {
		t.Fatalf("rename: %d %s", resp.StatusCode, body)
	}
	cfg, _ = e.st.GetReconConfig(t.Context(), mustID(t, id))
	if cfg.Sources[1].Name != "ga4-web" || cfg.Sources[1].File != "tracked-ga4-web.jsonl" || cfg.Schedule != "" {
		t.Fatalf("after rename: %+v", cfg)
	}
	if resp, _ := form(map[string]string{"tracked0_name": "GA 4", "window_days": "0"}, nil, "same-origin"); resp.StatusCode != 422 {
		t.Fatalf("bad tool name: %d", resp.StatusCode)
	}
	if resp, _ := form(map[string]string{"orders_remove": "1", "tracked0_name": "ga4-web", "tracked0_old": "ga4-web", "window_days": "0"}, nil, "same-origin"); resp.StatusCode != 303 {
		t.Fatalf("remove: %d", resp.StatusCode)
	}
	cfg, _ = e.st.GetReconConfig(t.Context(), mustID(t, id))
	if len(cfg.Sources) != 1 || cfg.Sources[0].Role != "tracked" {
		t.Fatalf("after remove: %+v", cfg.Sources)
	}
}
