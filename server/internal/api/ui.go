package api

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/store"
)

//go:embed web/templates/*.html web/static/*
var webFS embed.FS

var staticFS, _ = fs.Sub(webFS, "web/static")

// ---------- labels ----------

var ruleLabels = map[string]string{
	"step_failed": "Journey step failed", "missing_event": "Event not sent", "duplicate_event": "Event sent twice",
	"unexpected_event": "Event sent when it should not", "duplicate_transaction": "Order counted more than once",
	"missing_param": "Missing parameter", "wrong_type": "Wrong parameter type", "invalid_value": "Invalid value",
	"missing_items": "Missing items", "item_field": "Item field problem", "value_mismatch": "Value differs from the page",
	"inconsistent": "Tools disagree", "missing_event_id": "No deduplication id", "pii_leak": "Personal data sent",
	"consent_violation": "Ignores cookie consent", "consent_not_updated": "Consent not updated", "unplanned_event": "Not in tracking plan",
	"never_observed": "Never observed", "gtm_tag_not_sent": "GTM tag fired, no request", "hit_outside_gtm": "Sent outside GTM",
}

func ruleLabel(rule string) string {
	if l, ok := ruleLabels[rule]; ok {
		return l
	}
	return strings.ReplaceAll(rule, "_", " ")
}

var statusLabels = map[string]string{
	store.StatusQueued: "Queued", store.StatusRunning: "Running", store.StatusPassed: "Passing",
	store.StatusFailed: "Failing", store.StatusError: "Could not run",
}

var triggerLabels = map[string]string{"manual": "Started manually", "schedule": "Scheduled", "deploy": "After deploy", "api": "Started via API"}

type option struct {
	Value, Label string
	Checked      bool
	Selected     bool
}

var deviceOptions = []option{
	{Value: "desktop-chrome", Label: "Desktop Chrome"}, {Value: "desktop-safari", Label: "Desktop Safari"},
	{Value: "desktop-firefox", Label: "Desktop Firefox"}, {Value: "iphone", Label: "iPhone"},
	{Value: "android", Label: "Android"}, {Value: "ipad", Label: "iPad"},
}

var schedulePresets = []option{
	{Value: "", Label: "Never (manual and deploy only)"}, {Value: "@hourly", Label: "Every hour"},
	{Value: "0 */6 * * *", Label: "Every 6 hours"}, {Value: "0 6 * * *", Label: "Every day at 06:00"},
	{Value: "0 6 * * 1-5", Label: "Weekdays at 06:00"}, {Value: "custom", Label: "Custom…"},
}

func scheduleLabel(spec string) string {
	if spec == "" {
		return "Manual only"
	}
	for _, p := range schedulePresets {
		if p.Value == spec && p.Value != "custom" {
			return p.Label
		}
	}
	return "Schedule " + spec
}

// ---------- template helpers ----------

func ago(t *time.Time) string {
	if t == nil {
		return "–"
	}
	d := time.Since(*t)
	future := d < 0
	if future {
		d = -d
	}
	var s string
	switch {
	case d < 45*time.Second:
		return map[bool]string{true: "in a moment", false: "just now"}[future]
	case d < time.Hour:
		s = fmt.Sprintf("%d min", int(d.Minutes()+0.5))
	case d < 24*time.Hour:
		s = fmt.Sprintf("%d h", int(d.Hours()+0.5))
	case d < 14*24*time.Hour:
		s = fmt.Sprintf("%d days", int(d.Hours()/24+0.5))
	default:
		return t.Local().Format("2 Jan 2006")
	}
	if future {
		return "in " + s
	}
	return s + " ago"
}

