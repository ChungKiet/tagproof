package api

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"tagproof/server/internal/auditsvc"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

// Audits: type an address, get a report. Asked for by the owner (UI, API), or by any visitor at
// /audit when the server runs with -public-audit. A visitor's result has a random link of its own.

const (
	auditDaily       = "0 6 * * *"
	publicPerHour    = 5                // audits per visitor and hour
	publicMaxWaiting = 20               // public audits in the queue
	publicReuse      = 30 * time.Minute // the same site asked for again gets the report that is there
	maxLogo          = 1 << 20
	auditReportCSP   = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

var reScheme = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)

// noEndDot takes the dots off the end of the host, as in "shop.com." copied from the end of a sentence, and returns the
// host. Servers refuse such a name, or send other content for it.
func noEndDot(u *url.URL) string {
	h := u.Hostname()
	if bare := strings.TrimRight(h, "."); bare != h && strings.HasPrefix(u.Host, h) { // not inside the brackets of an IPv6 address
		u.Host = bare + strings.TrimPrefix(u.Host, h)
	}
	return u.Hostname()
}

// siteURL accepts what people type ("shop.com") and returns the address to audit.
// The CLI checks again, after resolving the name; this gives the answer before anything is queued.
func siteURL(raw string, allowPrivate bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("Type the address of a site, for example shop.example.com.")
	}
	bad := fmt.Errorf("%q is not a web address. It should look like shop.example.com.", clip(raw, 80))
	if strings.Contains(raw, "@") && !strings.ContainsAny(raw, "/:") {
		return "", errors.New("This is an email address. Type the address of the website, for example shop.example.com.")
	}
	if len(raw) > 2000 || !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return "", bad
	}
	if !reScheme.MatchString(raw) {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || noEndDot(u) == "" {
		return "", bad
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("Only http and https addresses can be audited.")
	}
	if u.User != nil {
		return "", errors.New("Leave the user name and password out of the address.")
	}
	h := strings.ToLower(u.Hostname())
	ip, ipErr := netip.ParseAddr(h)
	private := h == "localhost" || strings.HasSuffix(h, ".localhost") || (ipErr == nil && !reconsvc.Public(ip))
	if private && !allowPrivate {
		return "", errors.New("This address is on a private network. Only sites on the public internet can be audited here.")
	}
	if !private && ipErr != nil && !strings.Contains(h, ".") {
		return "", bad
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	return u.String(), nil
}

// productURL checks the product page a person picked, "" when they left it empty. It has to be on the audited site: the
// CLI looks again, because only then it is known where the site forwards visitors to.
func productURL(raw, site string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	bad := fmt.Errorf("%q is not the address of a product page. Open the product in your shop and copy its address.", clip(raw, 80))
	base, err := url.Parse(site)
	if err != nil || len(raw) > 2000 || !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return "", bad
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		raw = base.Scheme + "://" + base.Host + raw
	} else if !reScheme.MatchString(raw) {
		raw = base.Scheme + "://" + strings.TrimPrefix(raw, "//")
	}
	u, err := url.Parse(raw)
	if err != nil || noEndDot(u) == "" || u.User != nil || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return "", bad
	}
	bare := func(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }
	if bare(u.Hostname()) != bare(base.Hostname()) || u.Port() != base.Port() {
		return "", fmt.Errorf("This product is on %s, but the website is %s. Choose a product of the same site.", clip(u.Host, 80), base.Host)
	}
	if strings.Trim(u.Path, "/") == "" && u.RawQuery == "" {
		return "", errors.New("This is the start page, not a product. Open the product in your shop and copy its address.")
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	return u.String(), nil
}

var rePrivateParam = regexp.MustCompile(`(?i)token|key|secret|pass|auth|session|\bsid\b|code|sig|hash|e?mail|phone|tel|name|user|customer|order|checkout|nonce`)

