package api_test

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/pull/fakeapi"
	"tagproof/server/internal/store"
	"tagproof/server/internal/vault"
)

// connected is a service that reaches simulated interfaces instead of Shopify and Google.
func connected(t *testing.T) (*env, *fakeapi.API, *pull.Runner) {
	e := newEnv(t)
	fake := fakeapi.New("Asia/Ho_Chi_Minh")
	fake.Fill(20, 10, 8)
	other := httptest.NewServer(fake)
	t.Cleanup(other.Close)
	v, err := vault.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dial := pull.Dialer{Shopify: other.URL, Google: other.URL}.Dial
	srv := httptest.NewServer((&api.Server{Store: e.st, Scanner: e.sc, Token: token, PublicURL: "https://tp.example.com", Log: log, DataDir: e.data, Vault: v, Dial: dial}).Handler())
	t.Cleanup(srv.Close)
	e.srv = srv
	return e, fake, &pull.Runner{Store: e.st, Vault: v, Dial: dial, Log: log}
}

func (e *env) sendForm(path string, fields map[string]string, file []byte, site string) (*http.Response, string) {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if file != nil {
		fw, _ := mw.CreateFormFile("key", "key.json")
		fw.Write(file)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+path, &b)
	req.SetBasicAuth("", token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", site)
	return e.send(req)
}

func (e *env) press(path string, v url.Values) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(v.Encode()))
	req.SetBasicAuth("", token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, _ := e.send(req)
	return resp
}

func (e *env) look(path string) string {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.SetBasicAuth("", token)
	resp, body := e.send(req)
	if resp.StatusCode != 200 {
		e.t.Fatalf("%s: %d", path, resp.StatusCode)
	}
	return body
}

func (e *env) get(path string) int {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.SetBasicAuth("", token)
	resp, _ := e.send(req)
	return resp.StatusCode
}

var reDraft = regexp.MustCompile(`name="id" value="(\d+)"`)

