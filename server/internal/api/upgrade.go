package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
	"tagproof/server/internal/watch"
)

// Plan upgrades: a new audit of the site proposes checks that the plan in use does not have. They are merged into the
// files (see src/upgrade.ts), shown line by line, and written only when somebody agrees. The files there were are kept.

const (
	upgradeNone     = "none"     // nobody asked
	upgradeChecking = "checking" // the audit is waiting or running
	upgradeFailed   = "failed"
	upgradeCurrent  = "current" // the plan has every check of the new audit
	upgradeReady    = "ready"
)

type planUpgrade struct {
	Status  string `json:"status"`
	AuditID int64  `json:"audit_id,omitempty"`
	Message string `json:"message,omitempty"`
	*scanner.PlanUpgrade
	// Reviewed names exactly these changes to exactly these files. Applying needs it.
	Reviewed string `json:"reviewed,omitempty"`

	Audit *store.Audit `json:"-"`
}

// upgradeCache keeps the last merge of each project: the project page asks for it on every view.
type upgradeCache struct {
	mu   sync.Mutex
	last map[int64]cachedUpgrade
}
type cachedUpgrade struct {
	key string
	up  *scanner.PlanUpgrade
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hasFiles(dir string) bool {
	if dir == "" {
		return false
	}
	for _, f := range []string{"journeys.yaml", "tracking-plan.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return false
		}
	}
	return true
}

func (s *Server) upgradeOf(ctx context.Context, p *store.Project) planUpgrade {
	a, err := s.Store.UpgradeAudit(ctx, p.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && a.ID == p.BaseAudit) {
		return planUpgrade{Status: upgradeNone}
	}
	if err != nil {
		s.Log.Error("plan upgrade", "project", p.ID, "err", err)
		return planUpgrade{Status: upgradeFailed, Message: "The proposal could not be read. Details are in the server log."}
	}
	u := planUpgrade{Status: upgradeFailed, AuditID: a.ID, Audit: a}
	switch {
	case a.Active():
		u.Status = upgradeChecking
		return u
	case !a.Done():
		u.Message = a.Message
		return u
	case !hasFiles(a.ReportDir):
		u.Message = "The new audit saw no tracking tool send anything, so it has nothing to propose. If the site should have tracking, look at the audit first."
		return u
	}
	up, err := s.mergePlan(ctx, p, a)
	if err != nil {
		var cfg *scanner.ConfigError
		if errors.As(err, &cfg) {
			u.Message = cfg.Msg
		} else {
			s.Log.Error("plan upgrade", "project", p.ID, "audit", a.ID, "err", err)
			u.Message = "The proposal could not be made. Details are in the server log."
		}
		return u
	}
	u.PlanUpgrade, u.Status = up, upgradeCurrent
	if len(up.Added) > 0 {
		u.Status, u.Reviewed = upgradeReady, digest(p.Journeys, p.Plan, up.Journeys, up.Plan)
	}
	return u
}