// shareable is an address for a page that others can open: without the parameters that may be somebody's key or name.
func shareable(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	for k, vs := range q {
		if rePrivateParam.MatchString(k) || slices.ContainsFunc(vs, func(v string) bool { return len(v) >= 20 || strings.Contains(v, "@") }) {
			q.Del(k)
		}
	}
	if len(q) < len(u.Query()) {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ---------- one audit ----------

type auditView struct {
	*store.Audit
	*store.Work                        // for the team, in the answer about one audit
	PageURL     string                 `json:"page_url"`
	ShareURL    string                 `json:"share_url,omitempty"`
	Files       []string               `json:"files,omitempty"`
	Platform    string                 `json:"platform,omitempty"`
	Findings    []scanner.AuditFinding `json:"findings,omitempty"`
	Limits      []string               `json:"limits,omitempty"`
	Leads       []scanner.AuditLead    `json:"leads,omitempty"`
	Profile     *scanner.SiteProfile   `json:"profile,omitempty"`
	Compared    *scanner.Compared      `json:"compared,omitempty"`
	report      *scanner.AuditReport
	CanFollow   bool `json:"can_monitor"`
}

var auditFiles = []string{"audit.html", "verification.html", "summary.pdf", "audit.pdf", "audit.json", "audit.md", "journeys.yaml", "tracking-plan.yaml", "audit.log"}

func (s *Server) auditView(a *store.Audit) auditView {
	v := auditView{Audit: a, PageURL: fmt.Sprintf("%s/audits/%d", s.PublicURL, a.ID), ShareURL: s.shareURL(a)}
	if a.ReportDir == "" {
		return v
	}
	for _, f := range auditFiles {
		if _, err := os.Stat(filepath.Join(a.ReportDir, f)); err == nil {
			v.Files = append(v.Files, f)
		}
	}
	if !a.Done() {
		return v
	}
	if rep, err := scanner.LoadAudit(filepath.Join(a.ReportDir, "audit.json")); err == nil {
		v.Profile = rep.Profile
		v.report, v.Findings, v.Limits, v.Leads, v.Compared = rep, rep.Findings, rep.Limits, rep.Leads, rep.Compared
		if rep.Platform != nil {
			v.Platform = *rep.Platform
		}
	} else {
		s.Log.Warn("audit report not readable", "audit", a.ID, "err", err)
	}
	v.CanFollow = slices.Contains(v.Files, "journeys.yaml") && slices.Contains(v.Files, "tracking-plan.yaml")
	return v
}

func (s *Server) brandName(ctx context.Context) string {
	name, err := s.Store.Setting(ctx, auditsvc.BrandName)
	if err != nil {
		s.Log.Warn("brand name", "err", err)
	}
	return name
}

func (s *Server) shareURL(a *store.Audit) string {
	if a.ShareToken == "" || a.ShareEnded(time.Now()) {
		return ""
	}
	return s.PublicURL + "/r/" + a.ShareToken + "/"
}

var errNotApproved = errors.New("Read the report first, then approve it. The daily checks are compared with it.")

// monitor turns a finished audit into a project that repeats its checks every day. alertTo is an email address
// or a webhook, or empty. approved: a person has read the report, which is what later checks are compared with.
func (s *Server) monitor(ctx context.Context, a *store.Audit, alertTo, zone string, approved bool) (*store.Project, int, error) {
	if a.ForProject != 0 { // it belongs to a project already
		p, err := s.Store.GetProject(ctx, a.ForProject)
		return p, 200, err
	}
	if a.ProjectID != 0 {
		p, err := s.Store.GetProject(ctx, a.ProjectID)
		return p, 200, err
	}
	if !a.Done() {
		return nil, 409, errors.New("the audit has not finished")
	}
	if s.auditView(a).CanFollow && !approved {
		return nil, 400, errNotApproved
	}
	webhook, email, err := s.alertTo(alertTo)
	if err != nil {
		return nil, 400, err
	}
	var text [2]string
	for i, f := range []string{"journeys.yaml", "tracking-plan.yaml"} {
		b, err := os.ReadFile(filepath.Join(a.ReportDir, f))
		if err != nil {
			return nil, 409, errors.New("this audit found nothing that can be checked again: no tracking tool was seen on the site")
		}
		text[i] = string(b)
	}
	name := strings.TrimPrefix(host(a.URL), "www.")
	watch := true
	in := projectInput{WebhookURL: webhook, AlertEmail: &email, WatchChanges: &watch, Name: clip(name, 100), Journeys: text[0], Plan: text[1], Schedule: auditDaily, Timezone: &zone}
	p := &store.Project{}
	if code, err := s.apply(ctx, in, p); err != nil {
		return nil, code, err
	}
	err = s.Store.CreateProject(ctx, p)
	if isUniqueErr(err) {
		p.Name = fmt.Sprintf("%s (audit %d)", p.Name, a.ID)
		err = s.Store.CreateProject(ctx, p)
	}
	if err != nil {
		return nil, 500, err
	}
	if err := s.Store.LinkAudit(ctx, a.ID, p.ID); err != nil {
		return nil, 500, err
	}
	// The first scan now: tomorrow's is compared with it, so only what changed raises an alert.
	if _, _, err := s.Store.Enqueue(ctx, p.ID, "manual", ""); err != nil {
		s.Log.Error("first scan of an audited site", "project", p.ID, "err", err)
	}
	return p, 201, nil
}

func (s *Server) deleteAudit(ctx context.Context, id int64) error {
	dir, err := s.Store.DeleteAudit(ctx, id)
	if err != nil {
		return err
	}
	if dir != "" {
		return os.RemoveAll(dir)
	}
	return nil
}

// readOnly takes out of an audit what only those who work on it should have: a link that works without signing in, and who
// asked for daily checks.
func readOnly(ctx context.Context, a *store.Audit) {
	if !can(ctx, analyst) {
		a.ShareToken, a.ShareUntil, a.RequestEmail, a.RequestNote, a.RequestedAt = "", nil, "", "", nil
		a.ApprovedBy, a.ApprovedAt = "", nil
	}
}

func (s *Server) auditFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	name := r.PathValue("file")
	if !ok || !slices.Contains(auditFiles, name) {
		http.NotFound(w, r)
		return
	}
	a, err := s.Store.GetAudit(r.Context(), id)
	if err != nil || a.ReportDir == "" {
		http.NotFound(w, r)
		return
	}
	serveAuditFile(w, r, a, name)
}

func serveAuditFile(w http.ResponseWriter, r *http.Request, a *store.Audit, name string) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", auditReportCSP)
	switch filepath.Ext(name) {
	case ".html":
		if name == "verification.html" {
			// Keep active worksheets offline. Shared reports keep their script-free policy.
			w.Header().Set("Content-Disposition", `attachment; filename="verification.html"`)
		}
		if name == "audit.html" && themeOf(r) != "system" {
			page, err := os.ReadFile(filepath.Join(a.ReportDir, name))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			writeReport(w, r, page)
			return
		}
	case ".yaml", ".md", ".log":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	case ".pdf":
		// The viewer built into browsers needs its own scripts and styles.
		w.Header().Del("Content-Security-Policy")
		kind := "tracking-audit-"
		if name == "summary.pdf" {
			kind = "tracking-summary-"
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+kind+fileSafe(host(a.URL))+`.pdf"`)
	}
	http.ServeFileFS(w, r, os.DirFS(a.ReportDir), name)
}

func fileSafe(s string) string {
	return strings.Trim(regexp.MustCompile(`[^A-Za-z0-9.-]+`).ReplaceAllString(s, "-"), "-.")
}

