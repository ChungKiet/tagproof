package api_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
)

// A client reads in plain words what is wrong, and nothing about how the checks are run.
func TestClientPage(t *testing.T) {
	e := newTwo(t)
	technical := []string{"How it is watched", "Who is told", "Deploy hook", "hits captured", "Scan history", "Send a test", "Alerts do not reach", "Run scan now", `action="/projects/1/scan"`}

	_, body := e.ask("south viewer", "GET", "/projects/1", nil)
	mustContain(t, body, "1 thing is wrong", "A step of your customers is not recorded", "What is wrong", "Earlier checks", `href="/projects/1/problems"`)
	for _, no := range append(technical, "This is what somebody sees") {
		if strings.Contains(body, no) {
			t.Errorf("a client sees %q", no)
		}
	}

	// Who runs the checks has the page for that, and can look at the other one.
	_, body = e.ask("south analyst", "GET", "/projects/1", nil)
	mustContain(t, body, "How it is watched", `href="/projects/1?view=client"`, `action="/projects/1/scan"`)
	_, body = e.ask("south owner", "GET", "/projects/1?view=client", nil)
	mustContain(t, body, "This is what somebody sees who may only look", "1 thing is wrong")
	for _, no := range append(technical, `href="/team"`, `href="/start"`) {
		if strings.Contains(body, no) {
			t.Errorf("the preview shows %q, which a viewer does not get", no)
		}
	}

	// The preview takes rights away for one page and gives none to anybody.
	if _, body := e.ask("south viewer", "GET", "/projects/1?view=client", nil); strings.Contains(body, "Back to your page") {
		t.Error("a viewer gets a way back to a page they do not have")
	}
	if resp, body := e.ask("north owner", "GET", "/projects/1?view=client", nil); resp.StatusCode != 404 || southern(body) {
		t.Errorf("another workspace: %d", resp.StatusCode)
	}
}

// A shop that is watched while nobody would hear of a problem stands on the first page of those who can change that.
func TestHomeNamesSilentShops(t *testing.T) {
	e := newTwo(t)
	ctx := store.In(t.Context(), store.FirstWorkspace)
	soon := time.Now().Add(time.Hour)
	for _, p := range []*store.Project{
		{Name: "Nobody told", Journeys: "j", Plan: "p", Schedule: "7 */2 * * *", Timezone: "UTC", NextRunAt: &soon},
		{Name: "By hand only", Journeys: "j", Plan: "p"},
	} {
		if err := e.st.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
		if _, body := e.ask("north viewer", "GET", fmt.Sprintf("/projects/%d", p.ID), nil); strings.Contains(body, "cron") || !strings.Contains(body, "The shop is checked") {
			t.Errorf("%s: a client reads how a schedule is written for machines, or nothing about it", p.Name)
		}
	}
	_, body := e.ask("north analyst", "GET", "/", nil)
	mustContain(t, body, "It is checked, but nobody is told when something breaks", "Say who is told")
	if strings.Count(body, "nobody is told when") != 1 {
		t.Error("a shop that is only checked by hand needs no alerts")
	}
	if _, body := e.ask("north viewer", "GET", "/", nil); strings.Contains(body, "nobody is told") {
		t.Error("a viewer is told about alerts they cannot change")
	}
}

// Somebody with a browser gets a page and a way back, a program its one line, and neither learns whether the thing exists.
func TestNotFoundPage(t *testing.T) {
	e := newTwo(t)
	html := []string{"Accept", "text/html,*/*"}
	var pages []string
	for _, at := range []string{"/projects/1", "/projects/999"} {
		resp, body := e.ask("north owner", "GET", at, nil, html...)
		if resp.StatusCode != 404 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || resp.Header.Get("Content-Security-Policy") == "" || southern(body) {
			t.Errorf("%s: %d %s", at, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		mustContain(t, body, "No such page", `href="/"`)
		pages = append(pages, strings.ReplaceAll(body, at, ""))
	}
	if pages[0] != pages[1] || strings.HasSuffix(strings.TrimSpace(pages[0]), "not found") {
		t.Error("what belongs to others answers differently from what does not exist")
	}
	if resp, body := e.ask("north owner", "GET", "/projects/999", nil); resp.StatusCode != 404 || strings.Contains(body, "<") {
		t.Errorf("a program gets %d %q", resp.StatusCode, body)
	}
}

// What a client may not do leaves no empty box behind.
func TestClientSeesNoEmptyBoxes(t *testing.T) {
	e := newTwo(t)
	for at, boxes := range map[string][]string{
		"/audits/1":         {"Give it to somebody", "What must be tracked", "Keep it that way", "Approve the report"},
		"/scans/1":          {"Compared with", "Release blocked"},
		"/projects/1/recon": {"no alerts", "Alerts to"},
	} {
		if resp, _ := e.ask("south viewer", "GET", at, nil); resp.StatusCode != 200 {
			t.Errorf("%s: %d", at, resp.StatusCode)
		}
		_, client := e.ask("south viewer", "GET", at, nil)
		_, worker := e.ask("south analyst", "GET", at, nil)
		seen := 0
		for _, b := range boxes {
			if strings.Contains(client, b) {
				t.Errorf("%s: a client sees %q", at, b)
			}
			if strings.Contains(worker, b) {
				seen++
			}
		}
		if seen == 0 {
			t.Errorf("%s: an analyst sees none of %q, so this proves nothing", at, boxes)
		}
	}
}
