package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const capiBody = `{"data":[{"event_name":"Purchase","event_id":"purchase-1","event_time":1800000000,"action_source":"website"}]}`

func TestIngestSettingAndCalls(t *testing.T) {
	e := newEnv(t)
	p := e.create()
	id := itoa(int64(p["id"].(float64)))
	if _, ok := p["ingest_url"]; ok {
		t.Fatal("ingest is off by default")
	}

	// Turn it on through the API; omitting the field later keeps it on.
	resp, body := e.do("PUT", "/api/projects/"+id, strings.Replace(projectJSON, `{"name"`, `{"server_events":true,"name"`, 1), true)
	ingestURL, _ := body["ingest_url"].(string)
	if resp.StatusCode != 200 || !strings.HasPrefix(ingestURL, "https://tp.example.com/ingest/") {
		t.Fatalf("enable: %d %v", resp.StatusCode, body)
	}
	if _, ok := body["ingest_token"]; ok {
		t.Fatal("the token is only shown inside the URL")
	}
	if _, body := e.do("PUT", "/api/projects/"+id, projectJSON, true); body["ingest_url"] != ingestURL {
		t.Fatalf("an update without server_events changed it: %v", body["ingest_url"])
	}
	path := strings.TrimPrefix(ingestURL, "https://tp.example.com")

	// Calls are answered like the vendors, without the API token.
	resp, out := e.do("POST", path+"/v19.0/123/events", capiBody, false)
	if resp.StatusCode != 200 || out["events_received"] != float64(1) {
		t.Fatalf("capi: %d %s", resp.StatusCode, e.raw)
	}
	if resp, _ := e.do("POST", path+"/mp/collect?measurement_id=G-1&api_secret=x", `{"client_id":"1","events":[]}`, false); resp.StatusCode != 204 {
		t.Fatalf("mp: %d", resp.StatusCode)
	}
	if resp, out := e.do("POST", path+"/open_api/v1.3/event/track/", `{"data":[]}`, false); resp.StatusCode != 200 || out["code"] != float64(0) {
		t.Fatalf("tiktok: %d %s", resp.StatusCode, e.raw)
	}
	if resp, _ := e.do("POST", path+"/collect", `{}`, false); resp.StatusCode != 404 {
		t.Fatalf("unknown endpoint: %d", resp.StatusCode)
	}
	if resp, _ := e.do("POST", "/ingest/not-a-token/mp/collect", `{}`, false); resp.StatusCode != 404 {
		t.Fatalf("unknown token: %d", resp.StatusCode)
	}
	if resp, out := e.do("GET", path+"/", "", false); resp.StatusCode != 200 || out["project"] != "Demo shop" {
		t.Fatalf("ping: %d %s", resp.StatusCode, e.raw)
	}

	// The settings page shows the URL and what arrived, never the query (api_secret).
	_, page := e.page("/projects/" + id + "/settings")
	for _, want := range []string{ingestURL, "4 calls", "Meta Conversions API", "GA4 Measurement Protocol", "unknown endpoint"} {
		if !strings.Contains(page, want) {
			t.Fatalf("settings page lacks %q", want)
		}
	}
	if strings.Contains(page, "api_secret") {
		t.Fatal("settings page shows the query string")
	}

	// Turning it off through the form drops the token: the old URL stops working.
	v := projectForm("Demo shop")
	if resp, _ := e.form("/projects/"+id+"/settings", v, "same-origin"); resp.StatusCode != 303 {
		t.Fatalf("save: %d", resp.StatusCode)
	}
	if resp, _ := e.do("POST", path+"/v19.0/123/events", capiBody, false); resp.StatusCode != 404 {
		t.Fatalf("after turning off: %d", resp.StatusCode)
	}
	// And on again: a new URL, and the form sends the user back to it.
	v.Set("server_events", "on")
	resp, _ = e.form("/projects/"+id+"/settings", v, "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/projects/"+id+"/settings#server" {
		t.Fatalf("enable via form: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	pr, _ := e.st.GetProject(t.Context(), int64(p["id"].(float64)))
	if pr.IngestToken == "" || strings.Contains(ingestURL, pr.IngestToken) {
		t.Fatal("expected a fresh ingest token")
	}
}

func TestIngestCallsReachTheScan(t *testing.T) {
	e := newEnv(t)
	p := e.create()
	id := int64(p["id"].(float64))
	_, body := e.do("PUT", "/api/projects/"+itoa(id), strings.Replace(projectJSON, `{"name"`, `{"server_events":true,"name"`, 1), true)
	path := strings.TrimPrefix(body["ingest_url"].(string), "https://tp.example.com")

	// Outside a scan, calls are counted but not kept.
	e.do("POST", path+"/v19.0/123/events", capiBody, false)

	// During a scan the CLI drains them from the worker's relay.
	var drained []map[string]any
	var label string
	e.sc.OnRun = func(relay string) {
		if relay == "" {
			t.Error("the scan got no relay")
			return
		}
		e.do("POST", path+"/v19.0/123/events?access_token=x", capiBody, false)
		resp, err := http.Get(relay + "/drain")
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		var out struct {
			Ingest   string           `json:"ingest"`
			Requests []map[string]any `json:"requests"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		drained, label = out.Requests, out.Ingest
	}
	if resp, _ := e.do("POST", "/api/projects/"+itoa(id)+"/scans", "", true); resp.StatusCode != 202 {
		t.Fatalf("start scan: %d %s", resp.StatusCode, e.raw)
	}
	if ok, err := e.w.RunNext(t.Context()); !ok || err != nil {
		t.Fatalf("run: %v %v", ok, err)
	}
	if len(drained) != 1 || drained[0]["url"] != "/v19.0/123/events?access_token=x" || drained[0]["body"] != capiBody {
		t.Fatalf("drained: %v", drained)
	}
	pr, _ := e.st.GetProject(t.Context(), id)
	if strings.Contains(label, pr.IngestToken) || !strings.HasPrefix(label, "https://tp.example.com/ingest/…") {
		t.Fatalf("report label must hide the token: %q", label)
	}
	if u, _ := url.Parse(e.sc.Jobs[0].ServerRelay); u.Hostname() != "127.0.0.1" {
		t.Fatalf("relay must be on loopback: %q", e.sc.Jobs[0].ServerRelay)
	}
	// After the scan nothing is kept any more.
	if got := e.hub.Drain(id); len(got) != 0 {
		t.Fatalf("kept after the scan: %v", got)
	}
}
