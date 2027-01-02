package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// The baseline: what every scan of a project is compared with, in words, and whether a person has agreed to it. An
// approval belongs to one version. Whatever changes what is checked makes a new version, which nobody has approved yet.

// baselineCache keeps what the CLI said about a set of files: pages ask for the same ones again and again.
type baselineCache struct {
	mu   sync.Mutex
	last map[string]*scanner.Baseline
}

const keepBaselines = 64

func checksDigest(p *store.Project) string {
	return digest(p.BaseURL, strings.Join(p.Devices, ","), strconv.FormatBool(p.IngestToken != ""), p.Journeys, p.Plan)
}

func (s *Server) baselineOf(ctx context.Context, p *store.Project) (*scanner.Baseline, error) {
	key := checksDigest(p)
	s.baselines.mu.Lock()
	b := s.baselines.last[key]
	s.baselines.mu.Unlock()
	if b != nil {
		return b, nil
	}
	b, err := s.Scanner.Describe(ctx, scanner.DescribeJob{Journeys: p.Journeys, Plan: p.Plan, BaseURL: p.BaseURL, Devices: p.Devices, ServerEvents: p.IngestToken != ""})
	if err != nil {
		return nil, err
	}
	s.baselines.mu.Lock()
	defer s.baselines.mu.Unlock()
	if s.baselines.last == nil || len(s.baselines.last) >= keepBaselines {
		s.baselines.last = map[string]*scanner.Baseline{}
	}
	s.baselines.last[key] = b
	return b, nil
}

// baselineChange is one difference in words.
type baselineChange struct {
	Class string   `json:"class"` // add | del | mod
	Title string   `json:"title"`
	Added []string `json:"added,omitempty"`
	Gone  []string `json:"gone,omitempty"`
}