var funcs = template.FuncMap{
	"when": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Local().Format("2006-01-02 15:04")
	},
	"ago": ago,
	"ptr": func(t time.Time) *time.Time { return &t },
	"dur": func(a, b *time.Time) string {
		if a == nil || b == nil {
			return ""
		}
		d := b.Sub(*a).Round(time.Second)
		if d < time.Minute {
			return fmt.Sprintf("%ds", int(d.Seconds()))
		}
		return d.String()
	},
	"pct": func(v, max int) int {
		if max <= 0 {
			return 0
		}
		return v * 100 / max
	},
	"delta": func(now, prev int) string {
		switch {
		case prev < 0:
			return "first completed scan"
		case now == prev:
			return "same as the scan before"
		case now > prev:
			return fmt.Sprintf("+%d since the scan before", now-prev)
		default:
			return fmt.Sprintf("−%d since the scan before", prev-now)
		}
	},
	"add":          func(a, b int) int { return a + b },
	"sub":          func(a, b int) int { return a - b },
	"join":         strings.Join,
	"lower":        strings.ToLower,
	"statusLabel":  func(s string) string { return cmp.Or(statusLabels[s], s) },
	"triggerLabel": func(s string) string { return cmp.Or(triggerLabels[s], s) },
}

var pages = template.Must(template.New("").Funcs(funcs).ParseFS(webFS, "web/templates/*.html"))

const csp = "default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

type crumb struct{ Label, URL string }

type navItem struct {
	ID           int64
	Name, Status string
}

// page fills what every page needs: the sidebar, breadcrumbs, title.
func (s *Server) page(ctx context.Context, title, active string, project int64, crumbs ...crumb) map[string]any {
	var nav []navItem
	if ps, err := s.Store.ListProjects(ctx); err == nil {
		for _, p := range ps {
			st := "none"
			if sc, err := s.Store.LatestScan(ctx, p.ID); err == nil {
				st = sc.Status
			}
			nav = append(nav, navItem{p.ID, p.Name, st})
		}
	}
	return map[string]any{"Title": title, "Active": active, "ActiveProject": project, "Nav": nav, "Crumbs": crumbs}
}

func (s *Server) render(w http.ResponseWriter, name string, data map[string]any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", csp)
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render", "page", name, "err", err)
	}
}

var flashes = map[string]string{"created": "Project created", "saved": "Settings saved", "deleted": "Project deleted", "queued": "Scan queued"}

func flash(r *http.Request) string { return flashes[r.URL.Query().Get("done")] }

// ---------- overview ----------

type projectCard struct {
	store.Project
	Latest        *store.Scan
	LastAt        *time.Time
	Spark         string
	ScheduleLabel string
}

// sparkline maps error counts (oldest first) onto a 104×32 box.
func sparkline(vals []int) string {
	if len(vals) < 2 {
		return ""
	}
	top := max(slices.Max(vals), 1)
	pts := make([]string, len(vals))
	for i, v := range vals {
		x := 2 + float64(i)*100/float64(len(vals)-1)
		y := 29 - float64(v)*26/float64(top)
		pts[i] = fmt.Sprintf("%.1f,%.1f", x, y)
	}
	return strings.Join(pts, " ")
}

func (s *Server) uiProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.Context())
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	cards := make([]projectCard, 0, len(ps))
	var passing, failing, running int
	for _, p := range ps {
		c := projectCard{Project: p, ScheduleLabel: scheduleLabel(p.Schedule)}
		scans, _ := s.Store.ListScans(r.Context(), p.ID, 20)
		var errs []int
		for i := len(scans) - 1; i >= 0; i-- {
			if scans[i].Done() {
				errs = append(errs, scans[i].Errors)
			}
		}
		c.Spark = sparkline(errs)
		if len(scans) > 0 {
			c.Latest = &scans[0]
			c.LastAt = cmp.Or(scans[0].FinishedAt, &scans[0].QueuedAt)
			switch scans[0].Status {
			case store.StatusPassed:
				passing++
			case store.StatusFailed, store.StatusError:
				failing++
			default:
				running++
			}
		}
		cards = append(cards, c)
	}
	d := s.page(r.Context(), "Projects", "projects", 0, crumb{Label: "Projects"})
	d["Cards"], d["Flash"] = cards, flash(r)
	d["Summary"] = map[string]int{"Total": len(cards), "Passing": passing, "Failing": failing, "Running": running}
	for _, c := range cards {
		if c.Latest != nil && !c.Latest.Done() && c.Latest.Status != store.StatusError {
			d["Refresh"] = 5
		}
	}
	s.render(w, "projects", d)
}

// ---------- project ----------

