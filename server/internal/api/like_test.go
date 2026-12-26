package api_test

import (
	"net/url"
	"strings"
	"testing"

	"tagproof/server/internal/store"
)

// The second shop gets the rules of the first and nothing that opens the first.
func TestAnotherShopLikeThis(t *testing.T) {
	e := newTwo(t)
	ctx := store.In(t.Context(), e.south)
	who := "south analyst"
	first := e.project
	if err := e.st.SetAlerts(ctx, first.ID, "https://hooks.slack.example/services/FIRSTSECRET", "first@south.example"); err != nil {
		t.Fatal(err)
	}

	_, body := e.ask(who, "GET", "/projects/like?like=1", nil)
	mustContain(t, body, "SOUTH shop", "Address of the new shop")
	resp, body := e.ask(who, "GET", "/projects/like?like=1&site=not+an+address", nil)
	if resp.StatusCode != 400 {
		t.Error(resp.StatusCode)
	}
	mustContain(t, body, "is not a web address")
	_, body = e.ask(who, "GET", "/projects/like?like=1&site=second.example", nil)
	mustContain(t, body, "Audit it first", "/projects/new?like=1&amp;site=https%3a%2f%2fsecond.example")
	_, body = e.ask(who, "GET", "/projects/like?like=1&site=south.example", nil)
	mustContain(t, body, "/audits/1/plan?like=1") // there is an audit of it

	// The steps copied too.
	resp, body = e.ask(who, "GET", "/projects/new?like=1&site=https://second.example/x", nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	mustContain(t, body, "The rules of SOUTH shop", "Not copied", "Alert addresses and webhooks", `value="second.example"`, `value="https://second.example"`, "@hourly")
	for _, secret := range []string{"FIRSTSECRET", "first@south.example", first.DeployToken} {
		if strings.Contains(body, secret) {
			t.Errorf("the form of the second shop holds %q", secret)
		}
	}
	// The rules only, with the steps of an audit. Still to be approved.
	resp, body = e.ask(who, "GET", "/audits/1/plan?like=1", nil)
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	mustContain(t, body, "The rules of SOUTH shop", `value="view_item" checked`, `value="EUR"`, `value="strict" checked`, `value="phone" checked`)
	for _, not := range []string{`value="computer" checked`, `value="page_view" checked`} {
		if strings.Contains(body, not) {
			t.Errorf("not in the rules of the first shop, but ticked: %s", not)
		}
	}
	resp, body = e.ask(who, "GET", "/audits/1/plan", nil)
	if resp.StatusCode != 200 || strings.Contains(body, `value="view_item" checked`) {
		t.Error("without a shop to start from, something is ticked")
	}

	// What still has to be filled in cannot be saved.
	form := url.Values{"name": {"Second"}, "base_url": {"https://second.example"}, "journeys": {"base_url: https://second.example\njourneys:\n  - fill: CHANGE-ME"}, "plan": {"name: x"}}
	if resp, body := e.ask(who, "POST", "/projects/new", form); resp.StatusCode != 422 || !strings.Contains(body, "CHANGE-ME stands where") {
		t.Errorf("saved with what the first shop had there: %d", resp.StatusCode)
	}
	form.Set("journeys", "base_url: https://second.example\njourneys: []")
	if resp, _ := e.ask(who, "POST", "/projects/new", form); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	second, err := e.st.GetProject(ctx, 2)
	if err != nil || second.WebhookURL != "" || second.AlertEmail != "" || second.DeployToken == first.DeployToken || second.ApprovedAt != nil {
		t.Errorf("%+v %v", second, err)
	}

	// Somebody of another workspace cannot start from it, in any of the ways.
	for _, path := range []string{"/projects/new?like=1&site=second.example", "/projects/like?like=1&site=second.example"} {
		if resp, body := e.ask("north analyst", "GET", path, nil); southern(body) || strings.HasPrefix(path, "/projects/new") && resp.StatusCode != 404 {
			t.Errorf("%s for North: %d", path, resp.StatusCode)
		}
	}
	if resp, body := e.as(e.tokens[who], "GET", "/api/projects/1/preset?site=https://second.example", ""); resp.StatusCode != 200 || !strings.Contains(body, "left_out") || strings.Contains(body, "FIRSTSECRET") {
		t.Errorf("preset by the API: %d %s", resp.StatusCode, body)
	}
}

// The list begins with the shops that need somebody.
func TestTheListBeginsWithWhatNeedsSomebody(t *testing.T) {
	e := newTwo(t)
	ctx := store.In(t.Context(), e.south)
	p := &store.Project{Name: "A new one", Journeys: "j", Plan: "p"}
	if err := e.st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	_, body := e.ask("south viewer", "GET", "/", nil)
	mustContain(t, body, "1 new problem since", "Never checked")
	if strings.Index(body, "1 new problem since") > strings.Index(body, "Never checked") {
		t.Error("the shop that was never checked stands before the one with a new problem")
	}
	if _, body := e.as(e.tokens["south viewer"], "GET", "/api/projects", ""); !strings.Contains(body, `"level": "new"`) || !strings.Contains(body, `"level": "unchecked"`) {
		t.Error("the API does not say what needs somebody")
	}
}
