package api

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/health"
	"tagproof/server/internal/store"
)

// The page about this server: whether it does its work, not what the websites send.

var healthDays = []int{1, 7, 30}

func (s *Server) health(r *http.Request) (*health.Report, int, error) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || !slices.Contains(healthDays, days) {
		days = 7
	}
	rep, err := health.Look(r.Context(), s.Store, s.DataDir, s.Limits, time.Now().AddDate(0, 0, -days))
	return rep, days, err
}

func (s *Server) apiHealth(w http.ResponseWriter, r *http.Request) {
	rep, _, err := s.health(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, rep)
}

// seconds writes a time the way people say it.
func seconds(s float64) string {
	switch {
	case s < 1:
		return "under 1 s"
	case s < 90:
		return fmt.Sprintf("%.0f s", s)
	case s < 90*60:
		return fmt.Sprintf("%.0f min", s/60)
	}
	return fmt.Sprintf("%.1f h", s/3600)
}

func megabytes(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", n>>20)
}

type healthRow struct {
	health.Kind
	Name  string
	Other string // how many did not come to a result, by cause
}

type runRow struct {
	Name, Page, Cause string
	ID                int64
	At                time.Time
}

func runRows(list []store.Run) (out []runRow) {
	for _, x := range list {
		out = append(out, runRow{Name: upperFirst(health.Name(x.Kind, 1)), Page: health.Page(x), Cause: health.Cause(x.End), ID: x.JobID, At: x.StartedAt})
	}
	return out
}

func (s *Server) uiHealth(w http.ResponseWriter, r *http.Request) {
	rep, days, err := s.health(r)
	if err != nil {
		s.Log.Error("health", "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	var rows []healthRow
	total := 0
	for _, k := range rep.Kinds {
		row := healthRow{Kind: k, Name: upperFirst(health.Name(k.Kind, 2))}
		var parts []string
		for _, end := range []string{store.EndTimeout, store.EndCrashed, store.EndInternal, store.EndStuck, store.EndStopped, store.EndConfig, store.EndSite, store.EndCancelled} {
			if n := k.Ends[end]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, health.Cause(end)))
			}
		}
		row.Other = strings.Join(parts, ", ")
		total += k.Done + k.Failed + k.Cancelled
		rows = append(rows, row)
	}
	d := s.page(r, "This server", "about")
	d["R"], d["Rows"], d["Total"], d["Days"], d["AllDays"], d["Failed"], d["Running"] = rep, rows, total, days, healthDays, runRows(rep.Failed), runRows(rep.Running)
	s.render(w, "health", d)
}

// serverTrouble is the warning on the first page of the workspace: the server does not do its work.
func (s *Server) serverTrouble(r *http.Request) string {
	rep, err := health.Look(r.Context(), s.Store, s.DataDir, s.Limits, time.Now().AddDate(0, 0, -1))
	if err != nil {
		s.Log.Error("health", "err", err)
		return ""
	}
	for _, a := range rep.Advice {
		if a.Bad {
			return a.What
		}
	}
	return ""
}
