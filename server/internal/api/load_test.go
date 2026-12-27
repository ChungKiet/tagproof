package api_test

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tagproof/server/internal/api"
	"tagproof/server/internal/report"
	"tagproof/server/internal/store"
	"tagproof/server/internal/testutil"
	"tagproof/server/internal/worker"
)

// Is SQLite enough? Twenty agencies with ten shops each and a long history; their people open pages as fast as the
// answers come while scans are started, evaluated and saved. Not part of the normal run:
//
//	TAGPROOF_LOAD=1 go test ./internal/api -run TestLoad -v
//
// docs/workspaces.md has the numbers and what they mean.
func TestLoad(t *testing.T) {
	if os.Getenv("TAGPROOF_LOAD") == "" {
		t.Skip("set TAGPROOF_LOAD=1")
	}
	number := func(name string, or int) int {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			return n
		}
		return or
	}
	workspaces, shops, history := number("LOAD_WORKSPACES", 20), 10, number("LOAD_SCANS", 500)
	readers, scanning, length := number("LOAD_READERS", 20), number("LOAD_WORKERS", 4), time.Duration(number("LOAD_SECONDS", 20))*time.Second

	ctx, data := t.Context(), t.TempDir()
	st, err := store.Open(filepath.Join(data, "tagproof.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rep := testutil.Report(testutil.Issue("a", "missing_event", "error"), testutil.Issue("b", "duplicate_event", "error"), testutil.Issue("c", "wrong_type", "warning"))
	srv := httptest.NewServer((&api.Server{Store: st, Scanner: &testutil.Scanner{}, Token: token, PublicURL: "https://tp.example.com", Log: log, DataDir: data}).Handler())
	defer srv.Close()

	type agency struct {
		cookie   string
		projects []int64
		in       context.Context
	}
	var all []agency
	for i := range workspaces {
		ws, err := st.CreateWorkspace(ctx, fmt.Sprintf("Agency %d", i))
		if err != nil {
			t.Fatal(err)
		}
		tok, _ := st.NewInvite(ctx, ws.ID, fmt.Sprintf("a%d@example.com", i), store.Owner, "load", time.Now().Add(time.Hour))
		u, _, err := st.AcceptInvite(ctx, tok, nil, "", "none")
		if err != nil {
			t.Fatal(err)
		}
		session, err := st.NewSession(ctx, u.ID, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		a := agency{cookie: "tagproof_session=u." + session, in: store.In(ctx, ws.ID)}
		for k := range shops {
			p := &store.Project{Name: fmt.Sprintf("Shop %d", k), Journeys: "base_url: http://x\njourneys: []", Plan: "name: x"}
			if err := st.CreateProject(a.in, p); err != nil {
				t.Fatal(err)
			}
			a.projects = append(a.projects, p.ID)
		}
		all = append(all, a)
	}
	began := time.Now()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data, "tagproof.db")+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{ // an hourly scan with three findings and twelve kinds of events
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?1)
			INSERT INTO scans (project_id, status, trigger, queued_at, started_at, finished_at, runs, hits, errors, warnings, told)
			SELECT p.id, 'failed', 'schedule', ?2-(?1-i+1)*3600000, ?2-(?1-i+1)*3600000+1000, ?2-(?1-i+1)*3600000+60000, 4, 90, 2, 1, 1 FROM projects p, n ORDER BY i, p.id`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 3)
			INSERT INTO issues (scan_id, fingerprint, rule, severity, journey, device, message) SELECT s.id, 'f'||i, 'missing_event', 'error', 'Checkout', 'desktop-chrome', 'The event purchase was not sent' FROM scans s, n WHERE ?1>0 AND ?2>0`,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 12)
			INSERT INTO event_counts (scan_id, journey, device, destination, event, count) SELECT s.id, 'Checkout', 'desktop-chrome', 'ga4', 'event_'||i, 1+(s.id%3) FROM scans s, n WHERE ?1>0 AND ?2>0`,
	} {
		if _, err := db.ExecContext(ctx, q, history, time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	info, _ := os.Stat(filepath.Join(data, "tagproof.db"))
	t.Logf("%d workspaces, %d projects, %d scans, database %.0f MB, filled in %s", workspaces, workspaces*shops, workspaces*shops*history, float64(info.Size())/1e6, time.Since(began).Round(time.Millisecond))

	var mu sync.Mutex
	took := map[string][]time.Duration{}
	var scans, bad atomic.Int64
	until, wg := time.Now().Add(length), sync.WaitGroup{}
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: readers}}
	for range readers {
		wg.Go(func() {
			for time.Now().Before(until) {
				a := all[rand.IntN(len(all))]
				kind, path := "list of projects", "/"
				switch rand.IntN(4) {
				case 0:
					kind, path = "project", fmt.Sprintf("/projects/%d", a.projects[rand.IntN(shops)])
				case 1:
					kind, path = "problems", fmt.Sprintf("/projects/%d/problems", a.projects[rand.IntN(shops)])
				case 2:
					kind, path = "team", "/team"
				}
				req, _ := http.NewRequest("GET", srv.URL+path, nil)
				req.Header.Set("Cookie", a.cookie)
				t0 := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					bad.Add(1)
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 {
					bad.Add(1)
				}
				mu.Lock()
				took[kind] = append(took[kind], time.Since(t0))
				mu.Unlock()
			}
		})
	}
	for i := range scanning {
		wg.Go(func() {
			w := &worker.Worker{Name: fmt.Sprint("w", i), Store: st, Scanner: &testutil.Scanner{Results: []*report.Report{rep}}, DataDir: data, Log: log, PublicURL: "https://tp.example.com"}
			for time.Now().Before(until) {
				a := all[rand.IntN(len(all))]
				t0 := time.Now()
				if _, _, err := st.Enqueue(a.in, a.projects[rand.IntN(shops)], "manual", ""); err != nil {
					bad.Add(1)
					t.Log(err)
				}
				mu.Lock()
				took["(start a scan)"] = append(took["(start a scan)"], time.Since(t0))
				mu.Unlock()
				if ok, err := w.RunNext(ctx); err != nil {
					bad.Add(1)
					t.Log(err)
				} else if ok {
					scans.Add(1)
				}
			}
		})
	}
	wg.Wait()
	pages := 0
	for _, kind := range []string{"list of projects", "project", "problems", "team", "(start a scan)"} {
		d := took[kind]
		if len(d) == 0 {
			t.Fatal("nothing measured for", kind)
		}
		slices.Sort(d)
		if kind[0] != '(' {
			pages += len(d)
		}
		t.Logf("%-18s n %6d  p50 %8s  p95 %8s  max %8s", kind, len(d), d[len(d)/2].Round(100*time.Microsecond), d[len(d)*95/100].Round(100*time.Microsecond), d[len(d)-1].Round(100*time.Microsecond))
	}
	t.Logf("%.0f pages/s and %.1f scans/s at once, %d failed", float64(pages)/length.Seconds(), float64(scans.Load())/length.Seconds(), bad.Load())
	if bad.Load() > 0 {
		t.Error("something failed under load")
	}
}