func (s *Server) mergePlan(ctx context.Context, p *store.Project, a *store.Audit) (*scanner.PlanUpgrade, error) {
	job := scanner.UpgradeJob{Journeys: p.Journeys, Plan: p.Plan, From: a.ReportDir}
	// What the files looked like when they were written says which checks somebody took out since.
	base, err := s.Store.GetAudit(ctx, p.BaseAudit)
	if errors.Is(err, store.ErrNotFound) {
		base, err = s.Store.FirstAudit(ctx, p.ID)
	}
	if err == nil && hasFiles(base.ReportDir) {
		job.Base = base.ReportDir
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	key := digest(p.Journeys, p.Plan, job.From, job.Base)
	s.upgrades.mu.Lock()
	defer s.upgrades.mu.Unlock()
	if c, ok := s.upgrades.last[p.ID]; ok && c.key == key {
		return c.up, nil
	}
	up, err := s.Scanner.UpgradePlan(ctx, job)
	if err != nil {
		return nil, err
	}
	if s.upgrades.last == nil {
		s.upgrades.last = map[int64]cachedUpgrade{}
	}
	s.upgrades.last[p.ID] = cachedUpgrade{key, up}
	return up, nil
}

// startUpgrade audits the project's site again. The project is only read.
func (s *Server) startUpgrade(ctx context.Context, p *store.Project) (*store.Audit, bool, int, error) {
	site, product := watch.Site(p), ""
	// The audit may have started below the root ("/en/"), which base_url does not say.
	if a, err := s.Store.FirstAudit(ctx, p.ID); err == nil && strings.EqualFold(host(a.URL), host(site)) {
		site, product = a.URL, a.Product
	}
	u, err := siteURL(site, s.AuditAllowPrivate)
	if err != nil {
		return nil, false, 409, fmt.Errorf("The site of this project cannot be audited: %w", err)
	}
	a, created, err := s.Store.EnqueueUpgradeAudit(ctx, p.ID, u, product)
	if err != nil {
		return nil, false, 500, err
	}
	return a, created, 202, nil
}

// replacePlan puts a version that somebody has looked at in place, and scans with it.
func (s *Server) replacePlan(ctx context.Context, p, to *store.Project, reason, ref string) (int, error) {
	if err := s.Scanner.Validate(ctx, to.Journeys, to.Plan); err != nil {
		var cfg *scanner.ConfigError
		if errors.As(err, &cfg) {
			return 422, fmt.Errorf("invalid plan or journeys: %s", cfg.Msg)
		}
		return 500, err
	}
	if err := s.Store.ReplacePlan(ctx, p, to, reason); errors.Is(err, store.ErrChanged) {
		return 409, errReview
	} else if err != nil {
		return 500, err
	}
	if fresh, err := s.Store.GetProject(ctx, p.ID); err == nil {
		*p = *fresh
	}
	if _, _, err := s.Store.Enqueue(ctx, p.ID, "manual", ref); err != nil {
		s.Log.Error("scan after a plan change", "project", p.ID, "err", err)
	}
	return 200, nil
}

var errReview = errors.New("The plan has changed since you looked at this. Nothing was written. Look at the changes again.")

func (s *Server) applyUpgrade(ctx context.Context, p *store.Project, reviewed string) (int, error) {
	u := s.upgradeOf(ctx, p)
	if u.Status != upgradeReady {
		return 409, errors.New("There is no proposal to apply.")
	}
	if reviewed != u.Reviewed {
		return 409, errReview
	}
	to := *p
	to.Journeys, to.Plan, to.BaseAudit = u.Journeys, u.Plan, u.AuditID
	if p.ApprovedAt != nil { // approved, and so was every change to it, just now. By whom is not known.
		now := time.Now().UTC()
		to.ApprovedAt, to.ApprovedBy = &now, ""
	}
	return s.replacePlan(ctx, p, &to, "upgrade", "plan upgrade")
}

func restoreDigest(p *store.Project, v *store.PlanVersion) string {
	return digest(checksDigest(p), checksDigest(v.At(p)))
}

func (s *Server) restorePlan(ctx context.Context, p *store.Project, v *store.PlanVersion, reviewed string) (int, error) {
	if reviewed != restoreDigest(p, v) {
		return 409, errReview
	}
	code, err := s.replacePlan(ctx, p, v.At(p), "restore", fmt.Sprintf("version %d restored", v.Version))
	if err == nil {
		// Otherwise the upgrade that was just undone would be offered again at once.
		if err := s.Store.DropUpgrade(ctx, p.ID); err != nil {
			s.Log.Error("restore plan", "project", p.ID, "err", err)
		}
	}
	return code, err
}

var rePageView = regexp.MustCompile(`(?m)^\s*-\s*id:\s*["']?(ga4\.page_view|meta\.PageView|tiktok\.Pageview)\b`)

// missesPageViews recognises plans of older versions: they list page views, and no step expects one.
func missesPageViews(p *store.Project) bool {
	m := rePageView.FindStringSubmatch(p.Plan)
	return m != nil && strings.Contains(p.Plan, "Written by a TagProof audit") && !strings.Contains(p.Journeys, m[1])
}

// ---------- the changes, line by line ----------

type diffLine struct{ Class, Mark, Text string }

type fileDiff struct {
	Name           string
	Added, Removed int
	Lines          []diffLine
}

const diffContext = 3

// diffFile compares two texts. Unchanged parts away from a change are folded into one line.
func diffFile(name, before, after string) fileDiff {
	split := func(t string) []string {
		return strings.Split(strings.TrimSuffix(strings.ReplaceAll(t, "\r\n", "\n"), "\n"), "\n")
	}
	a, b := split(before), split(after)
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	ma, mb := a[head:len(a)-tail], b[head:len(b)-tail]
	all := make([]diffLine, 0, len(b)+len(ma))
	same := func(ls []string) {
		for _, l := range ls {
			all = append(all, diffLine{"", " ", l})
		}
	}
	d := fileDiff{Name: name}
	del := func(l string) { all = append(all, diffLine{"del", "−", l}); d.Removed++ }
	add := func(l string) { all = append(all, diffLine{"add", "+", l}); d.Added++ }
	same(a[:head])
	if len(ma)*len(mb) > 4_000_000 { // too much to line up: the old part, then the new part
		for _, l := range ma {
			del(l)
		}
		for _, l := range mb {
			add(l)
		}
	} else {
		w := len(mb) + 1
		n := make([]int32, (len(ma)+1)*w) // longest common part from line i of ma and line j of mb on
		for i := len(ma) - 1; i >= 0; i-- {
			for j := len(mb) - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					n[i*w+j] = n[(i+1)*w+j+1] + 1
				} else {
					n[i*w+j] = max(n[(i+1)*w+j], n[i*w+j+1])
				}
			}
		}
		for i, j := 0, 0; i < len(ma) || j < len(mb); {
			switch {
			case i < len(ma) && j < len(mb) && ma[i] == mb[j]:
				same(ma[i : i+1])
				i, j = i+1, j+1
			case j >= len(mb) || (i < len(ma) && n[(i+1)*w+j] >= n[i*w+j+1]):
				del(ma[i])
				i++
			default:
				add(mb[j])
				j++
			}
		}
	}
	same(a[len(a)-tail:])
	d.Lines = fold(all)
	return d
}