// ---------- API ----------

func (s *Server) auditFor(w http.ResponseWriter, r *http.Request) *store.Audit {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return nil
	}
	a, err := s.Store.GetAudit(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return nil
	}
	readOnly(r.Context(), a)
	return a
}

func (s *Server) apiListAudits(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	as, err := s.Store.ListAudits(r.Context(), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range as {
		readOnly(r.Context(), &as[i])
	}
	writeJSON(w, 200, as)
}

func (s *Server) apiStartAudit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL      string `json:"url"`
		Product  string `json:"product"`
		TestLead bool   `json:"test_lead"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	u, err := siteURL(in.URL, s.AuditAllowPrivate)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	product, err := productURL(in.Product, u)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.TestLead && s.held(r) {
		writeErr(w, http.StatusForbidden, errHeld.Error())
		return
	}
	a, created, err := s.Store.EnqueueOwnAudit(r.Context(), u, product, in.TestLead)
	if err != nil {
		s.fail(w, err)
		return
	}
	code := http.StatusAccepted
	if !created {
		code = http.StatusOK
	}
	writeJSON(w, code, s.auditView(a))
}

var errFull = errors.New("Too many audits of this workspace are waiting. Try again when some are done.")

// full says why no more audits can start now, or nil when err is something else.
func full(err error) error {
	var day *store.ErrDayFull
	switch {
	case errors.Is(err, store.ErrWorkspaceFull):
		return errFull
	case errors.As(err, &day):
		return fmt.Errorf("You have used all %d audits of the last 24 hours. You can start the next one in %s.", day.Max, wait(time.Until(day.Next)))
	}
	return nil
}

// wait says how long something takes, in words: where the reader's clock stands is not known.
func wait(d time.Duration) string {
	n, unit := int(math.Ceil(d.Minutes())), "minute"
	if n > 90 {
		n, unit = int(math.Ceil(d.Hours())), "hour"
	}
	if n = max(n, 1); n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// allowance puts on a page what is left of the audits of a day.
func (s *Server) allowance(r *http.Request, d map[string]any) {
	a := accessOf(r)
	if a == nil || a.Workspace == nil || a.Workspace.MaxDaily == 0 {
		return
	}
	left, err := s.Store.Allowance(r.Context(), a.Workspace.ID, time.Now())
	if err != nil {
		s.Log.Warn("audits left", "err", err)
		return
	}
	text := fmt.Sprintf("%d of %d audits left. Each one comes back 24 hours after it started.", left.Left, left.Max)
	if left.Left == 0 {
		text = fmt.Sprintf("No audit left. The next one is free in %s.", wait(time.Until(left.Next)))
	}
	d["Allowance"] = text
}

var errNoRecheck = errors.New("only a finished audit can be checked again")

func (s *Server) apiRecheckAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditFor(w, r)
	if a == nil {
		return
	}
	if !a.Done() {
		writeErr(w, 409, errNoRecheck.Error())
		return
	}
	next, created, err := s.Store.EnqueueRecheck(r.Context(), a)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.retested(r, a, next)
	code := http.StatusAccepted
	if !created {
		code = http.StatusOK
	}
	writeJSON(w, code, s.auditView(next))
}

// retested tells the history of both audits.
func (s *Server) retested(r *http.Request, was, next *store.Audit) {
	did(r, fmt.Sprintf("audited the site again (#%d)", next.ID))
	s.note(r, 0, next.ID, fmt.Sprintf("started it to check audit #%d again", was.ID))
}

func (s *Server) uiRecheckAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditPost(w, r)
	if a == nil {
		return
	}
	if !a.Done() {
		s.auditPage(w, r, 409, errors.New("Only a finished audit can be checked again."))
		return
	}
	next, _, err := s.Store.EnqueueRecheck(r.Context(), a)
	if why := full(err); why != nil {
		s.auditPage(w, r, http.StatusTooManyRequests, why)
		return
	}
	if err != nil {
		s.Log.Error("recheck", "audit", a.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	s.retested(r, a, next)
	http.Redirect(w, r, fmt.Sprintf("/audits/%d", next.ID), http.StatusSeeOther)
}

func (s *Server) apiGetAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditFor(w, r)
	if a == nil {
		return
	}
	v := s.auditView(a)
	if can(r.Context(), analyst) {
		all, err := s.Store.WorkOf(r.Context(), 0, a.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		v.Work = cmp.Or(all[store.Subject{Audit: a.ID}], &store.Work{Notes: []store.Remark{}})
	}
	writeJSON(w, 200, v)
}

func (s *Server) apiDeleteAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditFor(w, r)
	if a == nil {
		return
	}
	did(r, fmt.Sprintf("deleted audit #%d", a.ID))
	if err := s.deleteAudit(r.Context(), a.ID); errors.Is(err, store.ErrNotFound) {
		writeErr(w, 409, "the audit is running; wait until it finishes")
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiShareAudit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Shared bool `json:"shared"`
		Days   *int `json:"days"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	days := 0
	if in.Days != nil {
		if days = *in.Days; days < 1 || days > maxShareDays {
			writeErr(w, 400, errShareDays.Error())
			return
		}
	}
	a := s.auditFor(w, r)
	if a == nil {
		return
	}
	if err := s.share(r.Context(), a, in.Shared, days); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, s.auditView(a))
}

const maxShareDays = 90

var errShareDays = fmt.Errorf("A link can work for 1 to %d days.", maxShareDays)

