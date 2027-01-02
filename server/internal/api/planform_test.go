package api_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"tagproof/server/internal/scanner"
)

func TestProductOfTheAudit(t *testing.T) {
	e := newAuditEnv(t, nil)
	for _, c := range []struct{ url, product, says, keeps string }{
		{"mine.example", "https://other.example/p/1", "This product is on other.example", "https://other.example/p/1"},
		{"mine.example", "mine.example.evil.example/p", "Choose a product of the same site", ""},
		{"mine.example", "https://mine.example/", "This is the start page", ""},
		{"mine.example", "javascript:alert(1)", "is not the address of a product page", ""},
		{"mine.example", "//other.example/p", "This product is on other.example", ""},
		{"me@mine.example", "/p/1", "This is an email address", "/p/1"},
		{"shop", "", "It should look like shop.example.com", ""},
	} {
		for _, from := range []string{"", "start"} {
			resp, body := e.form("/audits", url.Values{"url": {c.url}, "product": {c.product}, "from": {from}}, "same-origin")
			title := map[string]string{"": `class="rep pg-reports"`, "start": `data-say="What do you want to know?"`}[from]
			if resp.StatusCode != 400 || !strings.Contains(body, c.says) || !strings.Contains(body, title) || !strings.Contains(body, `value="`+c.url+`"`) || !strings.Contains(body, `value="`+c.keeps) {
				t.Errorf("%+v from %q: %d", c, from, resp.StatusCode)
			}
		}
	}
	// The same address with another product is another audit; the choice reaches the CLI as a full address.
	for _, p := range []string{"/products/shirt?v=2#top", "www.mine.example/products/shirt?v=2", ""} {
		e.form("/audits", url.Values{"url": {"mine.example"}, "product": {p}}, "same-origin")
	}
	for range 3 {
		e.work()
	}
	var got []string
	for _, j := range e.aud.Jobs {
		got = append(got, j.Product)
	}
	if fmt.Sprint(got) != "[https://mine.example/products/shirt?v=2 https://www.mine.example/products/shirt?v=2 ]" {
		t.Fatal(got)
	}
	_, body := e.page("/audits/1")
	mustContain(t, body, "Product used", "Check another product", `action="/audits/1/recheck"`)
	e.form("/audits/1/recheck", nil, "same-origin")
	e.work()
	if j := e.aud.Jobs[3]; j.Product != "https://mine.example/products/shirt?v=2" {
		t.Error("checked again with another product:", j.Product)
	}
	if resp, _ := e.do("POST", "/api/audits", `{"url":"mine.example","product":"https://other.example/p"}`, true); resp.StatusCode != 400 {
		t.Fatal(resp.StatusCode)
	}
}