func fold(all []diffLine) (out []diffLine) {
	near := make([]bool, len(all))
	for i, l := range all {
		if l.Class == "" {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(all)-1, i+diffContext); k++ {
			near[k] = true
		}
	}
	for i := 0; i < len(all); {
		if near[i] {
			out = append(out, all[i])
			i++
			continue
		}
		from := i
		for i < len(all) && !near[i] {
			i++
		}
		n := i - from
		word := "lines"
		if n == 1 {
			word = "line"
		}
		out = append(out, diffLine{"fold", "", fmt.Sprintf("%d unchanged %s", n, word)})
	}
	return out
}

func diffFiles(p *store.Project, journeys, plan string) []fileDiff {
	return []fileDiff{diffFile("journeys.yaml", p.Journeys, journeys), diffFile("tracking-plan.yaml", p.Plan, plan)}
}

// ---------- UI ----------

func (s *Server) uiUpgrade(w http.ResponseWriter, r *http.Request) {
	if p := s.projectFor(w, r); p != nil {
		s.upgradePage(w, r, 200, p, nil)
	}
}

func (s *Server) upgradePage(w http.ResponseWriter, r *http.Request, code int, p *store.Project, actErr error) {
	u := s.upgradeOf(r.Context(), p)
	d := s.page(r, "Plan upgrade · "+p.Name, "projects")
	d["Project"], d["Upgrade"], d["Error"], d["OldPlan"] = p, u, actErr, missesPageViews(p)
	if u.Status == upgradeReady {
		d["Diffs"], d["Reviewed"] = diffFiles(p, u.Journeys, u.Plan), u.Reviewed
	}
	if u.Status == upgradeChecking {
		d["Refresh"], d["Audit"] = 5, u.Audit
		if u.Audit.Status == store.AuditQueued {
			d["Ahead"], d["WaitMinutes"] = s.queueTime(r.Context(), u.Audit)
		}
	}
	s.renderCode(w, code, "upgrade", d)
}

// projectPost checks a form post about one project.
func (s *Server) projectPost(w http.ResponseWriter, r *http.Request) *store.Project {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil
	}
	return s.projectFor(w, r)
}

func (s *Server) uiFail(what string, p *store.Project, code int, err error) error {
	if code != 500 {
		return err
	}
	s.Log.Error(what, "project", p.ID, "err", err)
	return errors.New("That did not work, and nothing was changed. Details are in the server log.")
}

