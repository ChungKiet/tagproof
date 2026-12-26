// Package reconsvc runs reconciliations inside the service: per project, on a schedule or on demand,
// from uploaded files or URLs. Each run keeps the HTML/JSON report, a summary, and its findings and
// unusual periods with fingerprints, so runs can be compared and only new problems raise an alert.
package reconsvc

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/pull"
	"tagproof/server/internal/recon"
	"tagproof/server/internal/reconreport"
	"tagproof/server/internal/reconrun"
	"tagproof/server/internal/store"
)

type Runner struct {
	Store     *store.Store
	DataDir   string
	PublicURL string
	Fetcher   *Fetcher
	Log       *slog.Logger
	Poll      time.Duration
}

// UploadDir is where a project's uploaded source files live.
func UploadDir(dataDir string, projectID int64) string {
	return filepath.Join(dataDir, "recon", fmt.Sprint(projectID), "files")
}

// RunDir is where a run's report lives, and its downloaded inputs while it runs.
func RunDir(dataDir string, runID int64) string {
	return filepath.Join(dataDir, "recon", "runs", fmt.Sprint(runID))
}

// RecentDays: an unusual period alerts only if it reaches into the last days of the data, so the
// first run on months of history does not send every old incident.
const RecentDays = 3

func (r *Runner) RunNext(ctx context.Context) (bool, error) {
	run, err := r.Store.ClaimRecon(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	runID, logErr := r.Store.BeginRun(ctx, store.RunRecon, run.ID, run.ProjectID, run.QueuedAt)
	if logErr != nil {
		r.Log.Warn("run not noted", "recon_run", run.ID, "err", logErr)
	}
	end := store.EndInternal
	err = r.process(ctx, run, &end)
	if ctx.Err() != nil {
		return true, err // the next start notes that the server stopped
	}
	if err != nil {
		end = store.EndInternal
		if now, e := r.Store.GetReconRun(ctx, run.ID); e == nil && now.Status == store.ReconRunning {
			err = errors.Join(err, r.Store.FailRecon(ctx, run.ID, "the result could not be stored", ""))
		}
	}
	return true, errors.Join(err, r.Store.EndRun(ctx, runID, end, 0, 0))
}

func (r *Runner) Loop(ctx context.Context) {
	poll := r.Poll
	if poll == 0 {
		poll = 3 * time.Second
	}
	for ctx.Err() == nil {
		if err := r.TellAll(ctx); err != nil && ctx.Err() == nil {
			r.Log.Error("alerts not queued", "err", err)
		}
		worked, err := r.RunNext(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("recon runner", "err", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
}

func (r *Runner) process(ctx context.Context, run *store.ReconRun, end *string) error {
	p, err := r.Store.GetProject(ctx, run.ProjectID)
	if err != nil {
		return r.Store.FailRecon(ctx, run.ID, "project not found", "")
	}
	log := r.Log.With("recon_run", run.ID, "project", p.Name)
	dir := RunDir(r.DataDir, run.ID)
	fail := func(msg string) error {
		*end = store.EndConfig
		log.Warn("recon run failed", "err", msg)
		if err := r.Store.FailRecon(ctx, run.ID, msg, dir); err != nil {
			return err
		}
		r.tellNow(ctx, run.ID)
		return nil
	}
	cfg, err := r.Store.GetReconConfig(ctx, p.ID)
	if errors.Is(err, store.ErrNotFound) {
		return fail("no data sources configured")
	} else if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Join(dir, "inputs")) // downloaded orders are needed for this run only
	in, late, err := r.inputs(ctx, p, cfg, dir)
	if err != nil {
		return fail(err.Error())
	}
	rep, err := reconrun.Build(in)
	if err != nil {
		return fail(err.Error())
	}
	if rep.Recon != nil {
		rep.Recon.Findings = append(late, rep.Recon.Findings...)
	}
	before, done := r.follow(ctx, p.ID, run.ID, dir, rep.Recon)
	if err := reconrun.Write(rep, dir); err != nil {
		return fail(err.Error())
	}
	sum, issues := Digest(rep)
	orders := 0
	if rep.Recon != nil {
		orders = rep.Recon.Orders
	}
	if err := r.Store.CompleteRecon(ctx, run.ID, orders, sum, issues, dir); err != nil {
		return err
	}
	if done && before != "" {
		os.Remove(filepath.Join(before, snapshotFile)) // only the last comparison is followed
	}
	*end = store.EndDone
	log.Info("recon run done", "orders", orders, "findings", sum.Findings, "incidents", sum.Incidents)

	r.tellNow(ctx, run.ID)
	return nil
}

const snapshotFile = "orders.json.gz"

// follow adds to a result what became of the orders of the comparison before it, and keeps how they stand now. Neither
// is worth failing for: the comparison stands without it.
func (r *Runner) follow(ctx context.Context, projectID, runID int64, dir string, res *recon.Result) (before string, done bool) {
	if res == nil {
		return "", false
	}
	salt := fmt.Sprintf("project %d", projectID)
	runs, _ := r.Store.ListReconRuns(ctx, projectID, 100)
	for _, prev := range runs { // newest first; one without ids has nothing to follow, and the one before it still has
		if prev.ID >= runID || prev.Status != store.ReconDone || prev.ReportDir == "" || prev.FinishedAt == nil {
			continue
		}
		was, err := readSnapshot(filepath.Join(prev.ReportDir, snapshotFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			r.Log.Warn("the comparison before cannot be followed", "recon_run", prev.ID, "err", err)
			break
		}
		before = prev.ReportDir
		res.Follow(prev.ID, *prev.FinishedAt, was, salt, recon.DefaultOptions().MaxItems)
		break
	}
	snap := res.Snapshot(salt)
	if len(snap) == 0 {
		return "", false // the one before stays the one to follow
	}
	if err := writeSnapshot(filepath.Join(dir, snapshotFile), snap); err != nil {
		r.Log.Warn("how the orders stand was not stored", "recon_run", runID, "err", err)
		return "", false
	}
	return before, true
}

func readSnapshot(file string) (snap recon.Snapshot, err error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return snap, json.NewDecoder(z).Decode(&snap)
}

func writeSnapshot(file string, snap recon.Snapshot) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	err = errors.Join(json.NewEncoder(z).Encode(snap), z.Close(), f.Close())
	if err != nil {
		os.Remove(file)
	}
	return err
}

func (r *Runner) tellNow(ctx context.Context, id int64) {
	if err := r.tell(ctx, id); err != nil && ctx.Err() == nil {
		r.Log.Error("alert not queued, trying again later", "recon_run", id, "err", err) // TellAll does
	}
}

// TellAll queues the messages about runs that finished, but were not told: the server stopped right then.
func (r *Runner) TellAll(ctx context.Context) error {
	ids, err := r.Store.Untold(ctx, store.FromRecon)
	for _, id := range ids {
		err = errors.Join(err, r.tell(ctx, id))
	}
	return err
}

// tell queues the message about a finished run, if it is worth one, from what is stored.
func (r *Runner) tell(ctx context.Context, id int64) error {
	run, err := r.Store.GetReconRun(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := r.Store.GetProject(ctx, run.ProjectID)
	if err != nil {
		return err
	}
	var ev *alert.Event
	if run.Status == store.ReconError {
		ev, err = r.failure(ctx, p, run)
	} else {
		ev, err = r.news(ctx, p, run)
	}
	if err != nil {
		return err
	}
	if ev == nil {
		return r.Store.Tell(ctx, store.FromRecon, run.ID, p.ID, "", nil, nil)
	}
	return r.Store.Tell(ctx, store.FromRecon, run.ID, p.ID, ev.Kind, ev, p.AlertTargets())
}

func (r *Runner) news(ctx context.Context, p *store.Project, run *store.ReconRun) (*alert.Event, error) {
	issues, err := r.Store.ReconIssues(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	var prev []store.ReconIssue
	before, err := r.Store.PreviousReconDone(ctx, p.ID, run.ID)
	hadPrev := err == nil
	if hadPrev {
		prev, err = r.Store.ReconIssues(ctx, before.ID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	return Decide(p.Name, run.ID, r.runURL(p.ID), run.Summary, issues, prev, hadPrev), nil
}

func (r *Runner) runURL(projectID int64) string {
	if r.PublicURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/projects/%d/recon", r.PublicURL, projectID)
}

// failure is told once per streak: not when the run before it failed too.
func (r *Runner) failure(ctx context.Context, p *store.Project, run *store.ReconRun) (*alert.Event, error) {
	runs, err := r.Store.ListReconRuns(ctx, p.ID, 100)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(runs, func(x store.ReconRun) bool { return x.ID < run.ID }); i >= 0 && runs[i].Status == store.ReconError {
		return nil, nil
	}
	return &alert.Event{Kind: "recon_error", Project: p.Name, ReconRunID: run.ID, Status: "error", Message: run.Message, ReportURL: r.runURL(p.ID),
		Text: fmt.Sprintf("⚠️ TagProof could not reconcile *%s* (run #%d): %s", p.Name, run.ID, run.Message)}, nil
}

// live reads what the connection of a source has loaded. A source that is late is a finding of its own: what it lacks is
// not compared, and somebody has to know that.
func (r *Runner) live(ctx context.Context, p *store.Project, s store.ReconSource, in *reconrun.Inputs) (late []recon.Finding, err error) {
	c, err := r.Store.Connection(ctx, p.ID, Slot(s), false)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%s: the connection is gone. Connect again, or upload a file", Label(s))
	}
	if err != nil {
		return nil, err
	}
	if s.Role == "orders" {
		in.Loaded, err = pull.Orders(ctx, r.Store, c)
	} else {
		var got *recon.Purchases
		got, err = pull.Purchases(ctx, r.Store, c)
		in.Tracked = append(in.Tracked, reconrun.Tracked{Name: s.Name, Loaded: got})
	}
	if errors.Is(err, pull.ErrNothing) {
		if c.Message != "" {
			return nil, fmt.Errorf("%s: %w. %s", Label(s), err, c.Message)
		}
		return nil, fmt.Errorf("%s: %w. The first load takes some minutes", Label(s), err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Label(s), err)
	}
	f, err := pull.State(ctx, r.Store, c, time.Now())
	if err != nil {
		return nil, err
	}
	if f.Late != "" {
		who := "Shopify"
		if c.Kind == store.KindGA4 {
			who = "GA4"
		}
		late = append(late, recon.Finding{Severity: "serious", Destination: s.Name, Kind: "source_late",
			Text: fmt.Sprintf("%s was last loaded up to %s. Later orders wait, none of them is counted as missing. %s", who, f.Last, f.Late)})
	}
	return late, nil
}

// inputs downloads URL sources into the run folder, points uploaded ones at their files and reads the connected ones.
func (r *Runner) inputs(ctx context.Context, p *store.Project, cfg *store.ReconConfig, dir string) (_ reconrun.Inputs, late []recon.Finding, _ error) {
	in := reconrun.Inputs{Exclude: cfg.Exclude, Ratios: cfg.Ratios, WindowDays: cfg.WindowDays, Title: "Orders and tracking · " + p.Name}
	inDir := filepath.Join(dir, "inputs")
	if err := os.MkdirAll(inDir, 0o755); err != nil {
		return in, nil, err
	}
	f := r.Fetcher
	if f == nil {
		f = &Fetcher{}
	}
	for i, s := range cfg.Sources {
		if s.Live {
			more, err := r.live(ctx, p, s, &in)
			if err != nil {
				return in, nil, err
			}
			late = append(late, more...)
			continue
		}
		var file string
		made := time.Now()
		switch {
		case s.URL != "":
			file = filepath.Join(inDir, fmt.Sprintf("%d-%s%s", i+1, Slot(s), extOf(s.URL)))
			if err := f.Fetch(ctx, s.URL, file); err != nil {
				return in, nil, fmt.Errorf("%s: %w", Label(s), err)
			}
		case s.File != "":
			file = filepath.Join(UploadDir(r.DataDir, p.ID), s.File)
			if _, err := os.Stat(file); err != nil {
				return in, nil, fmt.Errorf("%s: the uploaded file is missing, upload it again", Label(s))
			}
			if s.Uploaded != nil {
				made = *s.Uploaded
			}
		default:
			return in, nil, fmt.Errorf("%s: no file uploaded and no URL", Label(s))
		}
		switch s.Role {
		case "orders":
			in.Orders, in.Reading = file, reading(p, s)
		case "daily":
			in.Daily = file
		case "tracked":
			in.Tracked = append(in.Tracked, reconrun.Tracked{Name: s.Name, File: file, MadeAt: made, Reading: reading(p, s)})
		}
	}
	return in, late, nil
}

// extOf keeps the file type a URL names (GA4 exports are read by extension), defaulting to CSV.
func extOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ".csv"
	}
	switch e := strings.ToLower(path.Ext(u.Path)); e {
	case ".csv", ".jsonl", ".json", ".ndjson":
		return e
	}
	return ".csv"
}

// Slot is a source's file name stem: orders, daily, tracked-ga4.
func Slot(s store.ReconSource) string { return pull.Slot(s) }

func Label(s store.ReconSource) string {
	switch s.Role {
	case "orders":
		return "orders"
	case "daily":
		return "daily event counts"
	}
	return s.Name + " purchases"
}

// Digest turns a report into the stored summary and fingerprinted issues.
func Digest(rep reconreport.Report) (store.ReconSummary, []store.ReconIssue) {
	var sum store.ReconSummary
	var issues []store.ReconIssue
	if rc := rep.Recon; rc != nil {
		sum.Period = rc.Period
		for _, d := range rc.Destinations {
			unclear := 0
			for _, g := range d.Groups {
				if g.Class == recon.Unclear {
					unclear += g.Count
				}
			}
			sum.Destinations = append(sum.Destinations, store.ReconDest{
				Name: d.Name, NothingShared: d.Orders == 0, Locked: d.Locked, Orders: d.Orders, Missing: d.Missing, MissingValue: d.MissingValue.String(),
				Pending: d.Pending, Unclear: unclear, NotCompared: d.NotCompared, Received: round(d.Match.P), Low: round(d.Match.Lo), High: round(d.Match.Hi),
				Duplicated: d.Duplicated, Mismatched: d.Mismatched,
			})
		}
		for _, f := range rc.Findings {
			issues = append(issues, store.ReconIssue{
				// Kind + destination, never numbers: the same problem keeps its fingerprint while the numbers move.
				Fingerprint: strings.TrimSuffix("finding|"+f.Destination+"|"+f.Kind+"|"+f.Subject, "|"), Kind: "finding", Severity: f.Severity, Text: f.Text,
			})
		}
		sum.Findings = len(rc.Findings)
	}
	if an := rep.Anomaly; an != nil {
		for _, s := range an.Series {
			if n := len(s.Points); n > 0 && s.Points[n-1].Day > sum.LastDay {
				sum.LastDay = s.Points[n-1].Day
			}
		}
		for _, i := range an.Incidents {
			sev := "warning"
			if math.Abs(i.Change) >= 0.3 || i.Days >= 3 {
				sev = "serious"
			}
			when := i.Start
			if i.End != i.Start {
				when += " to " + i.End
			}
			issues = append(issues, store.ReconIssue{
				Fingerprint: "incident|" + i.Series + "|" + i.Direction + "|" + i.Start, Kind: "incident", Severity: sev,
				Text:  fmt.Sprintf("%s: %s of %.0f%% against the usual level, %s.", i.Series, i.Direction, math.Abs(i.Change)*100, when),
				Start: i.Start, End: i.End,
			})
		}
		sum.Incidents = len(an.Incidents)
	}
	return sum, issues
}

func round(p float64) float64 { return math.Round(p*10000) / 10000 }

// Decide returns the alert for a finished run, or nil. It fires on what is new since the previous
// run: unusual periods that reach into the last RecentDays days, and serious or critical findings
// that are new or got worse (findings only once there is a previous run to compare with).
func Decide(project string, runID int64, link string, sum store.ReconSummary, issues, prev []store.ReconIssue, hadPrev bool) *alert.Event {
	seen := map[string]string{} // fingerprint → severity in the previous run
	for _, i := range prev {
		seen[i.Fingerprint] = i.Severity
	}
	rank := map[string]int{"warning": 1, "serious": 2, "critical": 3}
	recentFrom := ""
	if t, err := time.Parse(time.DateOnly, sum.LastDay); err == nil {
		recentFrom = t.AddDate(0, 0, 1-RecentDays).Format(time.DateOnly)
	}
	var fresh []store.ReconIssue
	for _, i := range issues {
		before, known := seen[i.Fingerprint]
		switch i.Kind {
		case "incident":
			if !known && recentFrom != "" && i.End >= recentFrom {
				fresh = append(fresh, i)
			}
		case "finding":
			if hadPrev && rank[i.Severity] >= 2 && (!known || rank[i.Severity] > rank[before]) {
				fresh = append(fresh, i)
			}
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "📉 *%s*: %d new tracking problem(s) in real data (reconciliation #%d)", project, len(fresh), runID)
	if link != "" {
		b.WriteString(" · " + link)
	}
	for n, i := range fresh {
		if n == 5 {
			fmt.Fprintf(&b, "\n• …and %d more", len(fresh)-5)
			break
		}
		fmt.Fprintf(&b, "\n• %s", i.Text)
	}
	return &alert.Event{Kind: "recon_new", Project: project, ReconRunID: runID, Status: "done", ReportURL: link, Text: b.String(), Message: fmt.Sprint(len(fresh), " new")}
}
