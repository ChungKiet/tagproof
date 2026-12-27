package api_test

import (
	"regexp"
	"strings"
	"testing"

	"tagproof/server/internal/store"
)

// Everybody opens the same address, and each gets the page of their role.
func TestHomeByRole(t *testing.T) {
	e := newTwo(t)
	p := &store.Project{Name: "Quiet shop", Journeys: "j", Plan: "p"}
	if err := e.st.CreateProject(store.In(t.Context(), e.south), p); err != nil {
		t.Fatal(err)
	}

	// Who runs the checks: their own work, then what broke. What can wait is counted, not shown beside it.
	_, body := e.ask("south analyst", "GET", "/", nil)
	mustContain(t, body, "<mark>1 project</mark> needs you", "Given to you", "1 problem is yours", `href="/problems?who=me"`, "See what broke", "1 more in the list below", `<tr data-status="blocked">`, `action="/audits"`)
	todos := regexp.MustCompile(`(?s)<ol class="todos.*?</ol>`).FindString(body)
	if strings.Contains(todos, "Quiet shop") || strings.Index(todos, "Given to you") > strings.Index(todos, "SOUTH shop") {
		t.Errorf("what needs the analyst: %s", todos)
	}
	// Somebody else of the team has the same shops and no work of their own.
	if _, body := e.ask("south owner", "GET", "/", nil); strings.Contains(body, "Given to you") || !strings.Contains(body, "See what broke") {
		t.Error("the owner sees the work of the analyst as their own")
	}

	// Nothing was found where nothing was checked, and the title says so.
	if err := e.st.CreateProject(store.In(t.Context(), store.FirstWorkspace), &store.Project{Name: "Never seen", Journeys: "j", Plan: "p"}); err != nil {
		t.Fatal(err)
	}
	_, north := e.ask("north analyst", "GET", "/", nil)
	mustContain(t, north, "Nothing new found, but not everything was checked")

	// Who may only look: the shops in words, no table of codes and nothing to start.
	_, body = e.ask("south viewer", "GET", "/", nil)
	mustContain(t, body, "<mark>1 project</mark> needs a look", `class="shops"`, "SOUTH shop", "Quiet shop", "No scans yet")
	for _, no := range []string{"<tr data-status", "needs you", "Given to you", `action="/audits"`, "New project"} {
		if strings.Contains(body, no) {
			t.Errorf("a viewer sees %q", no)
		}
	}
	if strings.Index(body, `class="shops"`) > strings.Index(body, `class="bento"`) {
		t.Error("the numbers stand before the shops")
	}

	// A shop that was not checked is an empty outline and is not counted as passing.
	mustContain(t, body, `class="c-blocked" title="SOUTH shop: Release blocked"`, `class="c-none" title="Quiet shop: No scans yet"`, `<span class="n">0<span>/2</span></span>`)
}