func (s *Server) uiStartUpgrade(w http.ResponseWriter, r *http.Request) {
	p := s.projectPost(w, r)
	if p == nil {
		return
	}
	if _, _, code, err := s.startUpgrade(r.Context(), p); err != nil {
		s.upgradePage(w, r, code, p, s.uiFail("start plan upgrade", p, code, err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d/upgrade", p.ID), http.StatusSeeOther)
}

func (s *Server) uiApplyUpgrade(w http.ResponseWriter, r *http.Request) {
	p := s.projectPost(w, r)
	if p == nil {
		return
	}
	if code, err := s.applyUpgrade(r.Context(), p, r.PostFormValue("reviewed")); err != nil {
		if fresh, e := s.Store.GetProject(r.Context(), p.ID); e == nil {
			p = fresh
		}
		s.upgradePage(w, r, code, p, s.uiFail("plan upgrade", p, code, err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=upgraded", p.ID), http.StatusSeeOther)
}

func (s *Server) uiDropUpgrade(w http.ResponseWriter, r *http.Request) {
	p := s.projectPost(w, r)
	if p == nil {
		return
	}
	if err := s.Store.DropUpgrade(r.Context(), p.ID); err != nil {
		s.Log.Error("drop plan upgrade", "project", p.ID, "err", err)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=upgrade-dropped", p.ID), http.StatusSeeOther)
}

func (s *Server) versionFor(r *http.Request, p *store.Project) (*store.PlanVersion, error) {
	id, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil {
		return nil, store.ErrNotFound
	}
	return s.Store.PlanVersion(r.Context(), p.ID, id)
}

func (s *Server) uiPlanVersion(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	v, err := s.versionFor(r, p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.versionPage(w, r, 200, p, v, nil)
}

func (s *Server) versionPage(w http.ResponseWriter, r *http.Request, code int, p *store.Project, v *store.PlanVersion, actErr error) {
	d := s.page(r, fmt.Sprintf("Version %d · %s", v.Version, p.Name), "projects")
	then := v.At(p)
	d["Project"], d["Earlier"], d["Error"], d["Then"], d["Tab"] = p, v, actErr, then, "baseline"
	d["Same"] = p.SameChecks(then)
	d["Diffs"], d["Reviewed"] = diffFiles(p, v.Journeys, v.Plan), restoreDigest(p, v)
	d["ServerSwitch"] = v.Complete && v.ServerEvents != (p.IngestToken != "")
	was, why := s.explained(r.Context(), then)
	d["B"], d["Why"] = was, why
	if now, _ := s.explained(r.Context(), p); now != nil && was != nil {
		d["Changes"], d["Compared"] = baselineChanges(now, was), true
	}
	s.renderCode(w, code, "upgrade", d)
}

func (s *Server) uiRestorePlan(w http.ResponseWriter, r *http.Request) {
	p := s.projectPost(w, r)
	if p == nil {
		return
	}
	v, err := s.versionFor(r, p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if code, err := s.restorePlan(r.Context(), p, v, r.PostFormValue("reviewed")); err != nil {
		if fresh, e := s.Store.GetProject(r.Context(), p.ID); e == nil {
			p = fresh
		}
		s.versionPage(w, r, code, p, v, s.uiFail("restore plan", p, code, err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d?done=restored", p.ID), http.StatusSeeOther)
}

// ---------- API ----------

func (s *Server) apiProject(w http.ResponseWriter, r *http.Request) *store.Project {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return nil
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return nil
	}
	return p
}

func (s *Server) apiFail(w http.ResponseWriter, code int, err error) {
	if code == 500 {
		s.fail(w, err)
		return
	}
	writeErr(w, code, err.Error())
}

func (s *Server) apiUpgrade(w http.ResponseWriter, r *http.Request) {
	if p := s.apiProject(w, r); p != nil {
		writeJSON(w, 200, s.upgradeOf(r.Context(), p))
	}
}

func (s *Server) apiStartUpgrade(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	_, created, code, err := s.startUpgrade(r.Context(), p)
	if err != nil {
		s.apiFail(w, code, err)
		return
	}
	if !created {
		code = 200
	}
	writeJSON(w, code, s.upgradeOf(r.Context(), p))
}

func (s *Server) apiDropUpgrade(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	if err := s.Store.DropUpgrade(r.Context(), p.ID); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) apiApplyUpgrade(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reviewed string `json:"reviewed"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	if code, err := s.applyUpgrade(r.Context(), p, in.Reviewed); err != nil {
		s.apiFail(w, code, err)
		return
	}
	writeJSON(w, 200, s.view(r.Context(), *p, true))
}

type versionView struct {
	store.PlanVersion
	Reviewed string `json:"reviewed"`
}

func (s *Server) apiPlanVersions(w http.ResponseWriter, r *http.Request) {
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	vs, err := s.Store.PlanVersions(r.Context(), p.ID, 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]versionView, len(vs))
	for i, v := range vs {
		out[i] = versionView{v, restoreDigest(p, &v)}
	}
	writeJSON(w, 200, out)
}

func (s *Server) apiRestorePlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reviewed string `json:"reviewed"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p := s.apiProject(w, r)
	if p == nil {
		return
	}
	v, err := s.versionFor(r, p)
	if err != nil {
		s.fail(w, err)
		return
	}
	if code, err := s.restorePlan(r.Context(), p, v, in.Reviewed); err != nil {
		s.apiFail(w, code, err)
		return
	}
	writeJSON(w, 200, s.view(r.Context(), *p, true))
}