type chartBar struct {
	ID                                          int64
	X, BarW, Top, Hit, ErrY, ErrH, WarnY, WarnH int
	Errors, Warnings                            int
	When                                        string
}

type chart struct {
	W, H, Left, Base int
	Bars             []chartBar
	Grid             []struct {
		Y     int
		Label string
	}
	Labels []struct {
		X     int
		Label string
	}
}

// buildChart lays out stacked error/warning bars for completed scans (oldest first) on a fixed grid.
func buildChart(scans []store.Scan) *chart {
	var done []store.Scan
	for i := len(scans) - 1; i >= 0; i-- {
		if scans[i].Done() {
			done = append(done, scans[i])
		}
	}
	if len(done) > 40 {
		done = done[len(done)-40:]
	}
	if len(done) < 2 {
		return nil
	}
	c := &chart{W: 960, H: 210, Left: 36, Base: 180}
	top := 1
	for _, s := range done {
		top = max(top, s.Errors+s.Warnings)
	}
	step := niceStep(top)
	top = (top + step - 1) / step * step
	plotH := c.Base - 12
	scale := func(v int) int { return v * plotH / top }
	for v := 0; v <= top; v += step {
		c.Grid = append(c.Grid, struct {
			Y     int
			Label string
		}{c.Base - scale(v), strconv.Itoa(v)})
	}
	slot := (c.W - c.Left) / len(done)
	barW := min(max(slot*6/10, 4), 28)
	for i, s := range done {
		x := c.Left + i*slot + (slot-barW)/2
		eh, wh := scale(s.Errors), scale(s.Warnings)
		if s.Errors > 0 {
			eh = max(eh, 2)
		}
		if s.Warnings > 0 {
			wh = max(wh, 2)
		}
		when := ""
		if s.FinishedAt != nil {
			when = s.FinishedAt.Local().Format("2 Jan 15:04")
		}
		c.Bars = append(c.Bars, chartBar{
			ID: s.ID, X: x, BarW: barW, Top: c.Base - plotH, Hit: plotH,
			ErrY: c.Base - eh, ErrH: eh, WarnY: c.Base - eh - wh, WarnH: wh, Errors: s.Errors, Warnings: s.Warnings, When: when,
		})
		if every := max(len(done)/8, 1); i%every == 0 || i == len(done)-1 {
			c.Labels = append(c.Labels, struct {
				X     int
				Label string
			}{x + barW/2, "#" + strconv.FormatInt(s.ID, 10)})
		}
	}
	return c
}

func niceStep(top int) int {
	for _, s := range []int{1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000} {
		if top/s <= 4 {
			return s
		}
	}
	return top / 4
}

func (s *Server) uiProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	scans, err := s.Store.ListScans(r.Context(), id, 100)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r.Context(), p.Name, "", id, crumb{"Projects", "/"}, crumb{Label: p.Name})
	maxErr, completed, passed := 0, 0, 0
	prevErr, prevWarn := -1, -1
	var latest, busy *store.Scan
	for i := range scans {
		sc := &scans[i]
		maxErr = max(maxErr, sc.Errors)
		if (sc.Status == store.StatusQueued || sc.Status == store.StatusRunning) && busy == nil {
			busy = sc
		}
		if !sc.Done() {
			continue
		}
		if latest == nil {
			latest = sc
		} else if prevErr < 0 {
			prevErr, prevWarn = sc.Errors, sc.Warnings
		}
		completed++
		if sc.Status == store.StatusPassed {
			passed++
		}
	}
	rate := 0
	if completed > 0 {
		rate = passed * 100 / completed
	}
	d["Project"], d["Scans"], d["MaxErrors"], d["Latest"], d["Busy"] = p, scans, maxErr, latest, busy
	d["PrevErrors"], d["PrevWarnings"], d["Completed"], d["PassRate"] = prevErr, prevWarn, completed, rate
	d["ScheduleLabel"], d["Flash"] = scheduleLabel(p.Schedule), flash(r)
	if c := buildChart(scans); c != nil {
		d["Chart"] = c
	}
	if busy != nil {
		d["Refresh"] = 5
	}
	s.render(w, "project", d)
}

