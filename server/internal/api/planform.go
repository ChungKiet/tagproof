package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// A tracking plan without YAML: choose, preview, approve. The steps come from an audit; what that audit saw is shown
// next to each choice and never ticked for anybody. Nothing is stored before the approval, and the preview carries the
// choices, not the files: the approval writes them again.

const purchaseRows = 12

type planForm struct {
	scanner.PlanChoices
	Name, When string
}

// Has says an action is ticked.
func (f planForm) Has(event string) bool { return slices.Contains(f.Actions, event) }

// On says a device is ticked.
func (f planForm) On(device string) bool { return slices.Contains(f.Devices, device) }

// Rows are the steps of the test order, with empty lines to fill in.
func (f planForm) Rows() []scanner.PurchaseStep {
	rows := slices.Clone(f.Purchase.Steps)
	for len(rows) < purchaseRows {
		rows = append(rows, scanner.PurchaseStep{Do: "type"})
	}
	return rows
}

type planOption struct{ Value, Label string }

var purchaseActions = []planOption{{"type", "Fill in a field"}, {"press", "Press a button"}, {"link", "Follow a link"}, {"choose", "Choose from a list"}, {"option", "Pick an option"}, {"box", "Tick a box"}}

func readPlanForm(v url.Values) (planForm, error) {
	one := func(k string) string { return strings.TrimSpace(v.Get(k)) }
	f := planForm{Name: one("name"), When: one("when")}
	f.MeasurementID, f.Currency, f.Consent = one("measurement_id"), one("currency"), one("consent")
	f.Actions = v["action"]
	f.Devices = append([]string{}, v["device"]...) // none ticked is an answer to complain about, not "all"
	f.Value, f.Items, f.Once = one("value") == "1", one("items") == "1", one("once") == "1"
	f.Purchase = scanner.PurchaseChoice{Test: one("purchase") == "allowed", By: one("purchase_by")}
	do, name, value := v["step_do"], v["step_name"], v["step_value"]
	if len(do) != len(name) || len(do) != len(value) || len(do) > purchaseRows {
		return f, errors.New("the steps of the test order are incomplete")
	}
	for i := range do {
		if strings.TrimSpace(name[i]+value[i]) != "" {
			f.Purchase.Steps = append(f.Purchase.Steps, scanner.PurchaseStep{Do: do[i], Name: strings.TrimSpace(name[i]), Value: strings.TrimSpace(value[i])})
		}
	}
	for _, vs := range v {
		for _, s := range vs {
			if len(s) > 500 || !utf8.ValidString(s) {
				return f, errors.New("a field is too long")
			}
		}
	}
	for _, s := range f.Purchase.Steps {
		if !slices.ContainsFunc(purchaseActions, func(o planOption) bool { return o.Value == s.Do }) {
			return f, errors.New("a step of the test order has an unknown action")
		}
	}
	if slices.ContainsFunc(f.Devices, func(d string) bool { return d != "computer" && d != "phone" }) {
		return f, errors.New("unknown device")
	}
	if !slices.Contains([]string{"", "strict", "cookieless", "none"}, f.Consent) {
		return f, errors.New("unknown consent rule")
	}
	return f, nil
}

// planAudit is the finished audit whose steps are used.
func (s *Server) planAudit(w http.ResponseWriter, r *http.Request) *store.Audit {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}
	a, err := s.Store.GetAudit(r.Context(), id)
	if err != nil || !a.Done() || a.ReportDir == "" {
		http.NotFound(w, r)
		return nil
	}
	return a
}

func (s *Server) uiPlanForm(w http.ResponseWriter, r *http.Request) {
	a := s.planAudit(w, r)
	if a == nil {
		return
	}
	f := planForm{Name: strings.TrimPrefix(host(a.URL), "www.") + " requirements", When: "manual"}
	f.Devices = []string{"computer", "phone"}
	p, set, err := s.likeOf(r, "")
	if err != nil {
		s.likeFailed(w, r, err)
		return
	}
	var from *liked
	if p != nil {
		from = likePlan(&f, p, set.Choices)
	}
	d, err := s.Scanner.DraftPlan(r.Context(), filepath.Join(a.ReportDir, "audit.json"), f.PlanChoices)
	if err != nil {
		s.planFailed(w, a, err)
		return
	}
	// Nobody has chosen anything yet, so only what makes the form useless is worth saying.
	d.Errors = slices.DeleteFunc(d.Errors, func(e scanner.DraftError) bool { return e.Field != "" })
	s.renderPlan(w, r, 200, a, f, d, false, from)
}

