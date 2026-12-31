// Package auditsvc runs queued site audits, reports their progress and removes old public ones.
package auditsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

type Auditor interface {
	Audit(ctx context.Context, job scanner.AuditJob) (*scanner.AuditReport, error)
}

type Runner struct {
	Store   *store.Store
	Auditor Auditor
	DataDir string
	// AllowPrivate lets audits asked for by the owner reach localhost and private networks. Public ones never can.
	AllowPrivate bool
	Log          *slog.Logger
	Poll         time.Duration
	Keep         time.Duration // how long public audits are kept, default 30 days
}

// Settings keys for the look of the reports.
const (
	BrandName = "brand_name"
	BrandLogo = "brand_logo" // file name inside BrandDir
)

// BrandDir holds the logo of a workspace.
func BrandDir(dataDir string, workspace int64) string {
	dir := filepath.Join(dataDir, "brand")
	if workspace == store.FirstWorkspace {
		return dir
	}
	return filepath.Join(dir, fmt.Sprint(workspace))
}

// Dir is where the files of an audit live.
func Dir(dataDir string, id int64) string { return filepath.Join(dataDir, "audits", fmt.Sprint(id)) }

func (r *Runner) RunNext(ctx context.Context) (bool, error) {
	a, err := r.Store.ClaimAudit(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	runID, logErr := r.Store.BeginRun(ctx, store.RunAudit, a.ID, 0, a.QueuedAt)
	if logErr != nil {
		r.Log.Warn("run not noted", "audit", a.ID, "err", logErr)
	}
	end, used := store.EndInternal, scanner.Usage{}
	err = r.process(ctx, a, &end, &used)
	if ctx.Err() != nil {
		return true, err // the next start notes that the server stopped
	}
	if err != nil {
		end = store.EndInternal
		if a, e := r.Store.GetAudit(ctx, a.ID); e == nil && a.Active() { // it would look as if it ran for ever
			err = errors.Join(err, r.Store.FailAudit(ctx, a.ID, "The result could not be stored because of a problem on this server. Please try again later.", ""))
		}
	}
	return true, errors.Join(err, r.Store.EndRun(ctx, runID, end, used.CPU, used.Memory))
}

func (r *Runner) process(ctx context.Context, a *store.Audit, end *string, used *scanner.Usage) error {
	dir := Dir(r.DataDir, a.ID)
	log := r.Log.With("audit", a.ID, "public", a.Public)
	site := ""
	if u, err := url.Parse(a.URL); err == nil {
		site = u.Host // not the whole address: it may contain a key
	}
	log.Info("audit started", "site", site)
	started := time.Now()
	job := scanner.AuditJob{URL: a.URL, Product: a.Product, OutDir: dir, NoScreenshots: a.Public, SameOrigin: a.Public && a.ShareUntil != nil, AllowPrivate: r.AllowPrivate && !a.Public, TestLead: a.TestLead && !a.Public}
	if a.RecheckOf != 0 {
		job.Compare = r.earlier(ctx, a.RecheckOf)
		if job.Compare == "" {
			log.Warn("the earlier report cannot be compared, audit runs without it", "earlier", a.RecheckOf)
		}
	}
	brand := store.In(ctx, a.WorkspaceID)
	name, err := r.Store.Setting(brand, BrandName)
	if err != nil {
		return err
	}
	job.BrandName = name
	if logo, err := r.Store.Setting(brand, BrandLogo); err != nil {
		return err
	} else if logo != "" {
		file := filepath.Join(BrandDir(r.DataDir, a.WorkspaceID), logo)
		if _, err := os.Stat(file); err == nil {
			job.BrandLogo = file
		} else {
			log.Warn("logo not found, audit runs without it", "err", err)
		}
	}
	job.Progress = func(p int, msg string) {
		if err := r.Store.AuditProgress(ctx, a.ID, p, msg); err != nil && ctx.Err() == nil {
			log.Warn("progress not saved", "err", err)
		}
	}
	job.Seen = func(fact string) {
		if err := r.Store.AuditSeen(ctx, a.ID, fact); err != nil && ctx.Err() == nil {
			log.Warn("early result not saved", "err", err)
		}
	}
	var parts []store.Part
	job.Part = func(p store.Part) {
		parts = store.PutPart(parts, p)
		if err := r.Store.AuditParts(ctx, a.ID, parts); err != nil && ctx.Err() == nil {
			log.Warn("progress not saved", "err", err)
		}
	}
	job.Used = func(u scanner.Usage) { *used = u }
	rep, err := r.Auditor.Audit(ctx, job)
	if ctx.Err() != nil {
		return ctx.Err() // shutting down: RecoverInterruptedAudits queues it again on the next start
	}
	if err != nil {
		var cfg *scanner.ConfigError
		msg := err.Error()
		*end = store.EndCrashed
		if errors.As(err, &cfg) {
			if *end = store.EndSite; cfg.Slow {
				*end = store.EndTimeout
			}
			msg = cfg.Msg // about the site or its address
		} else if a.Public {
			msg = "The audit failed because of a problem on this server, not on the site. Please try again later."
		}
		log.Warn("audit could not finish", "err", err)
		return r.Store.FailAudit(ctx, a.ID, msg, dir)
	}
	*end = store.EndDone
	areas := make([]store.AuditArea, len(rep.Areas))
	for i, x := range rep.Areas {
		areas[i] = store.AuditArea(x)
	}
	log.Info("audit finished", "errors", rep.Summary.Errors, "warnings", rep.Summary.Warnings, "took", time.Since(started).Round(time.Second))
	return r.Store.CompleteAudit(ctx, a.ID, rep.Summary.Errors, rep.Summary.Warnings, areas, dir)
}

// earlier is the report of an earlier audit, or "" when it is gone or was written before audits could be compared.
func (r *Runner) earlier(ctx context.Context, id int64) string {
	a, err := r.Store.GetAudit(ctx, id)
	if err != nil || !a.Done() {
		return ""
	}
	file, err := filepath.Abs(filepath.Join(a.ReportDir, "audit.json"))
	if err != nil {
		return ""
	}
	if rep, err := scanner.LoadAudit(file); err != nil || !rep.Comparable() {
		return ""
	}
	return file
}

// Prune deletes public audits, with their files, once they are older than Keep.
func (r *Runner) Prune(ctx context.Context, now time.Time) error {
	keep := r.Keep
	if keep == 0 {
		keep = 30 * 24 * time.Hour
	}
	old, err := r.Store.OldPublicAudits(ctx, now.Add(-keep), now)
	if err != nil {
		return err
	}
	for _, a := range old {
		if _, err := r.Store.DeleteAudit(ctx, a.ID); err != nil {
			return err
		}
		if err := os.RemoveAll(Dir(r.DataDir, a.ID)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) Loop(ctx context.Context) {
	poll := r.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	var pruned time.Time
	for ctx.Err() == nil {
		if now := time.Now(); now.Sub(pruned) >= time.Minute {
			pruned = now
			if err := r.Prune(ctx, now); err != nil && ctx.Err() == nil {
				r.Log.Error("removing old audits", "err", err)
			}
		}
		worked, err := r.RunNext(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("audit runner", "err", err)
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