func TestConnectShopAndGA4(t *testing.T) {
	e, fake, load := connected(t)
	id := int64(e.create()["id"].(float64))
	recon := fmt.Sprintf("/projects/%d/recon", id)
	shop, ga := recon+"/connect/orders", recon+"/connect/tracked-ga4"
	if page := e.look(recon); !strings.Contains(page, shop) || !strings.Contains(page, ga) || strings.Contains(page, "How fresh") {
		t.Fatal("the way to connect is not on the page")
	}
	key := map[string]string{"account": fakeapi.Shop, "client_id": fake.ClientID, "client_secret": fake.ClientSecret}

	// What does not work says why, keeps what was typed and never the secret.
	for _, c := range []struct {
		field, value, want string
	}{
		{"account", "shop.example.com", "ends in .myshopify.com"}, {"account", "http://127.0.0.1/", "ends in .myshopify.com"},
		{"client_id", "wrong", "no app with this client ID"}, {"client_secret", "nope-nope", "does not accept"}, {"client_secret", "", "both needed"},
	} {
		bad := map[string]string{}
		for k, v := range key {
			bad[k] = v
		}
		bad[c.field] = c.value
		resp, page := e.sendForm(shop, bad, nil, "same-origin")
		if resp.StatusCode != 422 || !strings.Contains(page, c.want) || strings.Contains(page, fake.ClientSecret) || strings.Contains(page, "nope-nope") {
			t.Errorf("%s=%q: %d, want %q", c.field, c.value, resp.StatusCode, c.want)
		}
	}
	if resp, _ := e.sendForm(shop, key, nil, "cross-site"); resp.StatusCode != 403 {
		t.Errorf("another site may connect: %d", resp.StatusCode)
	}

	connect := func(path string, fields map[string]string, file []byte, wants ...string) {
		t.Helper()
		if resp, page := e.sendForm(path, fields, file, "same-origin"); resp.StatusCode != 303 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, reAlert(page))
		}
		page := e.look(path)
		for _, w := range wants {
			if !strings.Contains(page, w) {
				t.Errorf("%s lacks %q", path, w)
			}
		}
		if strings.Contains(page, fake.ClientSecret) || strings.Contains(page, "PRIVATE") {
			t.Fatal("the key is on the page")
		}
		// Seeing it is not using it.
		if due, _ := e.st.DueConnections(t.Context(), time.Now().Add(time.Hour)); len(due) != 0 && path == shop {
			t.Fatal("loaded before anybody said that it is the right one")
		}
		if resp := e.press(path+"/confirm", url.Values{"id": {"999"}}); !strings.Contains(resp.Header.Get("Location"), "connect-again") {
			t.Error("another draft was confirmed")
		}
		m := reDraft.FindStringSubmatch(page)
		if m == nil {
			t.Fatal("no button to confirm")
		}
		if resp := e.press(path+"/confirm", url.Values{"id": {m[1]}}); resp.StatusCode != 303 || !strings.HasSuffix(resp.Header.Get("Location"), "done=connected") {
			t.Fatalf("confirm: %d %s", resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	fake.Set(func(a *fakeapi.API) { a.Scopes = "read_orders,write_customers" })
	connect(shop, key, nil, "Example Shop", fakeapi.Shop, "Asia/Ho_Chi_Minh", "write_customers", "last 59 days")
	connect(ga, map[string]string{"account": "properties/" + fakeapi.Property}, fake.KeyFile, fakeapi.Property, "Asia/Ho_Chi_Minh")
	if page := e.look(shop); !strings.Contains(page, "loading") || !strings.Contains(page, "soft-refresh") {
		t.Error("the page does not say that it loads")
	}
	for range 2 {
		if worked, err := load.RunDue(t.Context()); !worked || err != nil {
			t.Fatal(worked, err)
		}
	}
	for _, slot := range []string{"orders", "tracked-ga4"} {
		if c, err := e.st.Connection(t.Context(), id, slot, false); err != nil || len(c.Secret) == 0 || bytes.Contains(c.Secret, []byte(fake.ClientSecret)) || bytes.Contains(c.Secret, []byte("PRIVATE")) {
			t.Errorf("%s: the key is not sealed in the database (%v)", slot, err)
		}
	}
	if disk := e.onDisk(); strings.Contains(disk, fake.ClientSecret) || strings.Contains(disk, "PRIVATE KEY") {
		t.Error("a key lies open on the disk")
	}
	page := e.look(recon)
	for _, w := range []string{"How fresh the data is", "up to date", "Load now"} {
		if !strings.Contains(page, w) {
			t.Errorf("the page lacks %q", w)
		}
	}
	if resp, _ := e.do("GET", fmt.Sprintf("/api/projects/%d/recon", id), "", true); resp.StatusCode != 200 || !strings.Contains(e.raw, `"state": "working"`) || strings.Contains(e.raw, fake.ClientSecret) || strings.Contains(e.raw, "sealed") {
		t.Errorf("API: %s", e.raw)
	}

	// Compared without any file.
	run := func() *store.ReconRun {
		t.Helper()
		if resp := e.press(recon+"/run", nil); resp.StatusCode != 303 {
			t.Fatal(resp.StatusCode)
		}
		if worked, err := e.runner().RunNext(t.Context()); !worked || err != nil {
			t.Fatal(worked, err)
		}
		runs, err := e.st.ListReconRuns(t.Context(), id, 1)
		if err != nil || runs[0].Status != store.ReconDone {
			t.Fatalf("%+v %v", runs[0], err)
		}
		return &runs[0]
	}
	first := run()
	d := first.Summary.Destinations[0]
	if d.Missing == 0 || d.Orders+d.Pending != first.Orders || d.NotCompared != 0 {
		t.Fatalf("%+v", d)
	}
	if page := e.look(fmt.Sprintf("/recon-runs/%d", first.ID)); !strings.Contains(page, "Orders in all") || strings.Contains(page, `<td class="num">0</td>`) {
		t.Error("orders without a line show line 0")
	}

	// GA4 locks TagProof out for four days. The run says so once; the newer orders wait and nobody calls them missing.
	fake.Set(func(a *fakeapi.API) {
		a.GA4 = func(_ int, _ string, w http.ResponseWriter) bool {
			fakeapi.Google(w, 403, "PERMISSION_DENIED", "no")
			return true
		}
	})
	e.press(ga+"/load", nil)
	if worked, err := load.RunDue(t.Context()); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if page := e.look(ga); !strings.Contains(page, "needs you") || !strings.Contains(page, "Viewer") || !strings.Contains(page, "none until you act") {
		t.Error("the page does not say what to do")
	}
	second := run()
	if d2 := second.Summary.Destinations[0]; d2.Missing != d.Missing {
		t.Fatalf("missing %d, was %d", d2.Missing, d.Missing)
	}
	if page := e.look(fmt.Sprintf("/recon-runs/%d", second.ID)); !strings.Contains(page, fmt.Sprintf("run #%d</u>", first.ID)) || !strings.Contains(page, fmt.Sprintf("%d orders stand as before, 0 are new.", first.Orders)) {
		t.Error("the page does not say what became of the orders of the run before")
	}
	if _, err := os.Stat(filepath.Join(first.ReportDir, "orders.json.gz")); !os.IsNotExist(err) {
		t.Error("more than the last comparison is kept for following")
	}
	if resp := e.get(fmt.Sprintf("/recon-runs/%d/files/orders.json.gz", second.ID)); resp != 404 {
		t.Errorf("the list of orders can be downloaded: %d", resp)
	}
	alerts := func() (n int) {
		t.Helper()
		all, err := e.st.Deliveries(t.Context(), id, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all {
			if strings.Contains(fmt.Sprintf("%+v", x), "recon_new") {
				n++
			}
		}
		return n
	}
	if n := alerts(); n != 1 {
		t.Errorf("%d alerts about the source that is late", n)
	}
	issues, _ := e.st.ReconIssues(t.Context(), second.ID)
	if len(issues) == 0 || !strings.Contains(issues[0].Text, "GA4 was last loaded up to") {
		t.Errorf("%+v", issues)
	}
	run()
	if n := alerts(); n != 1 {
		t.Errorf("%d alerts after another run", n)
	}

	// A file takes the place of a connection, and gives it back.
	csv := "Transaction ID,Ecommerce purchases,Purchase revenue\n5800000000037,1,21\n"
	if resp, body := e.put(fmt.Sprintf("/api/projects/%d/recon/files/tracked-ga4", id), "text/csv", []byte(csv)); resp.StatusCode != 200 {
		t.Fatal(body)
	}
	if page := e.look(ga); !strings.Contains(page, "A file is compared instead") {
		t.Error("the page does not say that the connection rests")
	}
	fake.Set(func(a *fakeapi.API) { a.GA4 = nil })
	e.press(ga+"/load", nil)
	if worked, err := load.RunDue(t.Context()); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if d3 := run().Summary.Destinations[0]; d3.Missing != d.Missing || strings.Contains(e.onDisk(), "5800000000037,1,21") {
		t.Fatalf("missing %d, was %d", d3.Missing, d.Missing)
	}

	// Disconnected: key and data are gone, the results stay.
	c, err := e.st.Connection(t.Context(), id, "orders", false)
	if err != nil {
		t.Fatal(err)
	}
	if resp := e.press(shop+"/disconnect", nil); !strings.HasSuffix(resp.Header.Get("Location"), "done=disconnected") {
		t.Fatal(resp.Header.Get("Location"))
	}
	if days, _ := e.st.SourceDays(t.Context(), c.ID, true); len(days) != 0 {
		t.Errorf("%d days are left", len(days))
	}
	if page := e.look(recon); strings.Contains(page, "<b>Shopify</b>") || !strings.Contains(page, "Orders received by each tool") {
		t.Error("the page still shows the shop, or lost the results")
	}
	if resp := e.press(shop+"/load", nil); resp.StatusCode != 404 {
		t.Errorf("load after disconnect: %d", resp.StatusCode)
	}
	if resp, _ := e.do("DELETE", fmt.Sprintf("/api/projects/%d", id), "", true); resp.StatusCode/100 != 2 {
		t.Fatal(resp.StatusCode)
	}
	if left, _ := e.st.DueConnections(t.Context(), time.Now().AddDate(1, 0, 0)); len(left) != 0 {
		t.Error("a connection outlives its project")
	}
}

func reAlert(page string) string {
	_, rest, _ := strings.Cut(page, `role="alert"`)
	rest, _, _ = strings.Cut(rest, "</div>")
	return rest
}

// Nobody can be led to connect another shop unseen, and an unconfirmed key does not stay.
func TestConnectionDrafts(t *testing.T) {
	e, fake, load := connected(t)
	id := int64(e.create()["id"].(float64))
	shop := fmt.Sprintf("/projects/%d/recon/connect/orders", id)
	key := map[string]string{"account": fakeapi.Shop, "client_id": fake.ClientID, "client_secret": fake.ClientSecret}
	e.sendForm(shop, key, nil, "same-origin")
	m := reDraft.FindStringSubmatch(e.look(shop))
	e.press(shop+"/confirm", url.Values{"id": {m[1]}})
	if _, err := load.RunDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	was, _ := e.st.Connection(t.Context(), id, "orders", false)
	days, _ := e.st.SourceDays(t.Context(), was.ID, false)
	if len(days) == 0 {
		t.Fatal("nothing loaded")
	}
	// The same shop with a new key goes on with what is there.
	e.sendForm(shop, key, nil, "same-origin")
	m = reDraft.FindStringSubmatch(e.look(shop))
	e.press(shop+"/confirm", url.Values{"id": {m[1]}})
	if now, _ := e.st.Connection(t.Context(), id, "orders", false); now.ID != was.ID {
		t.Error("a new key threw the loaded days away")
	}
	// Another shop starts anew, after a warning.
	key["account"] = "another-shop.myshopify.com"
	e.sendForm(shop, key, nil, "same-origin")
	page := e.look(shop)
	if !strings.Contains(page, "another shop than the one connected now") {
		t.Error("no warning about another shop")
	}
	m = reDraft.FindStringSubmatch(page)
	e.press(shop+"/confirm", url.Values{"id": {m[1]}})
	now, _ := e.st.Connection(t.Context(), id, "orders", false)
	if days, _ := e.st.SourceDays(t.Context(), now.ID, false); now.ID == was.ID || len(days) != 0 {
		t.Error("the orders of two shops are mixed")
	}
	// Forgotten by hand, and by itself after an hour.
	e.sendForm(shop, key, nil, "same-origin")
	e.press(shop+"/cancel", nil)
	if _, err := e.st.Connection(t.Context(), id, "orders", true); err != store.ErrNotFound {
		t.Error("the key is still there")
	}
	e.sendForm(shop, key, nil, "same-origin")
	if err := e.st.DropDrafts(t.Context(), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Connection(t.Context(), id, "orders", true); err != nil {
		t.Error("a fresh draft is gone")
	}
	e.st.DropDrafts(t.Context(), time.Now().Add(time.Second))
	if _, err := e.st.Connection(t.Context(), id, "orders", true); err != store.ErrNotFound {
		t.Error("an old draft is still there")
	}
}