// ---------- create / edit ----------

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
	return projectInput{Name: p.Name, BaseURL: p.BaseURL, Devices: p.Devices, Journeys: p.Journeys, Plan: p.Plan, Schedule: p.Schedule, WebhookURL: p.WebhookURL}
}

func (s *Server) renderForm(w http.ResponseWriter, r *http.Request, status int, in projectInput, p *store.Project, formErr error) {
	editing := p != nil
	title, active, action, cancel := "New project", "new", "/projects/new", "/"
	var pid int64
	crumbs := []crumb{{"Projects", "/"}, {Label: "New project"}}
	if editing {
		pid, title, active = p.ID, "Settings · "+p.Name, ""
		action, cancel = fmt.Sprintf("/projects/%d/settings", p.ID), fmt.Sprintf("/projects/%d", p.ID)
		crumbs = []crumb{{"Projects", "/"}, {p.Name, cancel}, {Label: "Settings"}}
	}
	d := s.page(r.Context(), title, active, pid, crumbs...)
	devs := slices.Clone(deviceOptions)
	for i := range devs {
		devs[i].Checked = slices.Contains(in.Devices, devs[i].Value)
	}
	presets := slices.Clone(schedulePresets)
	matched := false
	for i := range presets {
		if presets[i].Value == in.Schedule && presets[i].Value != "custom" {
			presets[i].Selected, matched = true, true
		}
	}
	if !matched {
		presets[len(presets)-1].Selected = true
	}
	d["Form"], d["Editing"], d["Action"], d["Cancel"], d["ProjectID"] = in, editing, action, cancel, pid
	d["DeviceOptions"], d["SchedulePresets"] = devs, presets
	d["StarterJourneys"], d["StarterPlan"] = starterJourneys, starterPlan
	if editing {
		d["DeployURL"], d["OriginalName"] = s.PublicURL+"/hooks/deploy/"+p.DeployToken, p.Name
	}
	if formErr != nil {
		d["Error"] = formErr.Error()
		d["ErrorTitle"] = "Please fix this and save again"
		if status == http.StatusUnprocessableEntity {
			d["ErrorTitle"] = "The journeys or the tracking plan are not valid"
		}
	}
	w.WriteHeader(status)
	s.render(w, "form", d)
}

func readForm(r *http.Request) (projectInput, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, 2<<20)
	if err := r.ParseForm(); err != nil {
		return projectInput{}, errors.New("the form is too large (max 2 MB)")
	}
	in := projectInput{
		Name: r.PostFormValue("name"), BaseURL: strings.TrimSpace(r.PostFormValue("base_url")),
		Journeys: r.PostFormValue("journeys"), Plan: r.PostFormValue("plan"),
		Schedule: strings.TrimSpace(r.PostFormValue("schedule")), WebhookURL: strings.TrimSpace(r.PostFormValue("webhook_url")),
	}
	for _, d := range r.PostForm["devices"] {
		if slices.ContainsFunc(deviceOptions, func(o option) bool { return o.Value == d }) {
			in.Devices = append(in.Devices, d)
		}
	}
	if in.Schedule == "custom" {
		in.Schedule = ""
	}
	return in, nil
}

func (s *Server) uiNewProject(w http.ResponseWriter, r *http.Request) {
	s.renderForm(w, r, 200, projectInput{Devices: []string{"desktop-chrome", "iphone"}, Schedule: "0 6 * * *"}, nil, nil)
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
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=created", p.ID), http.StatusSeeOther)
}

func (s *Server) projectFor(w http.ResponseWriter, r *http.Request) *store.Project {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	return p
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
	if err := s.Store.UpdateProject(r.Context(), &updated); err != nil {
		if isUniqueErr(err) {
			s.renderForm(w, r, 409, in, p, fmt.Errorf("a project named %q already exists", in.Name))
			return
		}
		http.Error(w, "internal error", 500)
		return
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
	if err := s.Store.DeleteProject(r.Context(), p.ID); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, "/?done=deleted", http.StatusSeeOther)
}

// sameOrigin blocks cross-site form posts (CSRF) to the UI's state-changing endpoints.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
	return true // non-browser client
}

