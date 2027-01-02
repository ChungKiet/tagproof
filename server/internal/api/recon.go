package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"tagproof/server/internal/reconrun"
	"tagproof/server/internal/reconsvc"
	"tagproof/server/internal/store"
)

// Reconciliation in the service: data sources per project (uploaded files or URLs fetched at each
// run), a schedule, runs with their report, and the problems found in real data.

const maxReconUpload = 200 << 20

var reSourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,19}$`)

// slotOf parses "orders", "daily" or "tracked-<name>".
func slotOf(slot string) (store.ReconSource, error) {
	switch {
	case slot == "orders" || slot == "daily":
		return store.ReconSource{Role: slot}, nil
	case strings.HasPrefix(slot, "tracked-") && reSourceName.MatchString(strings.TrimPrefix(slot, "tracked-")):
		return store.ReconSource{Role: "tracked", Name: strings.TrimPrefix(slot, "tracked-")}, nil
	}
	return store.ReconSource{}, errors.New("slot must be orders, daily or tracked-<tool> (lowercase letters, digits, - and _)")
}

func uploadExt(name string) (string, error) {
	switch e := strings.ToLower(filepath.Ext(name)); e {
	case ".csv", ".jsonl", ".json", ".ndjson":
		return e, nil
	case "":
		return ".csv", nil
	}
	return "", errors.New("upload a .csv file, or a .jsonl / .json GA4 BigQuery export")
}

// saveUpload stores an uploaded source file and records it in cfg.
func (s *Server) saveUpload(cfg *store.ReconConfig, p *store.Project, src store.ReconSource, filename string, body io.Reader) error {
	put, err := s.receive(p, sourceIn(cfg, src), filename, body)
	if err != nil {
		return err
	}
	return put(cfg)
}

// sourceIn is the source without its file, but with how its files are read.
func sourceIn(cfg *store.ReconConfig, src store.ReconSource) store.ReconSource {
	for _, x := range cfg.Sources {
		if reconsvc.Slot(x) == reconsvc.Slot(src) {
			return x.Read()
		}
	}
	return src
}

// receive takes in an uploaded file, which can last, and checks it: a file nobody can read is refused here and not
// at the next run. put moves what is kept of it to its place and records it in the sources.
func (s *Server) receive(p *store.Project, src store.ReconSource, filename string, body io.Reader) (put func(cfg *store.ReconConfig) error, err error) {
	raw, err := s.takeIn(p.ID, src, filename, body, ".upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(raw)
	return s.keep(p, src, raw)
}

// takeIn writes an upload to the folder of the project, under a hidden name.
func (s *Server) takeIn(projectID int64, src store.ReconSource, filename string, body io.Reader, pattern string) (string, error) {
	ext, err := uploadExt(filename)
	if err != nil {
		return "", err
	}
	if src.Role != "tracked" && ext != ".csv" {
		return "", fmt.Errorf("%s must be a CSV file", reconsvc.Label(src))
	}
	dir := reconsvc.UploadDir(s.DataDir, projectID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, pattern+ext)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(tmp, io.LimitReader(body, maxReconUpload+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxReconUpload {
		err = fmt.Errorf("the file is larger than %d MB", maxReconUpload>>20)
	}
	if err == nil && n == 0 {
		err = errors.New("the file is empty")
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// keep writes the part of the file raw that is stored next to it.
func (s *Server) keep(p *store.Project, src store.ReconSource, raw string) (put func(cfg *store.ReconConfig) error, err error) {
	dir, ext := filepath.Dir(raw), filepath.Ext(raw)
	tmp, err := os.CreateTemp(dir, ".upload-*"+ext)
	if err != nil {
		return nil, err
	}
	tmp.Close()
	if _, err := reconsvc.Keep(raw, tmp.Name(), &src, p); err != nil {
		os.Remove(tmp.Name())
		return nil, err
	}
	return func(cfg *store.ReconConfig) error {
		name := reconsvc.Slot(src) + ext
		if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
			os.Remove(tmp.Name())
			return err
		}
		now := time.Now().UTC()
		src.File, src.URL, src.Uploaded = name, "", &now
		setSource(cfg, src) // saveRecon removes the file it replaces, if that had another ending
		return nil
	}, nil
}

// saveRecon stores the sources, then removes uploaded files that none of them uses any more.
func (s *Server) saveRecon(ctx context.Context, cfg *store.ReconConfig) error {
	if err := s.Store.SaveReconConfig(ctx, cfg); err != nil {
		return err
	}
	dir := reconsvc.UploadDir(s.DataDir, cfg.ProjectID)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		// ".upload-…" is a file that arrives right now.
		if strings.HasPrefix(e.Name(), ".") || slices.ContainsFunc(cfg.Sources, func(x store.ReconSource) bool { return x.File == e.Name() }) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			s.Log.Warn("order file not removed", "project", cfg.ProjectID, "file", e.Name(), "err", err)
		}
	}
	return nil
}

func setSource(cfg *store.ReconConfig, src store.ReconSource) {
	for i, x := range cfg.Sources {
		if reconsvc.Slot(x) == reconsvc.Slot(src) {
			cfg.Sources[i] = src
			return
		}
	}
	cfg.Sources = append(cfg.Sources, src)
	// orders first, then tools, then daily counts: the order the page shows them in
	rank := map[string]int{"orders": 0, "tracked": 1, "daily": 2}
	slices.SortStableFunc(cfg.Sources, func(a, b store.ReconSource) int { return rank[a.Role] - rank[b.Role] })
}

func removeSource(cfg *store.ReconConfig, slot string) {
	cfg.Sources = slices.DeleteFunc(cfg.Sources, func(x store.ReconSource) bool { return reconsvc.Slot(x) == slot })
}

func (s *Server) reconConfig(ctx context.Context, projectID int64) (*store.ReconConfig, error) {
	cfg, err := s.Store.GetReconConfig(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return &store.ReconConfig{ProjectID: projectID, Exclude: reconrun.DefaultExclude, Ratios: reconrun.DefaultRatios, WindowDays: 63}, nil
	}
	return cfg, err
}

func checkSourceURL(raw string) error {
	if raw == "" {
		return nil
	}
	if err := checkHTTPURL("source URL", raw); err != nil {
		return err
	}
	return nil
}

func (s *Server) setReconSchedule(cfg *store.ReconConfig, p *store.Project, spec string) error {
	next, err := nextRun(strings.TrimSpace(spec), p.Timezone, time.Now())
	if err != nil {
		return err
	}
	cfg.Schedule, cfg.NextRunAt = strings.TrimSpace(spec), next
	return nil
}

// ---------- JSON API ----------

type reconConfigInput struct {
	Sources []struct {
		Role string `json:"role"`
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"sources"`
	Exclude    *string `json:"exclude_statuses"`
	Ratios     *string `json:"ratios"`
	WindowDays *int    `json:"window_days"`
	Schedule   *string `json:"schedule"`
}

