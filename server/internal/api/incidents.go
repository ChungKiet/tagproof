package api

import (
	"fmt"
	"net/http"
	"strings"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

// What is wrong now and since when, next to what a single scan found.

// problemRow is one problem of a project on the page. A problem in several steps is one row.
type problemRow struct {
	store.Incident
	Steps []int
	Label string
}

func (p problemRow) StepText() string {
	var n []string
	for _, s := range p.Steps {
		if s > 0 {
			n = append(n, fmt.Sprint(s))
		}
	}
	switch len(n) {
	case 0:
		return ""
	case 1:
		return "step " + n[0]
	}
	return "steps " + strings.Join(n, ", ")
}

// problemRows puts the steps of a problem together when they have the same history.
func problemRows(list []store.Incident) (out []problemRow) {
	at := map[string]int{}
	for _, x := range list {
		key := fmt.Sprint(x.Fingerprint, x.State, x.FirstScan, x.EndScan, x.Clean, x.Note)
		if i, ok := at[key]; ok {
			out[i].Steps = append(out[i].Steps, x.Step)
			continue
		}
		label := ruleLabel(x.Rule)
		if x.Kind == store.KindScanner {
			label = "No result"
		}
		at[key] = len(out)
		out = append(out, problemRow{Incident: x, Steps: []int{x.Step}, Label: label})
	}
	return out
}

const maxIncidents = 500

func (s *Server) uiProblems(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	open, err := s.Store.Incidents(r.Context(), p.ID, true, maxIncidents)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	ended, err := s.Store.Incidents(r.Context(), p.ID, false, 100)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r, "Problems · "+p.Name, "projects")
	var wrong, unchecked []problemRow
	for _, x := range problemRows(open) {
		if x.Rule == diff.NotChecked {
			unchecked = append(unchecked, x)
		} else {
			wrong = append(wrong, x)
		}
	}
	if sc, err := s.Store.LatestScan(r.Context(), p.ID); err == nil {
		d["Latest"] = sc
	}
	d["Project"], d["Tab"], d["Wrong"], d["Unchecked"], d["Ended"] = p, "problems", wrong, unchecked, problemRows(ended)
	s.render(w, "problems", d)
}

func (s *Server) apiIncidents(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	open, err := s.Store.Incidents(r.Context(), p.ID, true, maxIncidents)
	if err != nil {
		s.fail(w, err)
		return
	}
	ended, err := s.Store.Incidents(r.Context(), p.ID, false, 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"open": open, "ended": ended})
}