func TestRequirementsWithoutYAML(t *testing.T) {
	e := newAuditEnv(t, nil)
	e.form("/audits", url.Values{"url": {"mine.example"}}, "same-origin")
	if resp, _ := e.page("/audits/1/plan"); resp.StatusCode != 404 {
		t.Fatal("an unfinished audit has no steps to lend")
	}
	e.work()
	_, start := e.page("/start")
	mustContain(t, start, `href="/audits/1/plan"`)
	_, page := e.page("/audits/1/plan")
	mustContain(t, page, "Sent on the computer.", "cannot be checked until it does", "The audit saw G-TEST1")
	// What was seen is not chosen: only that no order is placed, and that both devices count.
	if n := strings.Count(page, " checked>"); n != 3 || !strings.Contains(page, `value="no" checked`) || !strings.Contains(page, `value="phone" checked`) || strings.Contains(page, `role="alert"`) {
		t.Fatalf("%d choices were made for the user", n)
	}

	post := func(v url.Values) (int, string, string) {
		resp, body := e.form("/audits/1/plan", v, "same-origin")
		return resp.StatusCode, body, resp.Header.Get("Location")
	}
	if code, body, _ := post(url.Values{"do": {"preview"}}); code != 400 || !strings.Contains(body, "Choose the consent rule") || !strings.Contains(body, "2 points need an answer") {
		t.Fatal(code)
	}
	choice := func(do string, more ...string) url.Values {
		v := url.Values{"do": {do}, "action": {"view_item"}, "device": {"computer"}, "consent": {"strict"}, "currency": {"usd"}, "value": {"1"}, "name": {"Mine"}, "when": {"daily"}}
		for i := 0; i < len(more); i += 2 {
			v[more[i]] = append(v[more[i]], more[i+1])
		}
		return v
	}
	code, body, _ := post(choice("preview"))
	if code != 200 {
		t.Fatal(code)
	}
	mustContain(t, body, "Are these your requirements?", "Rule: strict", `name="action" value="view_item"`, "Whether GA4 counted it", "For a developer: the files")
	if code, body, _ = post(choice("edit")); code != 200 || !strings.Contains(body, `value="view_item" checked`) || !strings.Contains(body, `value="strict" checked`) {
		t.Fatal("the choices are lost when going back")
	}
	if code, body, _ = post(choice("approve")); code != 400 || !strings.Contains(body, "tick that they are right") {
		t.Fatal(code)
	}
	if ps, _ := e.st.ListProjects(context.Background()); len(ps) != 0 {
		t.Fatal("saved without approval")
	}
	if resp, _ := e.form("/audits/1/plan", choice("approve", "approved", "1"), "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	if code, _, loc := post(choice("approve", "approved", "1", "run", "1")); code != 303 || loc != "/scans/1" {
		t.Fatal(code, loc)
	}
	p, _ := e.st.GetProject(context.Background(), 1)
	if p.Name != "Mine" || p.Schedule == "" || !p.WatchChanges || len(p.Devices) != 0 {
		t.Fatalf("%+v", p)
	}
	if last := e.sc.Drafts[len(e.sc.Drafts)-1]; last.ApprovedOn == "" || last.Site != "mine.example" || len(last.Devices) != 1 || last.Purchase.Test {
		t.Fatalf("%+v", last)
	}
	if code, body, _ = post(choice("approve", "approved", "1")); code != 409 || !strings.Contains(body, "already exists") {
		t.Fatal(code)
	}

	if code, body, _ = post(choice("preview", "action", "begin_checkout")); code != 200 || !strings.Contains(body, "1 requirement cannot be checked yet") {
		t.Fatal("the gap is not said before the approval")
	}
	if code, _, _ = post(choice("preview", "device", "fridge")); code != 400 {
		t.Fatal(code)
	}

	// A project with a test order never runs by itself, whatever was posted.
	pay := []string{"purchase", "allowed", "purchase_by", "The owner", "step_do", "type", "step_name", "Email", "step_value", "a@b.example", "step_do", "press", "step_name", "", "step_value", ""}
	if code, body, _ = post(choice("preview", pay...)); code != 200 || !strings.Contains(body, "One order each time you press") || strings.Contains(body, `value="daily"`) {
		t.Fatal(code)
	}
	v := choice("approve", append(pay, "approved", "1")...)
	v.Set("name", "Mine, with orders")
	if code, _, loc := post(v); code != 303 || !strings.HasPrefix(loc, "/projects/2") {
		t.Fatal(code, loc)
	}
	p, _ = e.st.GetProject(context.Background(), 2)
	if p.Schedule != "" || p.WatchChanges || p.NextRunAt != nil {
		t.Fatalf("it would order by itself: %+v", p)
	}
	last := e.sc.Drafts[len(e.sc.Drafts)-1].Purchase
	if len(last.Steps) != 1 || last.Steps[0] != (scanner.PurchaseStep{Do: "type", Name: "Email", Value: "a@b.example"}) {
		t.Fatalf("%+v", last)
	}
	if code, _, _ = post(choice("preview", "step_do", "eval", "step_name", "x", "step_value", "")); code != 400 {
		t.Fatal(code)
	}
}