type reconView struct {
	Config *store.ReconConfig `json:"config"`
	Latest *store.ReconRun    `json:"latest,omitempty"`
	// Connections says how far each connected source has come.
	Connections []connView `json:"connections,omitempty"`
}

func (s *Server) apiRecon(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	if _, err := s.Store.GetProject(r.Context(), id); err != nil {
		writeErr(w, 404, "not found")
		return
	}
	cfg, err := s.reconConfig(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := reconView{Config: cfg}
	if v.Connections, err = s.connViews(r.Context(), cfg); err != nil {
		s.fail(w, err)
		return
	}
	if runs, err := s.Store.ListReconRuns(r.Context(), id, 1); err == nil && len(runs) > 0 {
		v.Latest = &runs[0]
	}
	writeJSON(w, 200, v)
}

// apiSaveRecon replaces the source list (URL sources; uploaded files keep their file when listed
// without a URL) and the options that are given.
func (s *Server) apiSaveRecon(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	var in reconConfigInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.sources.Lock()
	defer s.sources.Unlock()
	cfg, err := s.reconConfig(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if in.Sources != nil {
		old := cfg.Sources
		cfg.Sources = nil
		for _, x := range in.Sources {
			slot := x.Role
			if x.Role == "tracked" {
				slot = "tracked-" + x.Name
			}
			src, err := slotOf(slot)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			if err := checkSourceURL(x.URL); err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			for _, o := range old {
				if reconsvc.Slot(o) == slot {
					src = o.Read()
				}
			}
			src.URL = x.URL
			if src.URL == "" {
				i := slices.IndexFunc(old, func(o store.ReconSource) bool { return reconsvc.Slot(o) == slot && (o.File != "" || o.Live) })
				if i < 0 {
					writeErr(w, 400, fmt.Sprintf("%s: give a url, or upload the file first (PUT /api/projects/%d/recon/files/%s)", reconsvc.Label(src), id, slot))
					return
				}
				src = old[i]
			}
			setSource(cfg, src)
		}
	}
	if in.Exclude != nil {
		cfg.Exclude = *in.Exclude
	}
	if in.Ratios != nil {
		cfg.Ratios = *in.Ratios
	}
	if in.WindowDays != nil {
		if *in.WindowDays < 0 || *in.WindowDays > 3660 {
			writeErr(w, 400, "window_days must be between 0 (all data) and 3660")
			return
		}
		cfg.WindowDays = *in.WindowDays
	}
	if in.Schedule != nil {
		if err := s.setReconSchedule(cfg, p, *in.Schedule); err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}
	if err := s.saveRecon(r.Context(), cfg); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, reconView{Config: cfg})
}

// apiUploadRecon stores a source file: the raw request body. Pipelines push a fresh export here
// before (or instead of) a scheduled run: PUT /api/projects/{id}/recon/files/orders?run=1
func (s *Server) apiUploadRecon(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	p, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	src, err := slotOf(r.PathValue("slot"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	filename := r.URL.Query().Get("filename")
	if filename == "" {
		filename = map[bool]string{true: "export.jsonl", false: "export.csv"}[strings.Contains(r.Header.Get("Content-Type"), "ndjson") || strings.Contains(r.Header.Get("Content-Type"), "jsonl")]
	}
	cfg, err := s.reconConfig(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	put, err := s.receive(p, sourceIn(cfg, src), filename, r.Body)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.sources.Lock()
	defer s.sources.Unlock()
	cfg, err = s.reconConfig(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := put(cfg); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.saveRecon(r.Context(), cfg); err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"config": cfg}
	if r.URL.Query().Get("run") == "1" {
		run, _, err := s.Store.EnqueueRecon(r.Context(), id, "upload")
		if err != nil {
			s.fail(w, err)
			return
		}
		out["run"] = run
	}
	writeJSON(w, 200, out)
}

func (s *Server) apiStartRecon(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	if _, err := s.Store.GetProject(r.Context(), id); err != nil {
		writeErr(w, 404, "not found")
		return
	}
	run, created, err := s.Store.EnqueueRecon(r.Context(), id, "api")
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"run": run, "already_queued": !created})
}

func (s *Server) apiListRecon(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.Store.ListReconRuns(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if runs == nil {
		runs = []store.ReconRun{}
	}
	writeJSON(w, 200, runs)
}

func (s *Server) apiReconRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	run, err := s.Store.GetReconRun(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	issues, err := s.Store.ReconIssues(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if issues == nil {
		issues = []store.ReconIssue{}
	}
	writeJSON(w, 200, map[string]any{"run": run, "issues": issues})
}

func (s *Server) reconFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	run, err := s.Store.GetReconRun(r.Context(), id)
	if err != nil || run.ReportDir == "" {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("file")
	if name != "report.html" && name != "report.json" { // inputs/ may hold personal data: not served
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; font-src data:; script-src 'unsafe-inline'")
	http.ServeFileFS(w, r, os.DirFS(run.ReportDir), name)
}

// ---------- UI ----------

type reconSourceRow struct {
	Slot, Role, Name, Label string
	URL                     string // redacted, for display
	HasURL                  bool
	Live                    bool
	File                    string
	Uploaded                *time.Time
}

type reconIssueRow struct {
	store.ReconIssue
	New bool
}

type reconDestRow struct {
	store.ReconDest
	Pct, Lo, Hi string
	Width       int
	Class       string
}

func reconDestRows(ds []store.ReconDest) []reconDestRow {
	var out []reconDestRow
	for _, x := range ds {
		row := reconDestRow{ReconDest: x, Pct: fmt.Sprintf("%.1f", x.Received*100), Lo: fmt.Sprintf("%.1f", x.Low*100), Hi: fmt.Sprintf("%.1f", x.High*100), Width: int(x.Received*100 + 0.5)}
		switch {
		case x.Locked != "":
			row.Class = "bad"
		case x.NothingShared:
			row.Class = "warn"
		case x.Received >= 0.95:
			row.Class = "ok"
		case x.Received >= 0.85:
			row.Class = "warn"
		default:
			row.Class = "bad"
		}
		out = append(out, row)
	}
	return out
}

func (s *Server) uiRecon(w http.ResponseWriter, r *http.Request) {
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	s.renderRecon(w, r, p, 200, "")
}

func (s *Server) renderRecon(w http.ResponseWriter, r *http.Request, p *store.Project, status int, formErr string) {
	ctx := r.Context()
	cfg, err := s.reconConfig(ctx, p.ID)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	runs, _ := s.Store.ListReconRuns(ctx, p.ID, 30)
	d := s.page(r, "Reconciliation · "+p.Name, "projects")
	d["Project"], d["Config"], d["Runs"], d["Error"] = p, cfg, runs, formErr
	var rows []reconSourceRow
	tracked := 0
	for _, x := range cfg.Sources {
		row := reconSourceRow{Slot: reconsvc.Slot(x), Role: x.Role, Name: x.Name, Label: reconsvc.Label(x), File: x.File, Uploaded: x.Uploaded, HasURL: x.URL != "", Live: x.Live}
		if x.URL != "" {
			row.URL = reconsvc.Redact(x.URL)
		}
		if x.Role == "tracked" {
			tracked++
		}
		rows = append(rows, row)
	}
	find := func(role string) *reconSourceRow {
		for i := range rows {
			if rows[i].Role == role {
				return &rows[i]
			}
		}
		return nil
	}
	d["Orders"], d["Daily"] = find("orders"), find("daily")
	var tr []reconSourceRow
	for _, x := range rows {
		if x.Role == "tracked" {
			tr = append(tr, x)
		}
	}
	// Empty rows to add tools: ga4 and meta suggested first.
	for _, n := range []string{"ga4", "meta", "", ""} {
		if len(tr) >= 4 {
			break
		}
		if n != "" && slices.ContainsFunc(tr, func(x reconSourceRow) bool { return x.Name == n }) {
			continue
		}
		tr = append(tr, reconSourceRow{Role: "tracked", Name: n})
	}
	d["Tracked"] = tr
	d["Ready"] = find("daily") != nil || (find("orders") != nil && tracked > 0)
	if d["Conns"], err = s.connRows(ctx, cfg); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	d["Readiness"] = checkPeriod(d["Conns"].([]connRow), r.URL.Query(), time.Now())
	d["CanConnect"] = s.Vault != nil && s.Dial != nil
	d["SourcesGuide"] = connectionGuide(rows, d["Conns"].([]connRow), s.Shops != nil, s.GoogleApp != nil)
	for _, c := range d["Conns"].([]connRow) {
		if c.State == "loading" {
			d["SoftRefresh"] = 10
		}
		if c.Days == 0 && c.State != "unused" {
			d["Awaited"] = c.Who // nothing to compare before its first load
		}
	}
	d["When"], d["ZoneName"] = scheduleOf(r, cfg.Schedule), zoneName(p.Timezone)

	for i := range runs {
		if runs[i].Status == store.ReconQueued || runs[i].Status == store.ReconRunning {
			d["Busy"], d["Refresh"] = &runs[i], 3
			break
		}
	}
	for i := range runs {
		if runs[i].Status != store.ReconDone {
			continue
		}
		last := runs[i]
		d["Last"] = &last
		issues, _ := s.Store.ReconIssues(ctx, last.ID)
		seen := map[string]bool{}
		hadPrev := false
		if pr, err := s.Store.PreviousReconDone(ctx, p.ID, last.ID); err == nil {
			hadPrev = true
			prev, _ := s.Store.ReconIssues(ctx, pr.ID)
			for _, x := range prev {
				seen[x.Fingerprint] = true
			}
			d["Prev"] = pr
		}
		var findings, incidents []reconIssueRow
		for _, x := range issues {
			row := reconIssueRow{ReconIssue: x, New: hadPrev && !seen[x.Fingerprint]}
			if x.Kind == "incident" {
				incidents = append(incidents, row)
			} else {
				findings = append(findings, row)
			}
		}
		slices.SortStableFunc(findings, func(a, b reconIssueRow) int { return reconSevRank(a.Severity) - reconSevRank(b.Severity) })
		slices.Reverse(incidents) // newest first
		d["Findings"], d["Incidents"] = findings, incidents
		dests := reconDestRows(last.Summary.Destinations)
		d["Dests"] = dests
		break
	}
	d["Tab"] = "recon"
	s.renderCode(w, status, "recon", d)
}

func reconSevRank(s string) int {
	return map[string]int{"critical": 0, "serious": 1, "warning": 2}[s]
}

func (s *Server) uiSaveRecon(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4*maxReconUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		s.renderRecon(w, r, p, 400, "the upload is too large or broken (max 200 MB per file)")
		return
	}
	defer r.MultipartForm.RemoveAll()
	s.sources.Lock()
	defer s.sources.Unlock()
	cfg, err := s.reconConfig(r.Context(), p.ID)
	if err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	fail := func(msg string) { s.renderRecon(w, r, p, 422, msg) }

	// One source per slot: a new file replaces, a URL replaces, "remove" deletes, nothing keeps it.
	apply := func(src store.ReconSource, prefix string) bool {
		slot := reconsvc.Slot(src)
		if r.PostFormValue(prefix+"_remove") != "" {
			removeSource(cfg, slot)
			return true
		}
		if f, h, err := r.FormFile(prefix + "_file"); err == nil {
			defer f.Close()
			if err := s.saveUpload(cfg, p, src, h.Filename, f); err != nil {
				fail(reconsvc.Label(src) + ": " + err.Error())
				return false
			}
			return true
		} else if !errors.Is(err, http.ErrMissingFile) {
			fail(reconsvc.Label(src) + ": " + err.Error())
			return false
		}
		if u := strings.TrimSpace(r.PostFormValue(prefix + "_url")); u != "" {
			if err := checkSourceURL(u); err != nil {
				fail(reconsvc.Label(src) + ": " + err.Error())
				return false
			}
			src = sourceIn(cfg, src)
			src.URL = u
			setSource(cfg, src)
		}
		return true
	}
	if !apply(store.ReconSource{Role: "orders"}, "orders") || !apply(store.ReconSource{Role: "daily"}, "daily") {
		return
	}
	names := map[string]bool{}
	for i := range 4 {
		prefix := fmt.Sprintf("tracked%d", i)
		name := strings.ToLower(strings.TrimSpace(r.PostFormValue(prefix + "_name")))
		old := r.PostFormValue(prefix + "_old")
		if name == "" {
			if old != "" && hasInput(r, prefix) {
				fail("give the tool a name (ga4, meta, tiktok, ...)")
				return
			}
			continue
		}
		if !reSourceName.MatchString(name) {
			fail(fmt.Sprintf("tool name %q: lowercase letters, digits, - and _ only", name))
			return
		}
		if names[name] {
			fail(fmt.Sprintf("tool %q is listed twice", name))
			return
		}
		names[name] = true
		// A renamed row moves its source to the new name.
		if old != "" && old != name {
			i := slices.IndexFunc(cfg.Sources, func(x store.ReconSource) bool { return x.Role == "tracked" && x.Name == old })
			if i >= 0 {
				moved := cfg.Sources[i]
				if moved.Live {
					fail(fmt.Sprintf("%s is loaded through its connection and keeps its name", old))
					return
				}
				removeSource(cfg, "tracked-"+old)
				if moved.File != "" {
					dir := reconsvc.UploadDir(s.DataDir, p.ID)
					newFile := "tracked-" + name + filepath.Ext(moved.File)
					if err := os.Rename(filepath.Join(dir, moved.File), filepath.Join(dir, newFile)); err == nil {
						moved.File = newFile
					}
				}
				moved.Name = name
				setSource(cfg, moved)
			}
		}
		if !apply(store.ReconSource{Role: "tracked", Name: name}, prefix) {
			return
		}
	}
	cfg.Exclude = strings.TrimSpace(r.PostFormValue("exclude"))
	cfg.Ratios = strings.TrimSpace(r.PostFormValue("ratios"))
	if n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("window_days"))); err == nil && n >= 0 && n <= 3660 {
		cfg.WindowDays = n
	} else {
		fail("window: a number of days, 0 for all data")
		return
	}
	spec, err := readSchedule(r)
	if err == nil {
		err = s.setReconSchedule(cfg, p, spec)
	}
	if err != nil {
		fail(err.Error())
		return
	}
	if err := s.saveRecon(r.Context(), cfg); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	if r.PostFormValue("and_run") != "" {
		if _, _, err := s.Store.EnqueueRecon(r.Context(), p.ID, "manual"); err != nil {
			http.Error(w, "internal error", 500)
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d/recon?done=recon-saved", p.ID), http.StatusSeeOther)
}

func hasInput(r *http.Request, prefix string) bool {
	if strings.TrimSpace(r.PostFormValue(prefix+"_url")) != "" {
		return true
	}
	if r.MultipartForm != nil {
		if fs := r.MultipartForm.File[prefix+"_file"]; len(fs) > 0 && fs[0].Size > 0 {
			return true
		}
	}
	return false
}

func (s *Server) uiStartRecon(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p := s.projectFor(w, r)
	if p == nil {
		return
	}
	if _, _, err := s.Store.EnqueueRecon(r.Context(), p.ID, "manual"); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/projects/%d/recon?done=recon-queued", p.ID), http.StatusSeeOther)
}