// share turns the link on for a number of days, or off. 0 days: the usual time for a new link, and no change to one
// that works already. The link itself stays the same as long as it works.
func (s *Server) share(ctx context.Context, a *store.Audit, on bool, days int) error {
	works := a.ShareToken != "" && !a.ShareEnded(time.Now())
	if (on && works && days == 0) || (!on && a.ShareToken == "") {
		return nil
	}
	var until *time.Time
	if on {
		t := time.Now().Add(store.ShareFor)
		if days > 0 {
			t = time.Now().AddDate(0, 0, days)
		}
		until = &t
	}
	now, err := s.Store.ShareAudit(ctx, a.ID, until)
	if err != nil {
		return err
	}
	a.ShareToken, a.ShareUntil = now.ShareToken, now.ShareUntil
	if who := accessIn(ctx); who != nil {
		if who.did = "turned off the share link"; on {
			who.did = "shared the report until " + until.UTC().Format("2 Jan 2006")
		}
	}
	return nil
}

func (s *Server) apiMonitorAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditFor(w, r)
	if a == nil {
		return
	}
	var in struct {
		AlertTo  string `json:"alert_to"`
		Approved bool   `json:"approved"`
		Timezone string `json:"timezone"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err == nil && len(bytes.TrimSpace(body)) > 0 { // the body is optional
		err = json.Unmarshal(body, &in)
	}
	if err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	p, code, err := s.monitor(r.Context(), a, in.AlertTo, in.Timezone, in.Approved)
	if errors.Is(err, errNotApproved) {
		err = fmt.Errorf(`%w Send "approved": true once a person has read it.`, err)
	}
	if err != nil {
		if code == 500 {
			s.fail(w, err)
			return
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, code, s.view(r.Context(), *p, true))
}

// ---------- UI ----------

var auditAreas = map[string]string{"consent": "Cookie consent", "shop": "Shop events", "leads": "Leads", "pages": "Every page", "quality": "Data quality", "privacy": "Personal data"}

type auditGate struct{ Class, Label string }

func gateOfAudit(a store.Audit) auditGate {
	switch {
	case a.Status == store.AuditQueued:
		return auditGate{"running", "Waiting"}
	case a.Status == store.AuditRunning:
		return auditGate{"running", fmt.Sprintf("Checking %d%%", a.Progress)}
	case a.Status == store.AuditError:
		return auditGate{"error", "Could not run"}
	case a.Errors > 0:
		return auditGate{"blocked", fmt.Sprintf("%d to fix", a.Errors)}
	case a.Warnings > 0:
		return auditGate{"error", fmt.Sprintf("%d to improve", a.Warnings)}
	}
	for _, x := range a.Areas {
		if x.Status == "partial" {
			return auditGate{"error", "Not fully checked"}
		}
	}
	return auditGate{"passing", "No problem found"}
}

type auditAreaRow struct{ Area, Name, Class, Label, Note, Find string } // Find: its first finding

func auditAreaRows(as []store.AuditArea) []auditAreaRow {
	var out []auditAreaRow
	untracked := trackingHealth(as).Untracked
	for _, a := range as {
		// Older reports called these right on a site without any tool.
		if untracked && a.Status == "pass" && (a.Area == "consent" || a.Area == "leads") {
			a.Status = "skipped"
			if a.Area == "leads" {
				a.Note = "No tool is there to learn of a call or a message"
			}
		}
		row := auditAreaRow{Area: a.Area, Name: cmpOr(auditAreas[a.Area], a.Area), Note: a.Note}
		switch a.Status {
		case "pass":
			row.Class, row.Label = "ok", "OK"
		case "warning":
			row.Class, row.Label = "warn", "Improve"
		case "fail":
			row.Class, row.Label = "bad", "Fix"
		case "partial":
			row.Class, row.Label = "none", "Not fully checked"
		default:
			row.Class, row.Label = "none", "Not checked"
		}
		out = append(out, row)
	}
	return out
}

// leadTo points every part to its first finding.
func leadTo(rows []auditAreaRow, fs []scanner.AuditFinding) []auditAreaRow {
	for i := range rows {
		if j := slices.IndexFunc(fs, func(f scanner.AuditFinding) bool { return f.Area == rows[i].Area }); j >= 0 {
			rows[i].Find = fs[j].ID
		}
	}
	return rows
}

// auditStart is what somebody typed to start an audit, and what is wrong with it.
type auditStart struct {
	URL, Product  string
	Err, ErrThere error // about the address; about the product
}

func (a auditStart) into(d map[string]any) {
	d["URL"], d["Product"], d["Error"], d["ProductError"] = a.URL, a.Product, a.Err, a.ErrThere
}

// readAuditStart checks both addresses. The returned url and product are only of use when nothing is wrong.
func readAuditStart(r *http.Request, allowPrivate bool) (in auditStart, url, product string, ok bool) {
	in.URL, in.Product = r.PostFormValue("url"), r.PostFormValue("product")
	if url, in.Err = siteURL(in.URL, allowPrivate); in.Err == nil {
		product, in.ErrThere = productURL(in.Product, url)
	}
	return in, url, product, in.Err == nil && in.ErrThere == nil
}

func (s *Server) auditsPage(w http.ResponseWriter, r *http.Request, code int, typed auditStart) {
	as, err := s.Store.ListAudits(r.Context(), 100)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d := s.page(r, "Audits", "audits")
	s.allowance(r, d)
	for i := range as {
		readOnly(r.Context(), &as[i])
	}
	staff := can(r.Context(), analyst)
	d["Cards"], d["Say"] = printCards(as), sayOfReports(as, staff, len(as) == 100)
	typed.into(d)
	for _, a := range as {
		if a.Active() {
			d["SoftRefresh"] = 5
			break
		}
	}
	name, err1 := s.Store.Setting(r.Context(), auditsvc.BrandName)
	logo, err2 := s.Store.Setting(r.Context(), auditsvc.BrandLogo)
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d["BrandName"], d["BrandLogo"], d["PublicAudit"], d["PublicURL"] = name, logo, s.PublicAudit, s.PublicURL
	d["Held"] = s.held(r)
	s.renderCode(w, code, "audits", d)
}

// uiAudits also takes ?url= from the browser extension: the address is filled in, never started by a link.
func (s *Server) uiAudits(w http.ResponseWriter, r *http.Request) {
	s.auditsPage(w, r, 200, auditStart{URL: clip(r.URL.Query().Get("url"), 2000), Product: clip(r.URL.Query().Get("product"), 2000)})
}

func (s *Server) uiStartAudit(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	in, u, product, ok := readAuditStart(r, s.AuditAllowPrivate)
	if !ok {
		if r.PostFormValue("from") == "start" {
			s.startPage(w, r, 400, in)
		} else {
			s.auditsPage(w, r, 400, in)
		}
		return
	}
	lead := r.PostFormValue("test_lead") == "1"
	if lead && s.held(r) {
		s.refused(w, r, http.StatusForbidden, errHeld.Error())
		return
	}
	a, _, err := s.Store.EnqueueOwnAudit(r.Context(), u, product, lead)
	if in.Err = full(err); in.Err != nil {
		if r.PostFormValue("from") == "start" {
			s.startPage(w, r, http.StatusTooManyRequests, in)
		} else {
			s.auditsPage(w, r, http.StatusTooManyRequests, in)
		}
		return
	}
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/audits/%d", a.ID), http.StatusSeeOther)
}

func (s *Server) uiAudit(w http.ResponseWriter, r *http.Request) { s.auditPage(w, r, 200, nil) }

func (s *Server) auditPage(w http.ResponseWriter, r *http.Request, code int, actErr error) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	a, err := s.Store.GetAudit(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	readOnly(r.Context(), a)
	v := s.auditView(a)
	d := s.page(r, "Audit of "+host(a.URL), "audits")
	d["Audit"], d["Gate"], d["Areas"], d["Error"] = v, gateOfAudit(*a), leadTo(auditAreaRows(a.Areas), v.Findings), actErr
	d["HasSummary"] = slices.Contains(v.Files, "summary.pdf")
	d["Health"] = trackingHealth(a.Areas)
	if a.Done() {
		if past, err := s.Store.AuditHistory(r.Context(), a); err == nil {
			if len(past) > 1 {
				d["History"] = historyFor(past)
			}
		} else {
			s.Log.Warn("load audit history", "audit", a.ID, "err", err)
		}
	}
	d["HasVerification"] = slices.Contains(v.Files, "verification.html")
	d["HasHTML"], d["HasPDF"] = slices.Contains(v.Files, "audit.html"), slices.Contains(v.Files, "audit.pdf")
	d["HasLog"] = slices.Contains(v.Files, "audit.log")
	d["Report"] = v.report
	if v.Profile == nil {
		d["Ways"] = waysOf(nil, v.Leads)
	} else {
		d["Buttons"] = buttonGroups(v.Profile.Buttons)
		d["Ways"] = waysOf(v.Profile.Buttons, v.Leads)
		d["ReviewButtons"] = slices.ContainsFunc(v.Profile.Buttons, func(b scanner.ButtonCheck) bool { return b.Status != "seen" })
	}
	m := auditSheet(v.report)
	if a.RecheckOf != 0 {
		if b, err := s.Store.GetAudit(r.Context(), a.RecheckOf); err == nil {
			d["Earlier"] = b
			if v.Compared != nil && b.ReportDir != "" {
				if old, err := scanner.LoadAudit(filepath.Join(b.ReportDir, "audit.json")); err == nil {
					m.mend(auditSheet(old), v.Compared.Fixed)
				}
			}
		}
	}
	if m != nil {
		m.Linked = true
		d["Sheet"] = m
	}
	if a.Done() {
		var fresh []scanner.ComparedFinding
		if v.Compared != nil {
			fresh = v.Compared.Fresh
		}
		d["Issues"] = issueGroups(v.Findings, m, clues(investigate(v.report)), fresh)
	}
	if id := cmp.Or(a.ForProject, a.ProjectID); id != 0 {
		if p, err := s.Store.GetProject(r.Context(), id); err == nil {
			d["Project"] = p
		}
	}
	box, err := s.boxes(r, 0, a.ID, "")
	if err != nil {
		s.broken(w, "audit", err)
		return
	}
	d["Work"], d["Past"] = box(store.Subject{Audit: a.ID}, fmt.Sprintf("/audits/%d", a.ID), "audit", "this audit"), s.past(r, 0, a.ID)
	if a.Done() {
		work, _ := d["Work"].(*workBox)
		p, _ := d["Project"].(*store.Project)
		again, err := s.Store.Rechecked(r.Context(), a.ID)
		if err != nil {
			s.Log.Warn("later audit", "audit", a.ID, "err", err)
		}
		steps := auditSteps(a, can(r.Context(), owner), work, v.CanFollow, p != nil, again, v.ShareURL != "")
		if a.Asked() && p == nil { // somebody waits for an answer
			for i := range steps {
				steps[i].Open = steps[i].Key == "daily"
			}
		}
		d["Steps"], d["CanWatch"] = steps, v.CanFollow || p != nil
	}
	if v.Compared != nil {
		d["Compared"] = comparedGroups(v.Compared)
	}
	d["AlertTo"] = clip(r.PostFormValue("alert_to"), 1000)
	if d["AlertTo"] == "" && s.MailReady {
		d["AlertTo"] = a.RequestEmail
	}
	if v.report != nil {
		d["Look"], d["Improve"] = v.report.Summary.Checks, a.Warnings-v.report.Summary.Checks
	}
	if a.Active() {
		d["Refresh"] = 3
		if a.Status == store.AuditQueued {
			d["Ahead"], d["WaitMinutes"] = s.queueTime(r.Context(), a)
		}
	}
	s.renderCode(w, code, "audit", d)
}

type comparedGroup struct {
	Label, Class, Text string
	Findings           []scanner.ComparedFinding
}

func comparedGroups(c *scanner.Compared) []comparedGroup {
	return []comparedGroup{
		{"Fixed", "green", "The same step was done again and the problem is gone. Its ticket can be closed.", c.Fixed},
		{"Still there", "red", "", c.Open},
		{"New", "amber", "", c.Fresh},
		{"Cannot be compared", "plain", "Not seen this time, but this audit did not look at the same place. Keep the ticket open.", c.Unsure},
	}
}

// queueTime says how many audits come first and in about how many minutes the result will be there.
func (s *Server) queueTime(ctx context.Context, a *store.Audit) (ahead, minutes int) {
	ahead, err1 := s.Store.AuditsAhead(ctx, a)
	each, err2 := s.Store.AuditDuration(ctx)
	if err := errors.Join(err1, err2); err != nil {
		s.Log.Warn("waiting time", "err", err)
		return ahead, 0
	}
	rounds := ahead/max(s.AuditWorkers, 1) + 1
	return ahead, int((time.Duration(rounds)*each + time.Minute - 1) / time.Minute)
}

// auditPost checks a form post about one audit.
func (s *Server) auditPost(w http.ResponseWriter, r *http.Request) *store.Audit {
	id, ok := pathID(r)
	if !ok || !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	a, err := s.Store.GetAudit(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	return a
}

func (s *Server) uiShareAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditPost(w, r)
	if a == nil {
		return
	}
	on, days := r.PostFormValue("on") == "1", 0
	if v := r.PostFormValue("days"); on && v != "" {
		var err error
		if days, err = strconv.Atoi(v); err != nil || days < 1 || days > maxShareDays {
			http.Error(w, errShareDays.Error(), 400)
			return
		}
	}
	had := s.shareURL(a) != ""
	if err := s.share(r.Context(), a, on, days); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	done := "unshared"
	if on {
		done = "shared"
		if had {
			done = "share-longer"
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/audits/%d?done=%s", a.ID, done), http.StatusSeeOther)
}

func (s *Server) uiMonitorAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditPost(w, r)
	if a == nil {
		return
	}
	p, code, err := s.monitor(r.Context(), a, r.PostFormValue("alert_to"), browserZone(r), r.PostFormValue("approved") == "1")
	if err != nil {
		if code == 500 {
			s.Log.Error("audit to project", "audit", a.ID, "err", err)
			err = errors.New("The project could not be created. Details are in the server log.")
		}
		s.auditPage(w, r, code, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=created", p.ID), http.StatusSeeOther)
}

func (s *Server) uiDeleteAudit(w http.ResponseWriter, r *http.Request) {
	a := s.auditPost(w, r)
	if a == nil {
		return
	}
	did(r, fmt.Sprintf("deleted audit #%d", a.ID))
	if err := s.deleteAudit(r.Context(), a.ID); errors.Is(err, store.ErrNotFound) {
		s.auditPage(w, r, 409, errors.New("The audit is running. Wait until it finishes to delete it."))
		return
	} else if err != nil {
		s.Log.Error("delete audit", "audit", a.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, "/audits?done=audit-deleted", http.StatusSeeOther)
}

// ---------- branding ----------

// logoExt recognises an image by its content. SVG is left out: it can carry scripts.
func logoExt(b []byte) string {
	return map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp"}[http.DetectContentType(b)]
}

func (s *Server) uiSaveBranding(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLogo+64<<10)
	if err := r.ParseMultipartForm(maxLogo + 64<<10); err != nil {
		s.auditsPage(w, r, 400, auditStart{Err: errors.New("The logo must be smaller than 1 MB.")})
		return
	}
	name := strings.TrimSpace(r.PostFormValue("brand_name"))
	if len(name) > 200 || utf8.RuneCountInString(name) > 80 || !utf8.ValidString(name) {
		s.auditsPage(w, r, 400, auditStart{Err: errors.New("The name can have 80 characters at most.")})
		return
	}
	err := func() error {
		file, _, err := r.FormFile("brand_logo")
		if errors.Is(err, http.ErrMissingFile) {
			if r.PostFormValue("remove_logo") != "" {
				return s.Store.SetSetting(r.Context(), auditsvc.BrandLogo, "")
			}
			return nil
		}
		if err != nil {
			return err
		}
		defer file.Close()
		b, err := io.ReadAll(io.LimitReader(file, maxLogo+1))
		if err != nil {
			return err
		}
		ext := logoExt(b)
		if ext == "" || len(b) > maxLogo {
			return errBadLogo
		}
		dir := auditsvc.BrandDir(s.DataDir, accessOf(r).Workspace.ID)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "logo"+ext), b, 0o644); err != nil {
			return err
		}
		return s.Store.SetSetting(r.Context(), auditsvc.BrandLogo, "logo"+ext)
	}()
	if errors.Is(err, errBadLogo) {
		s.auditsPage(w, r, 400, auditStart{Err: err})
		return
	}
	if err == nil {
		err = s.Store.SetSetting(r.Context(), auditsvc.BrandName, name)
	}
	if err != nil {
		s.Log.Error("branding", "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, "/audits?done=branding", http.StatusSeeOther)
}

var errBadLogo = errors.New("The logo must be a PNG, JPEG or WebP image smaller than 1 MB.")

func (s *Server) uiBrandLogo(w http.ResponseWriter, r *http.Request) {
	name, err := s.Store.Setting(r.Context(), auditsvc.BrandLogo)
	if err != nil || name == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFileFS(w, r, os.DirFS(auditsvc.BrandDir(s.DataDir, accessOf(r).Workspace.ID)), name)
}

// ---------- public audits and shared reports ----------

// visitRate allows each visitor a number of audits per hour.
type visitRate struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func (v *visitRate) allow(key string, now time.Time, max int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.m == nil {
		v.m = map[string][]time.Time{}
	}
	for k, ts := range v.m {
		if ts = slices.DeleteFunc(ts, func(t time.Time) bool { return now.Sub(t) >= time.Hour }); len(ts) == 0 {
			delete(v.m, k)
		} else {
			v.m[k] = ts
		}
	}
	if len(v.m[key]) >= max {
		return false
	}
	v.m[key] = append(v.m[key], now)
	return true
}

// visitor identifies who asks: the IPv4 address, or the /64 network one IPv6 customer gets.
func (s *Server) visitor(r *http.Request) string {
	ip := clientIP(r)
	if s.TrustProxy {
		// The last entry was added by our own proxy; earlier ones can be made up by the visitor.
		if vs := r.Header.Values("X-Forwarded-For"); len(vs) > 0 {
			parts := strings.Split(vs[len(vs)-1], ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(last) != nil {
				ip = last
			}
		}
	}
	if a, err := netip.ParseAddr(ip); err == nil {
		if a = a.Unmap(); a.Is6() {
			if p, err := a.WithZone("").Prefix(64); err == nil {
				return p.String()
			}
		}
		return a.String()
	}
	return ip
}

func (s *Server) renderPublicAudit(w http.ResponseWriter, r *http.Request, code int, typed auditStart) {
	d := s.page(r, "Free tracking and cookie consent audit", "")
	typed.into(d)
	if s.FreeAudit != nil {
		d["TurnstileKey"] = s.FreeAudit.siteKey
	}
	d["Fresh"] = r.FormValue("fresh") == "1"
	if demo, err := loadDemo(); err == nil {
		m := auditSheet(&demo.audit)
		m.Fresh = code == http.StatusOK // drawn once for who opens the page, not again after a wrong address
		d["Sheet"] = m
	}
	d["Since"] = clip(r.FormValue("since"), 100)
	s.renderCode(w, code, "public", d)
}

func (s *Server) publicAuditForm(w http.ResponseWriter, r *http.Request) {
	if !s.PublicAudit {
		http.Redirect(w, r, "/audits", http.StatusSeeOther)
		return
	}
	s.renderPublicAudit(w, r, 200, auditStart{URL: clip(r.URL.Query().Get("url"), 2000), Product: clip(r.URL.Query().Get("product"), 2000)})
}

func (s *Server) publicAuditStart(w http.ResponseWriter, r *http.Request) {
	if !s.PublicAudit {
		http.NotFound(w, r)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	in, u, product, ok := readAuditStart(r, false)
	if !ok {
		s.renderPublicAudit(w, r, 400, in)
		return
	}
	once := r.PostFormValue("once") // the page's own mark: pressing its button twice is one audit
	if len(once) > 64 {
		once = ""
	}
	if s.FreeAudit != nil {
		s.startFreeAudit(w, r, in, u, product, once)
		return
	}
	if a, err := s.Store.PublicAuditOnce(r.Context(), u, product, once); err == nil {
		s.toOwnAudit(w, r, a)
		return
	}
	if !s.visitors.allow(s.visitor(r), time.Now(), publicPerHour) {
		in.Err = fmt.Errorf("You have started %d audits in the last hour. Please try again later.", publicPerHour)
		s.renderPublicAudit(w, r, 429, in)
		return
	}
	if r.PostFormValue("fresh") != "1" {
		if a := s.reusePublicAudit(r.Context(), u, product, once); a != nil {
			s.toOwnAudit(w, r, a)
			return
		}
	}
	a, err := s.Store.EnqueuePublicAudit(r.Context(), u, product, publicMaxWaiting, once, s.earlierPublic(r, u))
	if errors.Is(err, store.ErrQueueFull) {
		in.Err = errors.New("Many audits are waiting right now. Please try again in a few minutes.")
		s.renderPublicAudit(w, r, 503, in)
		return
	}
	if err != nil {
		s.Log.Error("public audit", "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	s.toOwnAudit(w, r, a)
}

const ownerCookie = "tagproof_own"

// toOwnAudit sends the visitor who started an audit to its page. The link can be passed on, and then only shows the
// report; this browser also holds the key, which lets it ask for daily checks and see what it asked.
func (s *Server) toOwnAudit(w http.ResponseWriter, r *http.Request, a *store.Audit) {
	page := "/r/" + a.ShareToken + "/"
	lifetime := sessionLong
	if a.Public && a.ShareUntil != nil {
		lifetime = time.Until(*a.ShareUntil)
	}
	http.SetCookie(w, &http.Cookie{Name: ownerCookie, Value: a.OwnerKey, Path: page, MaxAge: max(1, int(lifetime.Seconds())),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || strings.HasPrefix(s.PublicURL, "https://")})
	http.Redirect(w, r, page, http.StatusSeeOther)
}

func ownsAudit(r *http.Request, a *store.Audit) bool {
	c, err := r.Cookie(ownerCookie)
	return err == nil && a.OwnerKey != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.OwnerKey)) == 1
}

// earlierPublic is the finished audit a visitor comes from to check the same site again, or 0. The visitor names it by
// its private link, so nobody is shown a comparison with a report they could not read.
func (s *Server) earlierPublic(r *http.Request, u string) int64 {
	a, err := s.Store.AuditByShareToken(r.Context(), r.PostFormValue("since"))
	if err != nil || !a.Done() || host(a.URL) != host(u) {
		return 0
	}
	return a.ID
}

// reusePublicAudit answers with a copy of a report made a moment ago, so that a link shared with many people does not
// open the same shop again and again. Every visitor still gets a private link. nil: a new audit is needed.
func (s *Server) reusePublicAudit(ctx context.Context, u, product, once string) *store.Audit {
	from, err := s.Store.RecentPublicAudit(ctx, u, product, time.Now().Add(-publicReuse))
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err == nil {
		var a *store.Audit
		a, err = s.Store.AddPublicCopy(ctx, from, once, func(id int64) (string, error) {
			dir := auditsvc.Dir(s.DataDir, id)
			if err := os.CopyFS(dir, os.DirFS(from.ReportDir)); err != nil {
				os.RemoveAll(dir)
				return "", err
			}
			return dir, nil
		})
		if err == nil {
			return a
		}
	}
	s.Log.Warn("recent audit not reused", "err", err)
	return nil
}

func (s *Server) sharedFor(w http.ResponseWriter, r *http.Request) *store.Audit {
	w.Header().Set("X-Robots-Tag", "noindex")
	a, err := s.Store.AuditByShareToken(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrLinkEnded) {
		s.renderCode(w, http.StatusGone, "linkended", s.page(r, "This link has ended", ""))
		return nil
	}
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	return a
}

// sharedAudit is the page behind a share link: progress first, then the report itself.
func (s *Server) sharedAudit(w http.ResponseWriter, r *http.Request) {
	a := s.sharedFor(w, r)
	if a == nil {
		return
	}
	if a.Done() {
		s.sharedReport(w, r, a)
		return
	}
	d := s.page(r, "Audit of "+host(a.URL), "")
	d["Audit"], d["PublicAudit"] = a, s.PublicAudit
	if a.Active() {
		d["Refresh"] = 3
		if a.Status == store.AuditQueued {
			d["Ahead"], d["WaitMinutes"] = s.queueTime(r.Context(), a)
		}
	}
	s.render(w, "sharedwait", d)
}

// TagProof generates the HTML and escapes site text. The brand precedes the
// header. All images after it are visit screenshots, including in old reports.
var reportImage = regexp.MustCompile(`(?is)<figure class="shot">.*?</figure>|<img\b[^>]*>`)

func (s *Server) sharedReport(w http.ResponseWriter, r *http.Request, a *store.Audit) {
	page, err := os.ReadFile(filepath.Join(a.ReportDir, "audit.html"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Remove the embedded bytes, not just their display. Keep the owner's original.
	start := max(0, bytes.Index(page, []byte("<header>")))
	page = append(page[:start], reportImage.ReplaceAll(page[start:], nil)...)
	if !a.Public || !s.PublicAudit {
		writeReport(w, r, page)
		return
	}
	again := "/audit?fresh=1&amp;url=" + url.QueryEscape(shareable(a.URL)) + "&amp;since=" + a.ShareToken
	if a.Product != "" {
		again += "&amp;product=" + url.QueryEscape(shareable(a.Product))
	}
	if a.FinishedAt != nil && a.QueuedAt.After(*a.FinishedAt) {
		page = bytes.Replace(page, []byte("</header>"), fmt.Appendf(nil, `</header><p style="max-width:1296px;margin:0 auto;padding:18px 24px 0">This site was checked %d minutes ago; this is that report. Changed something since? <a href="%s">Check it again now</a>.</p>`,
			max(1, int(time.Since(*a.FinishedAt).Minutes())), again), 1)
	}
	daily := ""
	if s.canAsk(a) && ownsAudit(r, a) {
		text, link := "Tracking breaks without warning when a theme, plugin or tag changes. These visits can be repeated every morning, with a message when something new is wrong.", "Ask for daily checks"
		if a.ProjectID != 0 {
			text, link = "This site is checked every morning.", "See the details"
		} else if a.Asked() {
			text, link = "You asked for daily checks of this site.", "See your request"
		}
		daily = `<section style="margin-top:40px;padding:20px 24px;border:1px solid var(--line)"><h2 style="margin:0 0 6px">Find out the day it breaks</h2><p style="margin:0 0 16px">` + text +
			`</p><a href="/r/` + a.ShareToken + `/monitor" style="display:inline-block;padding:10px 18px;border:1px solid currentColor;font-weight:600;text-decoration:none">` + link + `</a></section>`
	}
	retention := "30 days"
	if s.FreeAudit != nil && a.ShareUntil != nil {
		retention = "24 hours from submission"
	}
	// Everything from the audited site is escaped in the report, so the first "<footer>" is its own.
	page = bytes.Replace(page, []byte("<footer>"), []byte(daily+`<p style="margin-top:40px">Fixed something? <a href="`+again+`">Check this site again</a> and see what is fixed, or <a href="/audit">check another site</a>. This page is kept for `+retention+`.</p><footer>`), 1)
	writeReport(w, r, page)
}

func writeReport(w http.ResponseWriter, r *http.Request, page []byte) {
	if theme := themeOf(r); theme != "system" {
		page = bytes.Replace(page, []byte(`<html lang="en">`), []byte(`<html lang="en" data-theme="`+theme+`">`), 1)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", auditReportCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page)
}

func (s *Server) exampleAudit(w http.ResponseWriter, r *http.Request) {
	writeReport(w, r, exampleReport)
}

func (s *Server) sharedAuditPDF(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := s.sharedFor(w, r)
		if a == nil {
			return
		}
		if !a.Done() {
			http.NotFound(w, r)
			return
		}
		serveAuditFile(w, r, a, name)
	}
}
