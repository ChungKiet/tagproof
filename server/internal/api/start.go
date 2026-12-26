package api

import (
	"errors"
	"net/http"

	"tagproof/server/internal/store"
)

// uiStart offers the four checks and says what each one needs and leaves out.
func (s *Server) uiStart(w http.ResponseWriter, r *http.Request) {
	const show = 5
	projects, err1 := s.Store.ListProjects(r.Context())
	all, err2 := s.Store.ListAudits(r.Context(), 100)
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	var audits []store.Audit
	seen := map[string]bool{}
	for i := range all { // newest first: an older audit of the same site is no baseline
		a := &all[i]
		if len(audits) == show {
			break
		}
		if !a.Done() || seen[a.URL] {
			continue
		}
		seen[a.URL] = true
		if a.ProjectID == 0 && a.ForProject == 0 && s.auditView(a).CanFollow {
			audits = append(audits, *a)
		}
	}
	d := s.page(r, "What do you want to check?", "new")
	d["Projects"], d["MoreProjects"], d["Audits"] = projects[:min(show, len(projects))], len(projects) > show, audits
	s.render(w, "start", d)
}