func (s *Server) planFailed(w http.ResponseWriter, a *store.Audit, err error) {
	s.Log.Error("plan from choices", "audit", a.ID, "err", err)
	http.Error(w, "internal error", 500)
}

func (s *Server) renderPlan(w http.ResponseWriter, r *http.Request, code int, a *store.Audit, f planForm, draft *scanner.PlanDraft, preview bool, from ...*liked) {
	title := "What must be tracked"
	if preview {
		title = "Check your requirements"
	}
	d := s.page(r, title, "new")
	errs := map[string][]string{}
	for _, e := range draft.Errors {
		errs[e.Field] = append(errs[e.Field], e.Message)
	}
	d["Audit"], d["F"], d["Draft"], d["Errs"], d["Problems"] = a, f, draft, errs, len(draft.Errors)
	d["Do"], d["Result"] = purchaseActions, draft.Result
	if len(from) > 0 && from[0] != nil {
		d["Like"] = from[0]
	}
	page := "planform"
	if preview {
		page = "planpreview"
	}
	s.renderCode(w, code, page, d)
}

func (s *Server) uiPlanPost(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	a := s.planAudit(w, r)
	if a == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form is too large", http.StatusBadRequest)
		return
	}
	f, err := readPlanForm(r.PostForm)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	do := r.PostForm.Get("do")
	f.Site, f.Address = strings.TrimPrefix(host(a.URL), "www."), a.URL
	if do == "approve" {
		f.ApprovedOn = time.Now().Format("2 January 2006")
	}
	draft, err := s.Scanner.DraftPlan(r.Context(), filepath.Join(a.ReportDir, "audit.json"), f.PlanChoices)
	if err != nil {
		s.planFailed(w, a, err)
		return
	}
	bad := func(field, msg string) {
		draft.Errors = append(draft.Errors, scanner.DraftError{Field: field, Message: msg})
	}
	if do == "edit" {
		draft.Errors = nil
		s.renderPlan(w, r, 200, a, f, draft, false)
		return
	}
	if len(draft.Errors) > 0 || draft.Result == nil {
		s.renderPlan(w, r, 400, a, f, draft, false)
		return
	}
	if do != "approve" {
		s.renderPlan(w, r, 200, a, f, draft, true)
		return
	}
	if r.PostForm.Get("approved") != "1" {
		bad("approved", "Read the requirements, then tick that they are right.")
		s.renderPlan(w, r, 400, a, f, draft, true)
		return
	}
	p, code, err := s.createPlanned(r, f, draft)
	if err != nil {
		if code == 500 {
			s.planFailed(w, a, err)
			return
		}
		bad("name", err.Error())
		s.renderPlan(w, r, code, a, f, draft, true)
		return
	}
	if r.PostForm.Get("run") == "1" {
		var sc *store.Scan
		if draft.Result.OrdersPerRun > 0 { // the box says that it places one. The project is new, so this happens once.
			sc, _, err = s.Store.EnqueueOrder(r.Context(), p.ID, "manual", "", store.NewToken())
		} else {
			sc, _, err = s.Store.Enqueue(r.Context(), p.ID, "manual", "")
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/scans/%d", sc.ID), http.StatusSeeOther)
			return
		}
		s.Log.Error("first scan of a new plan", "project", p.ID, "err", err)
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=created", p.ID), http.StatusSeeOther)
}

// createPlanned makes the project. One with a test order gets no schedule: a scan that starts by itself places no order,
// so it would never be complete.
func (s *Server) createPlanned(r *http.Request, f planForm, draft *scanner.PlanDraft) (*store.Project, int, error) {
	zone := browserZone(r)
	in := projectInput{Name: f.Name, Journeys: draft.Result.Journeys, Plan: draft.Result.Plan, Timezone: &zone}
	watch := f.When == "daily" && draft.Result.OrdersPerRun == 0
	if watch {
		in.Schedule = auditDaily
	}
	in.WatchChanges = &watch
	now := time.Now().UTC()
	p := &store.Project{ApprovedAt: &now} // the form says in words what these files require, and that was just approved
	if code, err := s.apply(r.Context(), in, p); err != nil {
		return nil, code, err
	}
	if err := s.Store.CreateProject(r.Context(), p); isUniqueErr(err) {
		return nil, 409, fmt.Errorf("A project named %q already exists. Choose another name.", in.Name)
	} else if err != nil {
		return nil, 500, err
	}
	return p, 0, nil
}
