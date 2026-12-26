package api_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"tagproof/server/internal/api"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// A person sees what is done, what runs and what comes; after a stop, where and why, and one button to try again.
func TestAuditProgressAndRecovery(t *testing.T) {
	e := newAuditEnv(t, nil)
	start := func() string {
		resp, body := e.form("/audits", url.Values{"url": {"mine.example"}, "product": {"/p/1"}}, "same-origin")
		if resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode, body)
		}
		return resp.Header.Get("Location")
	}
	at := start()
	if start() != at {
		t.Fatal("pressed twice while it waits: two audits")
	}
	e.aud.During = func() {
		if start() != at {
			t.Error("pressed twice while it runs: two audits")
		}
		for range 2 { // and again after a reload
			_, page := e.page(at)
			mustContain(t, page, "data-live", `name="live-refresh"`, "Open the site", "Done", "Visit on a phone", "Add to cart", "Now", "Write the report", "Next", `aria-valuenow="50"`)
		}
	}
	e.aud.Err = &scanner.ConfigError{Msg: "mine.example took too long to answer."}
	e.work()
	_, page := e.page(at)
	mustContain(t, page, "mine.example took too long to answer.", "How far it got", "Stopped here", "Not reached", "Try again", `name="product" value="https://mine.example/p/1"`)
	if strings.Contains(page, "live-refresh") {
		t.Error("a stopped audit still refreshes")
	}
	e.aud.During, e.aud.Err = nil, nil
	next := start()
	if next == at {
		t.Fatal("trying again gave the stopped audit")
	}
	e.work()
	if a, _ := e.st.GetAudit(context.Background(), 2); !a.Done() || a.Product != "https://mine.example/p/1" {
		t.Fatalf("%+v", a)
	}
}

// The public page: a form sent twice is one audit, another visitor or another address gets one of their own.
func TestPublicFormSentTwice(t *testing.T) {
	e := newAuditEnv(t, func(s *api.Server) { s.PublicAudit = true })
	send := func(site, once string) string {
		t.Helper()
		resp, body := e.anon("POST", "/audit", url.Values{"url": {site}, "once": {once}}, "Sec-Fetch-Site", "same-origin")
		if resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode, body)
		}
		return resp.Header.Get("Location")
	}
	_, form := e.anon("GET", "/audit", nil)
	mustContain(t, form, `name="once" value="`)
	first := send("a.example", "one")
	if send("a.example", "one") != first {
		t.Error("two audits from one form")
	}
	e.aud.During = func() {
		if send("a.example", "one") != first {
			t.Error("two audits from one form while it runs")
		}
	}
	e.work()
	e.aud.During = nil
	if send("a.example", "one") != first {
		t.Error("two audits from one form after it ended")
	}
	if send("a.example", "two") == first || send("b.example", "one") == first || send("a.example", "") == first {
		t.Error("somebody else got this audit")
	}
}

func TestScanProgressAndManualTwice(t *testing.T) {
	e := newEnv(t)
	e.create()
	ctx := context.Background()
	press := func() string {
		resp, _ := e.form("/projects/1/scan", url.Values{}, "same-origin")
		return resp.Header.Get("Location")
	}
	at := press()
	e.sc.OnRun = func(string) {
		if press() != at {
			t.Error("two scans from two presses")
		}
		_, page := e.page("/scans/1")
		mustContain(t, page, "Checkout · desktop", "Step 2 of 5: Pay", "Now", "data-live")
		// Settings saved as they were, or a new name, leave it the answer. After a change of what is checked it is not.
		p, _ := e.st.GetProject(ctx, 1)
		p.Name = "Another name"
		if err := e.st.UpdateProject(ctx, p); err != nil {
			t.Error(err)
		}
		if press() != at {
			t.Error("a second scan for a new name")
		}
		p.Plan += "\n# changed"
		if err := e.st.UpdateProject(ctx, p); err != nil {
			t.Error(err)
		}
		if press() == at {
			t.Error("the new settings are not checked")
		}
	}
	e.sc.Errs = []error{errors.New("scan timed out after 15m0s")}
	if _, err := e.w.RunNext(ctx); err != nil {
		t.Fatal(err)
	}
	_, page := e.page("/scans/1")
	mustContain(t, page, "scan timed out", "Run again", "How far it got", "Stopped here", "Step 2 of 5: Pay")
	if sc, _ := e.st.GetScan(ctx, 1); sc.Status != store.StatusError || len(sc.Parts) != 1 {
		t.Fatalf("%+v", sc)
	}
}
