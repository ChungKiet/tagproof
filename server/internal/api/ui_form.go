package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"tagproof/server/internal/store"
)

const starterJourneys = `# Each journey runs in a fresh browser. Steps say which plan events they must (or must not) send.
base_url: https://shop.example.com
devices: [desktop-chrome, iphone]

journeys:
  - name: Purchase
    steps:
      - name: Open home page
        goto: /
        expect: [ga4.page_view]
      - name: Accept cookies
        click: "#accept-cookies"
        consent: granted
      - name: Open a product
        click: "a.product-card >> nth=0"
        expect: [ga4.view_item]
      - name: Add to cart
        click: "button.add-to-cart:visible"
        expect: [ga4.add_to_cart]
`

const starterPlan = `# What each tool must receive. Parameters are checked for presence, type and format.
name: My shop
consent:
  required: true

events:
  - id: ga4.page_view
    destination: ga4
    event: page_view

  - id: ga4.view_item
    destination: ga4
    event: view_item
    params:
      value: { type: number, required: true }
      currency: { type: string, required: true, pattern: "^[A-Z]{3}$" }
    items: { required: true, required_fields: [item_id, item_name, price] }

  - id: ga4.add_to_cart
    destination: ga4
    event: add_to_cart
    params:
      value: { type: number, required: true }
      currency: { type: string, required: true }
    items: { required: true }
`

func formFrom(p *store.Project) projectInput {
	on := p.IngestToken != ""
	return projectInput{Name: p.Name, BaseURL: p.BaseURL, Devices: p.Devices, Journeys: p.Journeys, Plan: p.Plan, Schedule: p.Schedule, WebhookURL: p.WebhookURL, ServerEvents: &on, WatchChanges: &p.WatchChanges, AlertEmail: &p.AlertEmail, Timezone: &p.Timezone, DeployDelay: &p.DeployDelay}
}

type formCheck struct {
	Anchor, Text, Class string
}

func (s *Server) renderForm(w http.ResponseWriter, r *http.Request, status int, in projectInput, p *store.Project, formErr error) {
	s.renderFormLike(w, r, status, in, p, formErr, nil)
}

func (s *Server) renderFormLike(w http.ResponseWriter, r *http.Request, status int, in projectInput, p *store.Project, formErr error, from *liked) {
	editing := p != nil
	title, stop, action, cancel := "New project", "new", "/projects/new", "/"
	if editing {
		title, stop = "Settings", "projects"
		action, cancel = fmt.Sprintf("/projects/%d/settings", p.ID), fmt.Sprintf("/projects/%d", p.ID)
	}
	d := s.page(r, title, stop)
	devs := slices.Clone(deviceOptions)
	for i := range devs {
		devs[i].Checked = slices.Contains(in.Devices, devs[i].Value)
	}

	// The checks column: what the server knows about each section.
	errText := ""
	if formErr != nil {
		errText = formErr.Error()
	}
	errIn := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(strings.ToLower(errText), w) {
				return true
			}
		}
		return false
	}
	planErr := status == http.StatusUnprocessableEntity && errIn("plan")
	journeyErr := status == http.StatusUnprocessableEntity && !planErr
	checks := []formCheck{
		{"site", "site · " + cmpOr(host(in.BaseURL), "url from journeys"), ""},
		{"journeys", fmt.Sprintf("journeys.yaml · %d %s", len(journeyNames(in.Journeys)), map[bool]string{true: "journey", false: "journeys"}[len(journeyNames(in.Journeys)) == 1]), ""},
		{"plan", fmt.Sprintf("tracking-plan.yaml · %d events", planEvents(in.Plan)), ""},
		{"schedule", "schedule · " + scheduleLabel(in.Schedule), ""},
		{"server", "server events · " + map[bool]string{true: "on", false: "off"}[in.ServerEvents != nil && *in.ServerEvents], ""},
	}
	if formErr != nil {
		switch {
		case status == 400 && errIn("schedule", "time zone", "deploy delay"):
			checks[3].Class = "bad"
		case !errIn("alert email") && errIn("name", "url", "devices", "utf-8") && status != http.StatusUnprocessableEntity:
			checks[0].Class = "bad"
		case journeyErr || errIn("journeys and plan"):
			checks[1].Class = "bad"
		case planErr:
			checks[2].Class = "bad"
		case errIn("schedule", "cron", "expression", "alert email"):
			checks[3].Class = "bad"
		default:
			checks[0].Class = "bad"
		}
	}
	for i := range checks {
		if checks[i].Class == "" && (formErr != nil || editing) {
			checks[i].Class = "ok"
		}
	}

	if from != nil {
		d["Like"] = from
	}
	d["Own"] = editing || in.Journeys != starterJourneys // the files are there already
	d["Form"], d["Editing"], d["Action"], d["Cancel"] = in, editing, action, cancel
	d["DeviceOptions"], d["When"], d["Zones"], d["ServerZone"] = devs, scheduleOf(r, in.Schedule), zones, zoneName("")
	d["StarterJourneys"], d["StarterPlan"], d["Checks"] = starterJourneys, starterPlan, checks
	d["JourneyNames"], d["PlanEvents"] = journeyNames(in.Journeys), planEvents(in.Plan)
	if editing {
		d["Project"], d["DeployURL"] = p, s.PublicURL+"/hooks/deploy/"+p.DeployToken
		if p.IngestToken != "" {
			d["IngestURL"] = s.ingestURL(p)
			if s.Ingest != nil {
				d["IngestStats"] = s.Ingest.Stats(p.ID)
			}
		}
	}
	if in.AlertEmail != nil {
		d["AlertEmail"] = *in.AlertEmail
	}
	if in.Timezone != nil {
		d["Timezone"] = *in.Timezone
	}
	d["DeployDelay"] = 0
	if in.DeployDelay != nil {
		d["DeployDelay"] = *in.DeployDelay
	}
	d["WatchChanges"] = in.WatchChanges != nil && *in.WatchChanges
	d["ServerEvents"] = in.ServerEvents != nil && *in.ServerEvents
	if formErr != nil && strings.HasPrefix(errText, "type the project name") {
		d["DeleteError"] = errText
		for i := range checks {
			checks[i].Class = "ok"
		}
	} else if formErr != nil {
		d["Error"], d["PlanError"], d["JourneyError"] = errText, planErr, journeyErr
	}
	s.renderCode(w, status, "form", d)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func readForm(r *http.Request) (projectInput, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, 2<<20)
	if err := r.ParseForm(); err != nil {
		return projectInput{}, errors.New("the form is too large (max 2 MB)")
	}
	in := projectInput{
		Name: r.PostFormValue("name"), BaseURL: strings.TrimSpace(r.PostFormValue("base_url")),
		Journeys: r.PostFormValue("journeys"), Plan: r.PostFormValue("plan"),
		WebhookURL: strings.TrimSpace(r.PostFormValue("webhook_url")),
	}
	if v, ok := r.PostForm["alert_email"]; ok && len(v) > 0 {
		in.AlertEmail = &v[0]
	}
	on := r.PostFormValue("server_events") != ""
	in.ServerEvents = &on
	watch := r.PostFormValue("watch_changes") != ""
	in.WatchChanges = &watch
	for _, d := range r.PostForm["devices"] {
		if slices.ContainsFunc(deviceOptions, func(o option) bool { return o.Value == d }) {
			in.Devices = append(in.Devices, d)
		}
	}
	if v, ok := r.PostForm["timezone"]; ok && len(v) > 0 {
		zone := strings.TrimSpace(v[0])
		in.Timezone = &zone
	}
	if v := strings.TrimSpace(r.PostFormValue("deploy_delay")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return in, fmt.Errorf("deploy delay: write a number of minutes, not %q", clip(v, 20))
		}
		in.DeployDelay = &n
	}
	var err error
	in.Schedule, err = readSchedule(r)
	return in, err
}

