package api_test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/tidy"
)

// upload sends a file the way the import page does and returns where it leads.
func (e *env) upload(path, name, content, site string) (*http.Response, string) {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write([]byte(content))
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+path, &b)
	req.SetBasicAuth("", token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", site)
	return e.send(req)
}

var (
	reHidden = regexp.MustCompile(`<input type="hidden" name="(file|seen)" value="([^"]*)">`)
	reSelect = regexp.MustCompile(`(?s)<select id="[^"]*" name="([^"]+)".*?</select>`)
	reChosen = regexp.MustCompile(`<option(?: value="([^"]*)")? selected>([^<]*)`)
)

// saved is what the browser sends when the page is saved as it is.
func fieldsOnPage(page string) url.Values {
	v := url.Values{}
	for _, m := range reHidden.FindAllStringSubmatch(page, -1) {
		v.Set(m[1], strings.NewReplacer("&#43;", "+", "&amp;", "&", "&#34;", `"`, "&#39;", "'").Replace(m[2]))
	}
	for _, m := range reSelect.FindAllStringSubmatch(page, -1) {
		v.Set(m[1], "")
		if c := reChosen.FindStringSubmatch(m[0]); c != nil {
			v.Set(m[1], c[2])
		}
	}
	return v
}

func (e *env) onDisk() string {
	var all strings.Builder
	filepath.WalkDir(e.data, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(path)
			all.WriteString(filepath.Base(path) + "\n" + string(b) + "\n")
		}
		return nil
	})
	return all.String()
}

const shopFile = "Name,Email,Financial Status,Created at,Currency,Subtotal,Total,Lineitem name,Billing Name,Billing Street,Phone,Id\n" +
	"#1001,ann.example@mail.test,paid,2026-12-01 10:00:00 +0700,USD,20.00,25.00,Cup,Ann Example,\"1 Long Street\nFloor 2\",+1 555 0100,900001\n" +
	"#1002,bob.example@mail.test,paid,2026-12-02 11:00:00 +0700,USD,10.00,15.00,Mug,Bob Example,2 Short Street,+1 555 0101,900002\n" +
	"#1003,cy.example@mail.test,paid,2026-12-03 11:00:00 +0700,USD,30.00,35.00,Mug,Cy Example,3 Short Street,+1 555 0102,900003\n"

const reportFile = "# Transactions\n# Start date: 20261201\n# End date: 20261203\nTransaction ID,Ecommerce purchases,Purchase revenue\n900001,1,20\n900003,1,30\n"