func (s *Server) uiStartScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if _, err := s.Store.GetProject(r.Context(), id); err != nil {
		http.NotFound(w, r)
		return
	}
	sc, _, err := s.Store.Enqueue(r.Context(), id, "manual", "")
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/scans/%d?done=queued", sc.ID), http.StatusSeeOther)
}

// ---------- scan ----------

type findingGroup struct {
	Rule, Label, Severity string
	Findings              []diff.Finding
}

func groupFindings(fs []diff.Finding) []findingGroup {
	by := map[string]*findingGroup{}
	var order []string
	for _, f := range fs {
		g := by[f.Rule]
		if g == nil {
			g = &findingGroup{Rule: f.Rule, Label: ruleLabel(f.Rule), Severity: "warning"}
			by[f.Rule] = g
			order = append(order, f.Rule)
		}
		if f.Severity == "error" {
			g.Severity = "error"
		}
		g.Findings = append(g.Findings, f)
	}
	out := make([]findingGroup, 0, len(order))
	for _, k := range order {
		g := by[k]
		slices.SortStableFunc(g.Findings, func(a, b diff.Finding) int {
			return cmp.Or(cmp.Compare(sevRank(a.Severity), sevRank(b.Severity)), cmp.Compare(a.Journey, b.Journey), cmp.Compare(a.Device, b.Device))
		})
		out = append(out, *g)
	}
	slices.SortStableFunc(out, func(a, b findingGroup) int {
		return cmp.Or(cmp.Compare(sevRank(a.Severity), sevRank(b.Severity)), cmp.Compare(len(b.Findings), len(a.Findings)))
	})
	return out
}

func sevRank(s string) int {
	if s == "error" {
		return 0
	}
	return 1
}

type tab struct {
	Key, Label string
	Count      int
}

func (s *Server) uiScan(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	det, err := s.scanDetail(r.Context(), id, 0)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	p, err := s.Store.GetProject(r.Context(), det.Scan.ProjectID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	d := s.page(r.Context(), fmt.Sprintf("Scan #%d · %s", id, p.Name), "", p.ID,
		crumb{"Projects", "/"}, crumb{p.Name, fmt.Sprintf("/projects/%d", p.ID)}, crumb{Label: fmt.Sprintf("Scan #%d", id)})
	d["Scan"], d["Project"], d["Files"], d["Flash"] = det.Scan, p, det.Files, flash(r)
	d["HasReport"] = slices.Contains(det.Files, "report.html")
	if !det.Scan.Done() && det.Scan.Status != store.StatusError {
		d["Refresh"] = 3
	}

	tabKey := r.URL.Query().Get("tab")
	var shown []diff.Finding
	if det.Diff != nil {
		d["Diff"], d["ComparedTo"] = det.Diff, *det.ComparedTo
		tabs := []tab{{"new", "New", len(det.Diff.New)}, {"open", "Still open", len(det.Diff.Persisting)}, {"fixed", "Fixed", len(det.Diff.Resolved)}, {"all", "All findings", len(det.Findings)}}
		if tabKey == "" {
			tabKey = "all"
			if len(det.Diff.New) > 0 {
				tabKey = "new"
			}
		}
		switch tabKey {
		case "new":
			shown = det.Diff.New
		case "open":
			shown = det.Diff.Persisting
		case "fixed":
			shown = det.Diff.Resolved
		default:
			tabKey, shown = "all", det.Findings
		}
		d["Tabs"] = tabs
	} else {
		tabKey, shown = "all", det.Findings
		d["Tabs"] = []tab{{"all", "All findings", len(det.Findings)}}
	}
	d["Tab"], d["Groups"] = tabKey, groupFindings(shown)
	empty := map[string][2]string{
		"new":   {"Nothing new", "No problem appeared since the previous scan."},
		"open":  {"Nothing carried over", "No problem from the previous scan is still open."},
		"fixed": {"Nothing fixed", "No problem from the previous scan disappeared."},
		"all":   {"No findings", "Every journey sent what the tracking plan expects."},
	}[tabKey]
	d["EmptyTitle"], d["EmptyText"] = empty[0], empty[1]
	s.render(w, "scan", d)
}

func (s *Server) staticFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.StripPrefix("/static/", http.FileServerFS(staticFS)).ServeHTTP(w, r)
}
