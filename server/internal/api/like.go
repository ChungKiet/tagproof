package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// A second shop with the rules of the first. The rules are copied, what gives access to the first shop is not: keys,
// addresses that carry a secret, who gets its alerts, the permission to order there, its approval and its results.

// liked is what the page says about where its answers come from.
type liked struct {
	ID              int64
	Name            string
	LeftOut, LookAt []string
}

// neverCopied is left behind by the service itself, next to what the CLI leaves out of the files.
var neverCopied = []string{"Alert addresses and webhooks, the deploy address, connected shops and accounts, uploaded orders and results."}

// likeOf reads the project somebody wants to start from. nil, nil: none was named. ErrNotFound covers those of others.
func (s *Server) likeOf(r *http.Request, site string) (*store.Project, *scanner.Preset, error) {
	id, err := strconv.ParseInt(r.FormValue("like"), 10, 64)
	if r.FormValue("like") == "" {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, store.ErrNotFound
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		return nil, nil, err
	}
	set, err := s.Scanner.Preset(r.Context(), p.Journeys, p.Plan, site)
	return p, set, err
}

func (s *Server) likeFailed(w http.ResponseWriter, r *http.Request, err error) {
	var cfg *scanner.ConfigError
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
	case errors.As(err, &cfg):
		http.Error(w, "The files of that project cannot be used: "+cfg.Msg, http.StatusUnprocessableEntity)
	default:
		s.Log.Error("preset", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// uiLike asks which shop to start from and what the new one is, and then offers the ways that exist for that site.
func (s *Server) uiLike(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ps, err := s.Store.ListProjects(ctx)
	if err != nil {
		s.broken(w, "projects", err)
		return
	}
	d := s.page(r, "Another shop with the same rules", "new")
	typed := r.URL.Query().Get("site")
	d["Projects"], d["Site"] = ps, typed
	from, _ := strconv.ParseInt(r.URL.Query().Get("like"), 10, 64)
	for i := range ps {
		if ps[i].ID == from {
			d["From"] = &ps[i]
		}
	}
	if typed != "" {
		site, err := siteURL(typed, s.AuditAllowPrivate)
		if err != nil {
			d["Error"] = err
			s.renderCode(w, http.StatusBadRequest, "like", d)
			return
		}
		d["URL"] = site
		as, err := s.Store.ListAudits(ctx, 200)
		if err != nil {
			s.broken(w, "audits", err)
			return
		}
		for i := range as {
			if host(as[i].URL) != host(site) {
				continue
			}
			if as[i].Active() {
				d["Running"] = &as[i]
			} else if as[i].Done() && as[i].ReportDir != "" {
				d["Audit"] = &as[i]
				break // the latest
			}
		}
	}
	s.render(w, "like", d)
}

// likeForm fills the form for a new project. nil: answered already.
func (s *Server) likeForm(w http.ResponseWriter, r *http.Request) (*projectInput, *liked) {
	site, err := siteURL(r.URL.Query().Get("site"), s.AuditAllowPrivate)
	if err != nil {
		http.Redirect(w, r, "/projects/like?like="+url.QueryEscape(r.URL.Query().Get("like")), http.StatusSeeOther)
		return nil, nil
	}
	if u, err := url.Parse(site); err == nil {
		site = u.Scheme + "://" + u.Host
	}
	p, set, err := s.likeOf(r, site)
	if err != nil {
		s.likeFailed(w, r, err)
		return nil, nil
	}
	server := p.IngestToken != ""
	in := &projectInput{Name: strings.TrimPrefix(host(site), "www."), BaseURL: site, Devices: p.Devices, Journeys: set.Journeys, Plan: set.Plan, Schedule: p.Schedule,
		ServerEvents: &server, WatchChanges: &p.WatchChanges, Timezone: &p.Timezone, DeployDelay: &p.DeployDelay}
	return in, &liked{p.ID, p.Name, append(set.LeftOut, neverCopied...), set.LookAt}
}

// likePlan takes the rules of a project over into the requirements form of an audit. They stay suggestions until approved.
func likePlan(f *planForm, p *store.Project, c scanner.PlanChoices) *liked {
	f.Actions, f.Value, f.Currency, f.Items, f.Once, f.Consent = c.Actions, c.Value, c.Currency, c.Items, c.Once, c.Consent
	if len(c.Devices) > 0 {
		f.Devices = c.Devices
	}
	if p.Schedule != "" {
		f.When = "daily"
	}
	look := []string{"The steps come from the audit of this site, so buttons and pages are its own."}
	if c.Currency != "" {
		look = append(look, fmt.Sprintf("The currency has to be %s.", c.Currency))
	}
	if len(c.Actions) == 0 {
		look = append(look, "The other project asks for none of these actions. Choose them here.")
	}
	return &liked{p.ID, p.Name, append([]string{"The GA4 measurement ID and the permission for test orders."}, neverCopied...), look}
}

// apiPreset gives the files for a second shop. They still have to be sent to POST /api/projects.
func (s *Server) apiPreset(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	site := r.URL.Query().Get("site")
	if err := checkHTTPURL("site", site); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	set, err := s.Scanner.Preset(r.Context(), p.Journeys, p.Plan, site)
	var cfg *scanner.ConfigError
	if errors.As(err, &cfg) {
		writeErr(w, 422, cfg.Msg)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"base_url": site, "devices": p.Devices, "schedule": p.Schedule, "timezone": p.Timezone, "deploy_delay": p.DeployDelay, "watch_changes": p.WatchChanges,
		"journeys": set.Journeys, "plan": set.Plan, "left_out": append(set.LeftOut, neverCopied...), "look_at": set.LookAt})
}