func (s *Server) uiNewProject(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("like") != "" {
		if in, from := s.likeForm(w, r); in != nil {
			s.renderFormLike(w, r, 200, *in, nil, nil, from)
		}
		return
	}
	watch := true
	s.renderForm(w, r, 200, projectInput{WatchChanges: &watch, Devices: []string{"desktop-chrome", "iphone"}, Schedule: "0 6 * * *", Journeys: starterJourneys, Plan: starterPlan}, nil, nil)
}

func (s *Server) uiCreateProject(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	in, err := readForm(r)
	if err != nil {
		s.renderForm(w, r, 400, in, nil, err)
		return
	}
	p := &store.Project{}
	if code, err := s.apply(r.Context(), in, p); err != nil {
		s.renderForm(w, r, code, in, nil, err)
		return
	}
	if err := s.Store.CreateProject(r.Context(), p); err != nil {
		if isUniqueErr(err) {
			s.renderForm(w, r, 409, in, nil, fmt.Errorf("a project named %q already exists", in.Name))
			return
		}
		http.Error(w, "internal error", 500)
		return
	}
	if r.PostFormValue("and_scan") == "1" {
		if sc, _, err := s.Store.Enqueue(r.Context(), p.ID, "manual", ""); err == nil {
			http.Redirect(w, r, fmt.Sprintf("/scans/%d", sc.ID), http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=created", p.ID), http.StatusSeeOther)
}

func (s *Server) uiSettings(w http.ResponseWriter, r *http.Request) {
	if p := s.projectFor(w, r); p != nil {
		s.renderForm(w, r, 200, formFrom(p), p, nil)
	}
}

func (s *Server) uiSaveSettings(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	in, err := readForm(r)
	if err != nil {
		s.renderForm(w, r, 400, in, p, err)
		return
	}
	updated := *p
	if code, err := s.apply(r.Context(), in, &updated); err != nil {
		s.renderForm(w, r, code, in, p, err)
		return
	}
	if err := s.saveProject(r.Context(), p, &updated); err != nil {
		if isUniqueErr(err) {
			s.renderForm(w, r, 409, in, p, fmt.Errorf("a project named %q already exists", in.Name))
			return
		}
		http.Error(w, "internal error", 500)
		return
	}
	if p.IngestToken == "" && updated.IngestToken != "" {
		// Just turned on: the ingest URL to give the backend is on the settings page.
		http.Redirect(w, r, fmt.Sprintf("/projects/%d/settings#server", p.ID), http.StatusSeeOther)
		return
	}
	if p.IngestToken != "" && updated.IngestToken == "" && s.Ingest != nil {
		s.Ingest.Forget(p.ID)
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=saved", p.ID), http.StatusSeeOther)
}

func (s *Server) uiDeleteProject(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if strings.TrimSpace(r.PostFormValue("confirm")) != p.Name {
		s.renderForm(w, r, 400, formFrom(p), p, errors.New("type the project name exactly to delete it"))
		return
	}
	left, err := s.dropProject(r.Context(), p.ID, r.PostFormValue("audits") == "1")
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	done := "deleted"
	if left {
		done = "deleted-later"
	}
	http.Redirect(w, r, "/?done="+done, http.StatusSeeOther)
}