func TestImportStepByStep(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	base := "/projects/" + id + "/recon/import"

	_, page := e.page("/projects/" + id + "/recon")
	mustContain(t, page, `href="`+base+`/orders"`)
	_, page = e.page(base + "/orders")
	mustContain(t, page, "Orders by date", "WooCommerce", "are not stored", `aria-current="step"`)
	_, page = e.page(base)
	mustContain(t, page, "Both files are needed", "disabled")

	if resp, _ := e.upload(base+"/orders", "orders.csv", shopFile, "cross-site"); resp.StatusCode != 403 {
		t.Fatalf("another site can upload: %d", resp.StatusCode)
	}
	resp, body := e.upload(base+"/orders", "orders.csv", shopFile, "same-origin")
	at := resp.Header.Get("Location")
	if resp.StatusCode != 303 || !strings.HasPrefix(at, base+"/orders?file=") {
		t.Fatalf("upload: %d %q %s", resp.StatusCode, at, body)
	}
	_, page = e.page(at)
	mustContain(t, page, "3 orders", "2026-12-01 to 2026-12-03", "<b>Not stored:</b> Email, Lineitem name, Billing Name, Billing Street, Phone.", "Save this file", "the one the tool received is used")
	for _, secret := range []string{"Example", "@mail", "Long Street", "555 01", "900001", "#1001"} {
		if strings.Contains(page, secret) {
			t.Errorf("the page shows %q", secret)
		}
	}

	// Other columns than those on the page are looked at before they are saved.
	form := fieldsOnPage(page)
	form.Set("c_revenue", "Subtotal")
	resp, _ = e.form(base+"/orders/save", form, "same-origin")
	if at := resp.Header.Get("Location"); resp.StatusCode != 303 || !strings.Contains(at, "changed=1") || !strings.Contains(at, "c_revenue=Subtotal") {
		t.Fatalf("columns nobody has seen: %d %q", resp.StatusCode, at)
	} else if _, page := e.page(at); !strings.Contains(page, "Nothing is saved yet") || !strings.Contains(page, `<td class="r num">20.00</td><td class="r num">20.00</td>`) {
		t.Fatal("the page does not show what the other column holds")
	}

	if resp, _ := e.form(base+"/orders/save", fieldsOnPage(page), "cross-site"); resp.StatusCode != 403 {
		t.Fatalf("another site can save: %d", resp.StatusCode)
	}
	resp, body = e.form(base+"/orders/save", fieldsOnPage(page), "same-origin")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != base+"/tracked-ga4?done=file-saved" {
		t.Fatalf("save: %d %q %s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	disk := e.onDisk()
	for _, secret := range []string{"xample", "@", "Street", "555 01", "Mug", ".staged"} {
		if strings.Contains(disk, secret) {
			t.Errorf("still on disk: %q", secret)
		}
	}
	mustContain(t, disk, "900001", "tagproof_line")

	// The report of GA4: its days are in the heading, its time zone is asked for.
	resp, _ = e.upload(base+"/tracked-ga4", "Transactions.csv", reportFile, "same-origin")
	_, page = e.page(resp.Header.Get("Location"))
	mustContain(t, page, "2 purchases", "2026-12-01 to 2026-12-03", "Time zone of the GA4 property")
	form = fieldsOnPage(page)
	form.Set("zone", "Asia/Ho_Chi_Minh")
	resp, _ = e.form(base+"/tracked-ga4/save", form, "same-origin")
	_, page = e.page(resp.Header.Get("Location"))
	resp, _ = e.form(base+"/tracked-ga4/save", fieldsOnPage(page), "same-origin")
	if resp.Header.Get("Location") != base+"?done=file-saved" {
		t.Fatalf("after both files: %q", resp.Header.Get("Location"))
	}
	cfg, err := e.st.GetReconConfig(t.Context(), mustID(t, id))
	if err != nil || len(cfg.Sources) != 2 || cfg.Sources[1].Zone != "Asia/Ho_Chi_Minh" || len(cfg.Sources[0].Columns) != 0 || cfg.Sources[0].Count != 3 {
		t.Fatalf("sources: %+v %v", cfg, err)
	}
	_, page = e.page(base)
	mustContain(t, page, "<b>3 orders</b>, 2026-12-01 to 2026-12-03", "<b>2 purchases</b>")
	if strings.Contains(page, "disabled") || strings.Contains(page, "day in common") {
		t.Fatal("two good files cannot be compared")
	}

	// The comparison finds the order that is missing, by the line of the owner's own file.
	resp, _ = e.form("/projects/"+id+"/recon/run", url.Values{}, "same-origin")
	if resp.StatusCode != 303 {
		t.Fatalf("compare: %d", resp.StatusCode)
	}
	if ok, err := e.runner().RunNext(t.Context()); !ok || err != nil {
		t.Fatalf("run: %v %v", ok, err)
	}
	_, page = e.page("/recon-runs/1")
	mustContain(t, page, "Orders without a purchase in GA4", "•••002</td><td class=\"num\">4</td>")
}

func TestImportShowsWhatIsWrong(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	base := "/projects/" + id + "/recon/import"
	look := func(slot, name, content string) string {
		t.Helper()
		resp, body := e.upload(base+"/"+slot, name, content, "same-origin")
		if resp.StatusCode != 303 {
			t.Fatalf("%s: %d %s", name, resp.StatusCode, body)
		}
		_, page := e.page(resp.Header.Get("Location"))
		return page
	}
	save := func(slot, page string) (*http.Response, string) {
		return e.form(base+"/"+slot+"/save", fieldsOnPage(page), "same-origin")
	}

	// Lines that cannot be read are listed, with their number and without what a mixed-up column may hold.
	bad := look("orders", "a.csv", "order_id,created_at,total\n1,2026-12-01,5\n2,Ann Example,5\n3,2026-12-02,many\n")
	mustContain(t, bad, "Lines that cannot be read", `<td class="num">3</td><td>created_at</td>`, `<td class="num">4</td><td>total</td>`)
	if strings.Contains(bad, "Save this file") || strings.Contains(bad, "Example") {
		t.Fatal("a file with broken lines can be saved, or a name is shown")
	}
	if resp, _ := save("orders", bad); resp.StatusCode != 422 {
		t.Fatalf("a file with broken lines was saved: %d", resp.StatusCode)
	}

	// Names nobody can guess: the page asks, and the choice holds for the next file of that shop.
	page := look("orders", "b.csv", "No.;Bought;Paid\nA-1;2026-12-01;12,50\nA-2;2026-12-02;24,00\n")
	mustContain(t, page, "No column was recognised as order number or order placed at or order total")
	form := fieldsOnPage(page)
	form.Set("c_id", "No.")
	form.Set("c_created", "Bought")
	form.Set("c_revenue", "Paid")
	_, page = e.page(base + "/orders?" + form.Encode())
	mustContain(t, page, "2 orders", `<td class="r num">12.50</td>`, "Its times are in")
	if resp, body := save("orders", page); resp.StatusCode != 303 {
		t.Fatalf("save: %d %s", resp.StatusCode, body)
	}
	if resp, body := e.put("/api/projects/"+id+"/recon/files/orders", "text/csv", []byte("No.;Bought;Paid\nA-9;2026-12-05;1,00\n")); resp.StatusCode != 200 || !strings.Contains(body, `"Bought"`) {
		t.Fatalf("the next file is not read the same way: %d %s", resp.StatusCode, body)
	}
	if resp, body := e.put("/api/projects/"+id+"/recon/files/orders", "text/csv", []byte("order_id,created_at,total\n1,2026-12-05,1\n")); resp.StatusCode != 400 || !strings.Contains(body, "is not in the file") {
		t.Fatalf("a file without the chosen columns: %d %s", resp.StatusCode, body)
	}
	// Import with other names again: the old choice does not stand in the way.
	mustContain(t, look("orders", "c.csv", "order_id,created_at,total\n1,2026-12-05,1\n"), "1 order<", "Save this file")

	// No order number: said before and after saving.
	page = look("tracked-meta", "meta.csv", "date,value\n2026-12-01,5\n")
	mustContain(t, page, "No order number, so no comparison order by order")
	save("tracked-meta", page)
	_, page = e.page(base)
	mustContain(t, page, "no order numbers")

	// Other days.
	page = look("tracked-ga4", "ga4.csv", "transaction_id,value,timestamp\n1,5,2026-11-01T00:00:00Z\n")
	save("tracked-ga4", page)
	_, page = e.page(base)
	mustContain(t, page, "GA4: the files have no day in common")

	for _, x := range [][3]string{{"orders", "x.xlsx", "a"}, {"orders", "x.jsonl", "{}"}, {"orders", "x.csv", ""}} {
		if resp, _ := e.upload(base+"/"+x[0], x[1], x[2], "same-origin"); resp.StatusCode != 422 {
			t.Errorf("%s accepted: %d", x[1], resp.StatusCode)
		}
	}
	mustContain(t, look("orders", "x.csv", "\x00\x01\x02"), "The file cannot be used like this")
	for _, slot := range []string{"daily", "secrets", "tracked-"} {
		if resp, _ := e.page(base + "/" + slot); resp.StatusCode != 404 {
			t.Errorf("%s: %d", slot, resp.StatusCode)
		}
	}
	// The name of the waiting file comes from the address of the page.
	for _, token := range []string{"../../../tagproof.db", "..%2Forders.csv", "orders.csv", strings.Repeat("a", 26) + ".csv"} {
		_, page := e.page(base + "/orders?file=" + url.QueryEscape(token))
		if strings.Contains(page, "Which column is what") {
			t.Errorf("%q was opened", token)
		}
	}
	if resp, _ := e.page(base + "-tool?tool=TikTok"); resp.StatusCode != 303 || resp.Header.Get("Location") != base+"/tracked-tiktok" {
		t.Errorf("another tool: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// A file that nobody saves still holds names and addresses. It goes when it is discarded, replaced or an hour old.
func TestWaitingFilesGo(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	base := "/projects/" + id + "/recon/import/orders"
	waiting := func() []string {
		f, _ := filepath.Glob(filepath.Join(e.data, "recon", id, "files", ".staged-*"))
		return f
	}
	e.upload(base, "a.csv", shopFile, "same-origin")
	e.upload(base, "b.csv", shopFile, "same-origin")
	if n := len(waiting()); n != 1 {
		t.Fatalf("%d files wait after a second upload", n)
	}
	e.form(base+"/discard", url.Values{}, "same-origin")
	if n := len(waiting()); n != 0 {
		t.Fatalf("%d files wait after they were discarded", n)
	}
	resp, _ := e.upload(base, "a.csv", shopFile, "same-origin")
	old := time.Now().Add(-61 * time.Minute)
	if err := os.Chtimes(waiting()[0], old, old); err != nil {
		t.Fatal(err)
	}
	_, page := e.page(resp.Header.Get("Location"))
	mustContain(t, page, "no longer kept")
	k := &tidy.Keeper{Store: e.st, DataDir: e.data, Log: slog.New(slog.DiscardHandler)}
	if err := k.Run(t.Context(), time.Now()); err != nil || len(waiting()) != 0 {
		t.Fatalf("still there: %v %v", waiting(), err)
	}
}

// A connection that breaks in the middle of an upload leaves the file that was there, and nothing of the new one.
func TestUploadBreaksOff(t *testing.T) {
	e := newEnv(t)
	id := itoa(int64(e.create()["id"].(float64)))
	good, half := []byte(shopFile), strings.Repeat("#9999,,paid,2026-12-01 10:00:00 +0700,USD,1.00,1.00,Cup,,,,999999\n", 2000)
	if resp, body := e.put("/api/projects/"+id+"/recon/files/orders", "text/csv", good); resp.StatusCode != 200 {
		t.Fatal(body)
	}
	before := e.onDisk()
	multi := "--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"orders.csv\"\r\nContent-Type: text/csv\r\n\r\n"
	for path, head := range map[string]string{
		"PUT /api/projects/" + id + "/recon/files/orders": "Content-Type: text/csv\r\nAuthorization: Bearer " + token,
		"POST /projects/" + id + "/recon/import/orders":   "Content-Type: multipart/form-data; boundary=b\r\nSec-Fetch-Site: same-origin\r\nAuthorization: Bearer " + token,
	} {
		c, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		body := strings.SplitN(shopFile, "\n", 2)[0] + "\n" + half
		if strings.HasPrefix(path, "POST") {
			body = multi + body
		}
		fmt.Fprintf(c, "%s HTTP/1.1\r\nHost: %s\r\n%s\r\nContent-Length: %d\r\n\r\n%s", path, c.RemoteAddr(), head, len(body)*3, body)
		c.(*net.TCPConn).CloseWrite()
		answer, _ := io.ReadAll(c)
		c.Close()
		if !strings.HasPrefix(string(answer), "HTTP/1.1 4") {
			t.Errorf("%s: %.80q", path, answer)
		}
	}
	if after := e.onDisk(); after != before {
		t.Errorf("the disk changed: %d bytes before, %d after", len(before), len(after))
	}
	// Once more, whole: it takes the place of the first.
	if resp, body := e.put("/api/projects/"+id+"/recon/files/orders", "text/csv", good); resp.StatusCode != 200 {
		t.Fatal(body)
	}
	if after := e.onDisk(); strings.Count(after, "900001") != strings.Count(before, "900001") {
		t.Error("the same file twice is there twice")
	}
}