func missingFrom(xs, in []string) (out []string) {
	for _, x := range xs {
		if !slices.Contains(in, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func requirementFacts(r scanner.Requirement) []string {
	out := []string{"sent to " + cmp.Or(r.To, "any "+r.Tool+" id")}
	for _, d := range r.On {
		out = append(out, "checked on "+d)
	}
	for _, w := range r.When {
		out = append(out, "checked "+w)
	}
	if r.Label != r.Name() {
		out = append(out, "described as \""+r.Label+"\"")
	}
	if r.Optional {
		out = append(out, "a missing event is not reported")
	}
	return append(append(out, r.Must...), r.Gaps...)
}

// baselineChanges says what b checks differently from a.
func baselineChanges(a, b *scanner.Baseline) []baselineChange {
	var out []baselineChange
	mod := func(title string, was, now []string) {
		if add, gone := missingFrom(now, was), missingFrom(was, now); len(add)+len(gone) > 0 {
			out = append(out, baselineChange{"mod", title, add, gone})
		}
	}
	mod("Website", []string{a.Site}, []string{b.Site})
	find := func(rs []scanner.Requirement, id string) *scanner.Requirement {
		if i := slices.IndexFunc(rs, func(r scanner.Requirement) bool { return r.ID == id }); i >= 0 {
			return &rs[i]
		}
		return nil
	}
	for _, r := range b.Requirements {
		if was := find(a.Requirements, r.ID); was == nil {
			out = append(out, baselineChange{Class: "add", Title: r.Name(), Added: requirementFacts(r)})
		} else {
			mod(r.Name(), append([]string{was.Name()}, requirementFacts(*was)...), append([]string{r.Name()}, requirementFacts(r)...))
		}
	}
	for _, r := range a.Requirements {
		if find(b.Requirements, r.ID) == nil {
			out = append(out, baselineChange{Class: "del", Title: r.Name(), Gone: requirementFacts(r)})
		}
	}
	mod("Cookies", a.Cookies, b.Cookies)
	mod("Other rules", a.Other, b.Other)
	steps := func(v scanner.BaselineVisit) []string {
		out := []string{"on " + strings.Join(v.Devices, ", ")}
		if v.Order {
			out = append(out, "places one order when a person asks for it")
		}
		for _, s := range v.Steps {
			out = append(out, "step: "+s.Name)
		}
		return out
	}
	visit := func(vs []scanner.BaselineVisit, name string) *scanner.BaselineVisit {
		if i := slices.IndexFunc(vs, func(v scanner.BaselineVisit) bool { return v.Name == name }); i >= 0 {
			return &vs[i]
		}
		return nil
	}
	for _, v := range b.Visits {
		title := "Visit \"" + v.Name + "\""
		was := visit(a.Visits, v.Name)
		switch {
		case was == nil:
			out = append(out, baselineChange{Class: "add", Title: title, Added: steps(v)})
		case len(missingFrom(steps(v), steps(*was)))+len(missingFrom(steps(*was), steps(v))) > 0:
			mod(title, steps(*was), steps(v))
		case !slices.Equal(steps(v), steps(*was)):
			out = append(out, baselineChange{Class: "mod", Title: title, Added: []string{"the same steps in another order or number"}})
		}
	}
	for _, v := range a.Visits {
		if visit(b.Visits, v.Name) == nil {
			out = append(out, baselineChange{Class: "del", Title: "Visit \"" + v.Name + "\"", Gone: steps(v)})
		}
	}
	return out
}

// explained is a baseline ready to be shown, or why there is none.
func (s *Server) explained(ctx context.Context, p *store.Project) (*scanner.Baseline, string) {
	b, err := s.baselineOf(ctx, p)
	var cfg *scanner.ConfigError
	switch {
	case errors.As(err, &cfg):
		return nil, cfg.Msg
	case err != nil:
		s.Log.Error("describe the baseline", "project", p.ID, "err", err)
		return nil, "It could not be put in words. Details are in the server log."
	}
	return b, ""
}

const maxApprover = 80

var errNotRead = errors.New("Read the list, then tick that it is right.")

// approve records an approval of exactly what was looked at.
func (s *Server) approve(ctx context.Context, p *store.Project, reviewed, by string) (int, error) {
	by = strings.Join(strings.Fields(by), " ")
	if !utf8.ValidString(by) || utf8.RuneCountInString(by) > maxApprover {
		return 400, fmt.Errorf("The name is too long (%d characters at most).", maxApprover)
	}
	if a := accessIn(ctx); a != nil && a.User != nil { // a signature that others can rely on: who pressed the button
		if me := a.User.Called(); by == "" || by == me {
			by = me
		} else {
			by += ", noted by " + me
		}
	}
	if reviewed != checksDigest(p) {
		return 409, errors.New("What is checked has changed since you looked at it. Nothing was approved. Read the list again.")
	}
	if b, why := s.explained(ctx, p); b == nil { // nobody can have read it
		return 409, errors.New("This cannot be approved: " + why)
	}
	if err := s.Store.ApprovePlan(ctx, p, by); errors.Is(err, store.ErrChanged) {
		return 409, errors.New("What is checked has changed since you looked at it. Nothing was approved. Read the list again.")
	} else if err != nil {
		return 500, err
	}
	if a := accessIn(ctx); a != nil {
		a.did = fmt.Sprintf("approved what is checked, version %d", p.Version)
	}
	return 200, nil
}

// ---------- UI ----------

func (s *Server) uiBaseline(w http.ResponseWriter, r *http.Request) {
	if p := s.projectFor(w, r); p != nil {
		s.baselinePage(w, r, 200, p, "", nil)
	}
}

func (s *Server) baselinePage(w http.ResponseWriter, r *http.Request, code int, p *store.Project, by string, actErr error) {
	ctx := r.Context()
	d := s.page(r, "What is checked · "+p.Name, "projects")
	b, why := s.explained(ctx, p)
	vs, err := s.Store.PlanVersions(ctx, p.ID, 200)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	since := p.CreatedAt
	if len(vs) > 0 {
		since = vs[0].ReplacedAt
	}
	staff := can(ctx, analyst)
	d["Project"], d["B"], d["Why"], d["Versions"] = p, b, why, versionRows(p, vs)
	d["Reviewed"], d["By"], d["Error"], d["Tab"] = checksDigest(p), by, actErr, "baseline"
	var approved *store.PlanVersion
	var was *scanner.Baseline
	var changes []baselineChange
	if p.ApprovedAt == nil && b != nil {
		if v, err := s.Store.LastApproved(ctx, p.ID); err == nil {
			if was, _ = s.explained(ctx, v.At(p)); was != nil {
				approved, changes = v, baselineChanges(was, b)
				d["Approved"], d["Changes"], d["Compared"] = v, changes, true
			}
		}
	}
	var m *proof
	if b != nil {
		m = proofOf(b, was)
		d["CheckedOn"], d["Alike"] = checkedOn(b, staff)
		d["Walks"] = walks(b)
	}
	d["Proof"], d["Say"] = m, sayOfBaseline(p, b, m, since, approved, len(changes), staff)
	s.tabCounts(r, p, d)
	s.renderCode(w, code, "baseline", d)
}

func (s *Server) uiApproveBaseline(w http.ResponseWriter, r *http.Request) {
	p := s.projectPost(w, r)
	if p == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	by, code, err := r.PostFormValue("by"), 400, errNotRead
	if r.PostFormValue("approved") == "1" {
		code, err = s.approve(r.Context(), p, r.PostFormValue("reviewed"), by)
	}
	if err != nil {
		if fresh, e := s.Store.GetProject(r.Context(), p.ID); e == nil {
			p = fresh
		}
		s.baselinePage(w, r, code, p, by, s.uiFail("approve baseline", p, code, err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d/baseline?done=approved", p.ID), http.StatusSeeOther)
}

// ---------- API ----------

type baselineView struct {
	*scanner.Baseline
	Version    int    `json:"version"`
	ApprovedAt any    `json:"approved_at"` // null: nobody has approved this version
	ApprovedBy string `json:"approved_by,omitempty"`
	// Reviewed names exactly this list. Approving needs it.
	Reviewed string           `json:"reviewed"`
	Since    int              `json:"changes_since,omitempty"` // the approved version that Changes compares with
	Changes  []baselineChange `json:"changes,omitempty"`
}

func (s *Server) apiBaseline(w http.ResponseWriter, r *http.Request) {
	if p := s.apiProject(w, r); p != nil {
		s.writeBaseline(w, r, p)
	}
}

func (s *Server) writeBaseline(w http.ResponseWriter, r *http.Request, p *store.Project) {
	b, why := s.explained(r.Context(), p)
	if b == nil {
		writeErr(w, 409, why)
		return
	}
	v := baselineView{Baseline: b, Version: p.Version, ApprovedAt: p.ApprovedAt, ApprovedBy: p.ApprovedBy, Reviewed: checksDigest(p)}
	if p.ApprovedAt == nil {
		if last, err := s.Store.LastApproved(r.Context(), p.ID); err == nil {
			if was, _ := s.explained(r.Context(), last.At(p)); was != nil {
				v.Since, v.Changes = last.Version, baselineChanges(was, b)
			}
		}
	}
	writeJSON(w, 200, v)
}

func (s *Server) apiApproveBaseline(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reviewed   string `json:"reviewed"`
		ApprovedBy string `json:"approved_by"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	if code, err := s.approve(r.Context(), p, in.Reviewed, in.ApprovedBy); err != nil {
		s.apiFail(w, code, err)
		return
	}
	p, err := s.Store.GetProject(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeBaseline(w, r, p)
}
