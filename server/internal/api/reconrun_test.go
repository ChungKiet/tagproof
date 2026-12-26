package api_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// From a number to the orders behind it, with the control files of internal/recon.
func TestOrderByOrder(t *testing.T) {
	e := newEnv(t)
	e.create()
	run := func(folder string) {
		t.Helper()
		for slot, name := range map[string]string{"orders": "orders.csv", "tracked-ga4": "ga4.csv"} {
			b, err := os.ReadFile(filepath.Join("..", "recon", "testdata", folder, name))
			if err != nil {
				t.Fatal(err)
			}
			if resp, body := e.put("/api/projects/1/recon/files/"+slot, "text/csv", b); resp.StatusCode != 200 {
				t.Fatal(body)
			}
		}
		if _, _, err := e.st.EnqueueRecon(t.Context(), 1, "manual"); err != nil {
			t.Fatal(err)
		}
		if ok, err := e.runner().RunNext(t.Context()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	run("orders110")
	_, page := e.page("/projects/1/recon")
	mustContain(t, page, "92.0%", `href="/recon-runs/1#ga4-missing"`, "8 without a purchase", "order value 397.44 USD", "2 received twice", "chance alone moves the share between 85.0 and 95.9%")

	_, page = e.page("/recon-runs/1")
	mustContain(t, page, "92 of 100 orders received, 92.0%", "How the 100 came about", "Orders in the file", `href="#ga4-excluded"`, "<u>-10</u>", `Joined on the column "Id"`,
		`id="ga4-missing"`, `id="ga4-repeat"`, `id="ga4-unknown"`, `id="ga4-excluded"`, `id="ga4-excluded_hits"`, "To look at", "Not clear", "Explained", "the id says it is a test")
	orders, _ := os.ReadFile("../recon/testdata/orders110/orders.csv")
	for _, id := range regexp.MustCompile(`58908\d{8}|#2\d{3}`).FindAllString(string(orders), -1) {
		if strings.Contains(page, id) {
			t.Fatalf("the whole id %s is on the page", id)
		}
	}
	// Every link inside the page leads somewhere.
	for _, m := range regexp.MustCompile(`href="#([\w-]+)"`).FindAllStringSubmatch(page, -1) {
		if !strings.Contains(page, `id="`+m[1]+`"`) && m[1] != "main" {
			t.Errorf("#%s leads nowhere", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?i)[^<>]*(lost|lose|loss)[^<>]*`).FindAllString(page, -1) {
		t.Errorf("the page speaks of a loss: %s", m)
	}
	resp, page := e.page("/recon-runs/1?group=ga4-missing")
	if resp.StatusCode != 200 || strings.Count(page, "USD</td>") != 8 {
		t.Errorf("%d, %d orders", resp.StatusCode, strings.Count(page, "USD</td>"))
	}
	for _, bad := range []string{"/recon-runs/1?group=ga4-nothing", "/recon-runs/99", "/recon-runs/x"} {
		if resp, _ := e.page(bad); resp.StatusCode != 404 {
			t.Errorf("%s: %d", bad, resp.StatusCode)
		}
	}
	if code, _, _ := e.open("/recon-runs/1"); code == 200 {
		t.Error("the page is open without a sign-in")
	}

	run("edges")
	_, page = e.page("/recon-runs/2")
	mustContain(t, page, "11 of 14 orders received", "Rows of the orders file without an order id", "Lines: ", "same number apart from leading zeros", "its lines say both paid and cancelled", "its lines give different totals", "refunded 10.00 USD")

	// Without ids: locked, said on both pages, and no share is shown.
	if resp, body := e.put("/api/projects/1/recon/files/tracked-ga4", "text/csv", []byte("date,purchases,value\n20261210,14,500\n")); resp.StatusCode != 200 {
		t.Fatal(body)
	}
	e.st.EnqueueRecon(t.Context(), 1, "manual")
	e.runner().RunNext(t.Context())
	_, page = e.page("/projects/1/recon")
	mustContain(t, page, "Not compared", "no column with an order id", "What this means")
	_, page = e.page("/recon-runs/3")
	mustContain(t, page, "Without the right ids there is no comparison per order", "never used to guess")

	// A run of an earlier version says so instead of showing empty lists.
	got, _ := e.st.GetReconRun(t.Context(), 3)
	os.WriteFile(filepath.Join(got.ReportDir, "report.json"), []byte(`{"title":"x","reconciliation":{"orders":9,"revenue":4.5,"destinations":[{"name":"ga4","value_gap":3.2}]}}`), 0o644)
	_, page = e.page("/recon-runs/3")
	mustContain(t, page, "from an earlier version")
}
