package api_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"tagproof/server/internal/report"
	"tagproof/server/internal/testutil"
)

func TestMessagesPage(t *testing.T) {
	e := newEnv(t)
	id, _ := projectWith(t, e, "")
	other := "2"
	if resp, _ := e.do("POST", "/api/projects", strings.Replace(projectJSON, "Demo shop", "Other shop", 1), true); resp.StatusCode != 201 {
		t.Fatal(resp.StatusCode)
	}
	base := "/projects/" + id
	_, page := e.page(base + "/messages")
	mustContain(t, page, "No message yet", "hooks.example.com")
	n := &testutil.Notifier{Err: errors.New("webhook answered 404 <b>Not Found</b>")}
	e.sc.Results = []*report.Report{testutil.Report(testutil.Issue("a", "missing_event", "error"))}
	e.do("POST", "/api/projects/"+id+"/scans", "", true)
	if ok, err := e.w.RunNext(context.Background()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	_, page = e.page(base + "/messages")
	mustContain(t, page, "on its way", "waiting to be sent", "Demo shop: 1 new tracking error in scan #1")
	testutil.Deliver(t, e.st, n)
	_, page = e.page(base + "/messages")
	mustContain(t, page, "not delivered yet, try 2 of 6 in 1 min", "Its exact answer", "Webhook answered 404 &lt;b&gt;", "this link does not exist any more", "Try 2 of 6 starts")
	if strings.Contains(page, "Send again") {
		t.Error("it is still tried by itself")
	}
	_, page = e.page(base)
	mustContain(t, page, "Alerts do not reach hooks.example.com.", "TagProof keeps trying")

	list, err := e.st.Deliveries(t.Context(), 1, 10)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if _, err := e.st.ClaimDelivery(t.Context(), list[0].NextAt.Add(1)); err != nil {
		t.Fatal(err)
	}
	if err := e.st.EndDelivery(t.Context(), list[0].ID, "failed", "webhook answered 410 Gone"); err != nil {
		t.Fatal(err)
	}
	_, page = e.page(base + "/messages")
	mustContain(t, page, "not delivered, given up after 2 tries", "Send again")
	resend := base + "/messages/1/resend"
	if resp, _ := e.form(resend, nil, "cross-site"); resp.StatusCode != 403 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ := e.form("/projects/"+other+"/messages/1/resend", nil, "same-origin"); !strings.HasSuffix(resp.Header.Get("Location"), "resend-not") {
		t.Fatal("a message of another project was sent")
	}
	if resp, _ := e.form(resend, nil, "same-origin"); resp.StatusCode != 303 || !strings.HasSuffix(resp.Header.Get("Location"), "done=resend") {
		t.Fatal(resp.StatusCode, resp.Header)
	}
	if resp, _ := e.do("POST", "/api"+resend, "", true); resp.StatusCode != 409 {
		t.Fatal("sent twice:", resp.StatusCode)
	}
	n.Err = nil
	testutil.Deliver(t, e.st, n)
	_, page = e.page(base + "/messages")
	mustContain(t, page, "accepted by the webhook just now", "The last message was accepted", "To hooks.example.com")
	if _, page = e.page(base); strings.Contains(page, "do not reach") {
		t.Error("the warning stays")
	}
	resp, out := e.do("GET", "/api"+base+"/messages", "", true)
	if resp.StatusCode != 200 || strings.Contains(e.raw, "hooks.example.com/a") {
		t.Fatal("the address of the webhook is a secret: " + e.raw)
	}
	m := out["messages"].([]any)[0].(map[string]any)
	if m["state"] != "sent" || m["to"] != "hooks.example.com" || m["source"] != "scan:1" || m["attempts"] != 1.0 || m["token"] == "" {
		t.Fatal(m)
	}
	if resp, _ = e.do("GET", "/api/projects/99/messages", "", true); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
	if resp, _ = e.page("/projects/99/messages"); resp.StatusCode != 404 {
		t.Fatal(resp.StatusCode)
	}
}
