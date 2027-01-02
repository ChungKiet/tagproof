package api_test

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
)

// A problem goes to somebody, who notes what they found, and only the team sees any of it.
func TestAProblemGoesToSomebody(t *testing.T) {
	e := newTwo(t)
	ctx := t.Context()
	id := func(who string) string { return fmt.Sprint(e.users[who].ID) }
	const at = "/projects/1/problems"

	for _, x := range []struct { // in this order: the last one keeps it
		who  string
		want int
	}{{"south viewer", 400}, {"north analyst", 400}, {"south owner", 303}, {"south analyst", 303}} {
		if resp, _ := e.ask("south owner", "POST", at+"/assign", url.Values{"problem": {"1"}, "user": {id(x.who)}}); resp.StatusCode != x.want {
			t.Errorf("given to the %s: %d instead of %d", x.who, resp.StatusCode, x.want)
		}
	}
	if resp, _ := e.ask("south owner", "POST", at+"/assign", url.Values{"problem": {"1", "99"}, "user": {id("south owner")}}); resp.StatusCode != 404 {
		t.Errorf("a problem that does not exist: %d", resp.StatusCode)
	}
	if resp, body := e.ask("south owner", "POST", at+"/assign", url.Values{"user": {id("south owner")}}); resp.StatusCode != 400 || !strings.Contains(body, "Tick at least one place first.") {
		t.Errorf("no place was ticked: %d", resp.StatusCode)
	}
	for text, want := range map[string]int{" \r\n ": 400, strings.Repeat("ü", 2001): 400, "Checked the <b>theme</b>.\r\nNext: the app": 303} {
		if resp, _ := e.ask("south analyst", "POST", at+"/notes", url.Values{"problem": {"1"}, "text": {text}}); resp.StatusCode != want {
			t.Errorf("note %.20q: %d instead of %d", text, resp.StatusCode, want)
		}
	}
	_, body := e.ask("south analyst", "GET", "/projects/1/problems", nil)
	mustContain(t, body, `data-who="`+id("south analyst")+`"`, `<span class="chip-who">analyst@south.example</span>`, "SOUTH private remark", "Checked the &lt;b&gt;theme&lt;/b&gt;.\nNext: the app", "(you)", "gave the problem", "wrote a private note on the problem")

	// Mine and nobody's.
	lists := func(who, tab string) bool {
		_, body := e.ask(who, "GET", "/problems?who="+tab, nil)
		label := regexp.MustCompile(`<label class="chip" id="p1"[^>]*>`).FindString(body)
		if label == "" {
			t.Fatal("the problem is not on the page")
		}
		return !strings.Contains(label, " hidden")
	}
	if !lists("south analyst", "") || !lists("south analyst", "me") || lists("south owner", "me") || lists("south owner", "nobody") {
		t.Error("the lists of who looks after what are wrong")
	}
	resp, _ := e.ask("south owner", "POST", at+"/assign", url.Values{"problem": {"1"}, "user": {"0"}, "back": {"all"}})
	if to := resp.Header.Get("Location"); to != "/problems?done=task#p1" {
		t.Errorf("goes back to %s", to)
	}
	if lists("south analyst", "me") || !lists("south owner", "nobody") {
		t.Error("taken away, and still in the list")
	}
	resp, _ = e.ask("south owner", "POST", at+"/assign", url.Values{"problem": {"1"}, "user": {"0"}, "back": {"//evil.example"}})
	if to := resp.Header.Get("Location"); !strings.HasPrefix(to, "/projects/1/problems?") {
		t.Errorf("goes back to %s", to)
	}

	// A note goes away with whoever wrote it, or an owner. Note 1 is of the token of the owner.
	drop := func(who, note string) int {
		resp, _ := e.ask(who, "POST", at+"/1/notes/drop", url.Values{"note": {note}})
		return resp.StatusCode
	}
	if drop("south analyst", "1") != 404 || drop("south analyst", "3") != 303 || drop("south owner", "1") != 303 || drop("south owner", "2") != 404 {
		t.Error("a note can be deleted by the wrong person or on the wrong page, or not by the right one")
	}
	if resp, _ := e.as(e.tokens["south analyst"], "DELETE", "/api/audits/1/notes/2", ""); resp.StatusCode != 404 {
		t.Errorf("a program deleted a note of somebody: %d", resp.StatusCode)
	}

	// Whoever may no longer work on it loses it.
	for _, role := range []store.Role{store.Viewer, ""} {
		u := e.users["south analyst"].ID
		if err := e.st.SetRole(ctx, e.south, u, store.Analyst); err != nil {
			t.Fatal(err)
		}
		if err := e.st.Assign(ctx, e.south, store.Subject{Audit: 1}, u, "test"); err != nil {
			t.Fatal(err)
		}
		if err := e.st.SetRole(ctx, e.south, u, role); err != nil {
			t.Fatal(err)
		}
		if w, err := e.st.WorkOf(ctx, 0, 1); err != nil || w[store.Subject{Audit: 1}].Task != nil {
			t.Errorf("as %q still the one who looks after it %v", role, err)
		}
	}
	if _, body := e.ask("south owner", "GET", "/audits/1", nil); !strings.Contains(body, "SOUTH private remark") {
		t.Error("the note is gone with the member")
	}
}

