package api_test

import (
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"

	_ "modernc.org/sqlite"
)

// Phones send no purchase for three days. What the checks of the site saw around the first day is named, and what they
// saw at another time, on another device or about another tool is not.
func TestWhereToLookFirst(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tagproof.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sc, log, hub, data := &testutil.Scanner{}, slog.New(slog.NewTextHandler(io.Discard, nil)), ingest.NewHub(), t.TempDir()
	srv := httptest.NewServer((&api.Server{Store: st, Scanner: sc, Token: token, Log: log, Ingest: hub, DataDir: data}).Handler())
	t.Cleanup(srv.Close)
	e := &env{t: t, srv: srv, st: st, sc: sc, hub: hub, data: data, w: &worker.Worker{Name: "w", Store: st, Scanner: sc, DataDir: t.TempDir(), Log: log, Ingest: hub}}
	e.create()

	var shop, ga4 strings.Builder
	shop.WriteString("Id,Created at,Currency,Total,Device\n")
	ga4.WriteString("transaction_id,value,currency,timestamp\n")
	for i := range 200 {
		day, device := 1+i/10, []string{"desktop", "mobile"}[i%2]
		at := time.Date(2026, 9, day, 8, i%10, 0, 0, time.UTC).Format(time.RFC3339)
		fmt.Fprintf(&shop, "%d,%s,USD,10.00,%s\n", 5000+i, at, device)
		if device == "desktop" || day < 11 || day > 13 {
			fmt.Fprintf(&ga4, "%d,10.00,USD,%s\n", 5000+i, at)
		}
	}
	for slot, csv := range map[string]string{"orders": shop.String(), "tracked-ga4": ga4.String()} {
		if resp, body := e.put("/api/projects/1/recon/files/"+slot, "text/csv", []byte(csv)); resp.StatusCode != 200 {
			t.Fatal(body)
		}
	}
	compare := func() string {
		t.Helper()
		if _, _, err := st.EnqueueRecon(t.Context(), 1, "manual"); err != nil {
			t.Fatal(err)
		}
		if ok, err := e.runner().RunNext(t.Context()); !ok || err != nil {
			t.Fatal(ok, err)
		}
		_, page := e.page(fmt.Sprintf("/recon-runs/%d", lastRecon(t, st)))
		return page
	}
	page := compare()
	mustContain(t, page, "Where to look first", "All orders of these days: 15 of 30 orders missing, 11 Sep 2026 to 13 Sep 2026", "About 15 more than usual, order value 150.00 USD.",
		"Mostly device mobile: 15 of 15.", "Device mobile: 15 of 100 orders missing, most of them 11 Sep 2026 to 13 Sep 2026", "Lines of the orders file to follow: 131, 129, 127.",
		"no finished check from that time that visits the shop the way these customers do")

	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A scan of these devices, then moved to the day it is about.
	scan := func(at, trigger, ref string, issues ...report.Issue) {
		t.Helper()
		sc.Results = []*report.Report{testutil.Report(issues...)}
		s, _, err := st.Enqueue(t.Context(), 1, trigger, ref)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := e.w.RunNext(t.Context()); !ok || err != nil {
			t.Fatal(ok, err)
		}
		when, _ := time.Parse("2006-01-02 15:04", at)
		for _, q := range []string{`UPDATE scans SET queued_at=?1, parts='[{"id":"0|desktop-chrome","state":"done"},{"id":"0|iphone","state":"done"}]' WHERE id=?2`,
			`UPDATE incidents SET first_at=?1 WHERE first_scan=?2`, `UPDATE incidents SET end_at=?1 WHERE end_scan=?2`} {
			if _, err := db.Exec(q, when.UnixMilli(), s.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	issue := func(name, device, tool string) report.Issue {
		x := testutil.Issue("Checkout|"+device+"|"+name+"|"+tool, "missing_event", "error")
		x.Device, x.Message = device, name
		return x
	}
	old := issue("known for weeks", "iphone", "ga4")
	scan("2026-08-20 06:00", "schedule", "", old)
	page = compare()
	mustContain(t, page, "no finished check from that time")
	scan("2026-09-10 16:20", "deploy", "GTM-DEMO version 48", old, issue("no checkout on phones", "iphone", "ga4"), issue("no checkout on computers", "desktop-chrome", "ga4"), issue("no checkout for Meta", "iphone", "meta"))
	scan("2026-09-19 06:00", "deploy", "GTM-DEMO version 49", old, issue("much later", "iphone", "ga4"))
	page = compare()
	mustContain(t, page, "Changed around then.", "GTM-DEMO version 48", "New in the checks around then.", "no checkout on phones", "a hint, not a proof")
	for _, not := range []string{"version 49", "known for weeks", "no checkout on computers", "no checkout for Meta", "much later", "no finished check"} {
		if strings.Contains(page, not) {
			t.Errorf("the page names %q", not)
		}
	}
}

func lastRecon(t *testing.T, st *store.Store) int64 {
	t.Helper()
	runs, err := st.ListReconRuns(t.Context(), 1, 1)
	if err != nil || len(runs) == 0 {
		t.Fatal(runs, err)
	}
	return runs[0].ID
}
