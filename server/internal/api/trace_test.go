package api_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func TestTraceOneOrder(t *testing.T) {
	e := newEnv(t)
	base := "/projects/" + itoa(int64(e.create()["id"].(float64))) + "/recon"
	_, page := e.page(base)
	mustContain(t, page, base+"/trace", "Trace one order")
	send := func(site, exported string) (*http.Response, string) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		mw.WriteField("order", "900001")
		mw.WriteField("exported", exported)
		for key, content := range map[string]string{"orders": shopFile, "ga4": reportFile, "browser": "transaction_id,value,currency,timestamp\n900001,20,USD,2026-12-01T03:01:00Z\n"} {
			w, _ := mw.CreateFormFile(key, key+".csv")
			w.Write([]byte(strings.ReplaceAll(content, "2026", "2020")))
		}
		mw.Close()
		req, _ := http.NewRequest("POST", e.srv.URL+base+"/trace", &b)
		req.SetBasicAuth("", token)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Sec-Fetch-Site", site)
		return e.send(req)
	}
	if resp, _ := send("cross-site", "2020-12-10T11:00"); resp.StatusCode != 403 {
		t.Fatal(resp.Status)
	}
	if resp, _ := send("same-origin", "bad"); resp.StatusCode != 422 {
		t.Fatal(resp.Status)
	}
	resp, page := send("same-origin", "2020-12-10T11:00")
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status, page)
	}
	mustContain(t, page, "Store order", "Browser · GA4", "GA4 report", "•••001")
	for _, s := range []string{"900001", "ann.example@mail.test", "900003"} {
		if strings.Contains(page, s) || strings.Contains(e.onDisk(), s) {
			t.Fatal("leaked upload data", s)
		}
	}
}