// One form gives every place that is ticked, and the history has one line for it.
func TestManyPlacesAtOnce(t *testing.T) {
	e := newTwo(t, func(s *api.Server) { s.MailReady = true })
	e.sc.Results = []*report.Report{testutil.Report(testutil.Issue("a", "missing_event", "error"), testutil.Issue("b", "missing_event", "error"), testutil.Issue("c", "missing_event", "error"))}
	e.as(e.tokens["south owner"], "POST", "/api/projects/1/scans", "")
	if ok, err := e.w.RunNext(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	open, err := e.st.Incidents(t.Context(), 1, true, 10)
	if err != nil || len(open) != 3 {
		t.Fatal(open, err)
	}
	u, before := e.users["south analyst"].ID, len(e.mail.Events)
	if resp, _ := e.ask("south owner", "POST", "/projects/1/problems/assign", url.Values{"problem": {fmt.Sprint(open[0].ID), fmt.Sprint(open[2].ID)}, "user": {fmt.Sprint(u)}}); resp.StatusCode != 303 {
		t.Fatal(resp.StatusCode)
	}
	work, err := e.st.WorkOf(t.Context(), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range open {
		w := work[store.Subject{Project: 1, Topic: x.Fingerprint}]
		if has := w != nil && w.Task != nil && w.Task.UserID == u; has != (i != 1) {
			t.Errorf("place %d: given %v", i+1, has)
		}
	}
	if n := len(e.mail.Events) - before; n != 1 {
		t.Errorf("%d messages for one form", n)
	}
	_, body := e.ask("south owner", "GET", "/projects/1/problems", nil)
	if mustContain(t, body, ", 2 places to "); strings.Count(body, "gave the problem") != 2 { // one is of the test setup
		t.Errorf("%d lines in the history", strings.Count(body, "gave the problem"))
	}
}

// What was found out about a problem is there when it comes back.
func TestNotesOutliveARepair(t *testing.T) {
	e := newTwo(t)
	scan := func(rep *report.Report) {
		t.Helper()
		e.sc.Results = []*report.Report{rep}
		if resp, body := e.as(e.tokens["south owner"], "POST", "/api/projects/1/scans", ""); resp.StatusCode != 202 {
			t.Fatal(body)
		}
		if ok, err := e.w.RunNext(t.Context()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	scan(testutil.Report())
	if _, body := e.as(e.tokens["south owner"], "GET", "/api/projects/1/incidents", ""); !strings.Contains(body, `"open": []`) || !strings.Contains(body, "SOUTH private remark") {
		t.Fatalf("after the repair: %s", body)
	}
	scan(testutil.Report(testutil.Issue("a", "missing_event", "error")))
	_, body := e.as(e.tokens["south owner"], "GET", "/api/incidents", "")
	mustContain(t, body, `"name": "analyst@south.example"`, "SOUTH private remark")
}

// Approved, sent, checked again and taken back: the history says who and when, and the client sees none of it.
func TestHistoryOfAReport(t *testing.T) {
	e := newTwo(t)
	post := func(path string, form url.Values) {
		t.Helper()
		if resp, body := e.ask("south analyst", "POST", path, form); resp.StatusCode != 303 {
			t.Fatalf("%s: %d %.200s", path, resp.StatusCode, body)
		}
	}
	post("/audits/1/approve", url.Values{"on": {"0"}})
	if _, body := e.ask("south analyst", "GET", "/audits/1", nil); !strings.Contains(body, "Nobody has approved this report yet") {
		t.Error("the approval cannot be taken back")
	}
	post("/audits/1/approve", url.Values{"on": {"1"}})
	post("/audits/1/share", url.Values{"on": {"1"}, "days": {"7"}})
	_, body := e.ask("south analyst", "GET", "/audits/1", nil)
	mustContain(t, body, "Approved by <b>analyst@south.example</b>")

	public := []string{"/r/" + e.share + "/", "/r/" + e.share + "/audit.html", "/r/" + e.share + "/audit.pdf", "/r/" + e.share + "/audit.json"}
	opened := 0
	for _, p := range public {
		resp, body := e.anon("GET", p, nil)
		if resp.StatusCode == 200 {
			opened++
		}
		for _, private := range []string{"private remark", "analyst@south.example", "pproved by", "SOUTH OWNER"} {
			if strings.Contains(body, private) {
				t.Errorf("%s shows the client %q", p, private)
			}
		}
	}
	if opened == 0 {
		t.Fatal("no shared page opens, so nothing was tested")
	}
	post("/audits/1/recheck", nil)
	post("/audits/1/share", url.Values{"on": {"0"}})
	if resp, _ := e.anon("GET", public[0], nil); resp.StatusCode == 200 {
		t.Error("the link works after it was turned off")
	}

	_, body = e.ask("south analyst", "GET", "/audits/1", nil)
	last := -1
	until := time.Now().AddDate(0, 0, 7).UTC().Format("2 Jan 2006")
	for _, what := range []string{"turned off the share link", "audited the site again (#2)", "shared the report until " + until, "approved the report", "took back the approval"} {
		i := strings.Index(body, "</b> "+what)
		if i <= last {
			t.Errorf("%q is missing in the history, or in the wrong place", what)
		}
		last = i
	}
	_, body = e.ask("south analyst", "GET", "/audits/2", nil)
	mustContain(t, body, "started it to check audit #1 again")
	if resp, _ := e.ask("south analyst", "POST", "/audits/2/approve", url.Values{"on": {"1"}}); resp.StatusCode != 409 {
		t.Errorf("a report that is not finished was approved: %d", resp.StatusCode)
	}
}

// Nothing of it leaves by an alert or stands in a file on disk that is handed out.
func TestNotesStayOutOfFilesAndLogs(t *testing.T) {
	e := newTwo(t)
	_, log := e.ask("south owner", "GET", "/team", nil)
	if !strings.Contains(log, "wrote a private note on the audit") || strings.Contains(log, "private remark") {
		t.Error("the history is to say that there is a note, and not what it says")
	}
	if strings.Contains(e.log.String(), "private remark") {
		t.Error("a note stands in the log of the server")
	}
	files := regexp.MustCompile(`href="(/(?:audits|scans)/1/files/[^"]+)"`)
	seen := 0
	for _, page := range []string{"/audits/1", "/scans/1"} {
		_, body := e.ask("south owner", "GET", page, nil)
		for _, m := range files.FindAllStringSubmatch(body, -1) {
			seen++
			if _, file := e.ask("south owner", "GET", m[1], nil); strings.Contains(file, "private remark") {
				t.Errorf("%s holds a private note", m[1])
			}
		}
	}
	if seen == 0 {
		t.Error("no file was looked at")
	}
}

func TestSomebodyIsToldAboutTheirTask(t *testing.T) {
	e := newTwo(t, func(s *api.Server) { s.MailReady = true })
	before := len(e.mail.Events)
	give := func(to string) {
		t.Helper()
		if resp, _ := e.ask("south owner", "POST", "/projects/1/problems/assign", url.Values{"problem": {"1"}, "user": {fmt.Sprint(e.users[to].ID)}}); resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode)
		}
	}
	give("south owner")
	if n := len(e.mail.Events) - before; n != 0 {
		t.Errorf("%d messages for a task somebody took", n)
	}
	give("south analyst")
	if n := len(e.mail.Events) - before; n != 1 || e.mail.To[before] != "mailto:analyst@south.example" {
		t.Fatalf("%d messages instead of 1: %v", n, e.mail.To)
	}
	said := e.mail.Events[before].Text
	mustContain(t, said, "owner@south.example asks you to look after the problem", "/projects/1/problems", "SOUTH agency")
	if strings.Contains(said, "private remark") {
		t.Error("the message carries a note")
	}
}
