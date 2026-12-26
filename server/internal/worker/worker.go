// Package worker takes scans off the queue, runs them, stores the results and sends alerts.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"tagproof/server/internal/alert"
	"tagproof/server/internal/diff"
	"tagproof/server/internal/ingest"
	"tagproof/server/internal/scanner"
	"tagproof/server/internal/store"
)

type Notifier interface {
	Send(ctx context.Context, target string, ev *alert.Event) error
}

type Worker struct {
	Name      string
	Store     *store.Store
	Scanner   scanner.Scanner
	Notifier  Notifier
	DataDir   string // reports are written to <DataDir>/reports/<scan id>
	PublicURL string // e.g. https://tagproof.example.com, used for links in alerts
	Log       *slog.Logger
	Poll      time.Duration // how often to check an empty queue, default 2s
	// AllowPrivate lets scans reach localhost and private networks.
	AllowPrivate bool
	Ingest       *ingest.Hub // server-side events received for projects that have them turned on
	// StopCheck is how often a running scan looks whether somebody cancelled it, default 1s.
	StopCheck time.Duration
}

// ReportDir is where the files of a scan live.
func ReportDir(dataDir string, scanID int64) string {
	return filepath.Join(dataDir, "reports", fmt.Sprint(scanID))
}

// RunNext processes one queued scan. It returns false when the queue was empty.
func (w *Worker) RunNext(ctx context.Context) (bool, error) {
	sc, err := w.Store.Claim(ctx, w.Name)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = w.process(ctx, sc)
	if errors.Is(err, store.ErrCancelled) {
		w.Log.Info("scan cancelled", "scan", sc.ID)
		// What it wrote so far is half a report. If a browser still holds a file, it stays until the project is deleted.
		if err := os.RemoveAll(ReportDir(w.DataDir, sc.ID)); err != nil {
			w.Log.Warn("files of a cancelled scan are still there", "scan", sc.ID, "err", err)
		}
		return true, nil
	}
	return true, err
}

// stopWhenCancelled ends the browsers of a scan that somebody cancelled.
func (w *Worker) stopWhenCancelled(ctx context.Context, id int64, stop context.CancelFunc) {
	every := w.StopCheck
	if every == 0 {
		every = time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		// Also when it is gone: its project was deleted.
		if sc, err := w.Store.GetScan(ctx, id); errors.Is(err, store.ErrNotFound) || (err == nil && sc.Status == store.StatusCancelled) {
			stop()
			return
		}
	}
}

func (w *Worker) process(ctx context.Context, sc *store.Scan) error {
	p, err := w.Store.GetProject(ctx, sc.ProjectID)
	if err != nil {
		return w.Store.FailScan(ctx, sc.ID, "project not found", "")
	}
	dir := ReportDir(w.DataDir, sc.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return w.Store.FailScan(ctx, sc.ID, err.Error(), "")
	}
	log := w.Log.With("scan", sc.ID, "project", p.Name)
	log.Info("scan started", "trigger", sc.Trigger)
	started := time.Now()

	sc.Setup = p.Setup()
	if err := w.Store.ScanSetup(ctx, sc.ID, sc.Setup, p.Version); err != nil {
		return err
	}
	job := scanner.Job{Journeys: p.Journeys, Plan: p.Plan, BaseURL: p.BaseURL, Devices: p.Devices, OutDir: dir, AllowOrders: sc.AllowOrders, AllowPrivate: w.AllowPrivate}
	if p.IngestToken != "" && w.Ingest != nil {
		end := w.Ingest.Begin(p.ID)
		defer end()
		// The report names the ingest URL without its secret token.
		label := w.PublicURL + "/ingest/…" + p.IngestToken[len(p.IngestToken)-4:]
		relay, err := w.Ingest.StartRelay(p.ID, label, store.NewToken())
		if err != nil {
			return w.Store.FailScan(ctx, sc.ID, "server-side events: "+err.Error(), "")
		}
		defer relay.Close()
		job.ServerRelay = relay.URL
	}
	var parts []store.Part
	job.Part = func(p store.Part) {
		parts = store.PutPart(parts, p)
		if err := w.Store.ScanParts(ctx, sc.ID, parts); err != nil && ctx.Err() == nil {
			log.Warn("progress not saved", "err", err)
		}
	}
	running, stop := context.WithCancel(ctx)
	defer stop()
	go w.stopWhenCancelled(running, sc.ID, stop)
	rep, runErr := w.Scanner.Run(running, job)
	if ctx.Err() != nil {
		// Shutting down: leave the scan for RecoverInterrupted to mark on next start.
		return ctx.Err()
	}
	if running.Err() != nil {
		return store.ErrCancelled
	}

	out := alert.Outcome{Project: p.Name, ScanID: sc.ID, ReportURL: w.reportURL(sc.ID), After: sc.TriggerRef}
	if runErr != nil {
		msg := runErr.Error()
		var cfg *scanner.ConfigError
		if errors.As(runErr, &cfg) {
			msg = "invalid configuration: " + cfg.Msg
		} else if sc.AllowOrders {
			msg += ". " + store.MaybeOrdered
		}
		log.Warn("scan could not run", "err", msg)
		if err := w.Store.FailScan(ctx, sc.ID, msg, dir); err != nil {
			return err
		}
		out.Status, out.Message, out.ReportURL = store.StatusError, msg, ""
	} else {
		if err := w.Store.CompleteScan(ctx, sc.ID, rep, dir); err != nil {
			return err
		}
		out.Status, out.Errors, out.Warnings = store.ScanStatus(rep), rep.Summary.Errors, rep.Summary.Warnings
	}
	if err := w.whatChanged(ctx, sc, &out); err != nil {
		return err
	}
	log.Info("scan finished", "status", out.Status, "errors", out.Errors, "warnings", out.Warnings,
		"opened", len(out.Opened), "fixed", len(out.Fixed), "took", time.Since(started).Round(time.Second))
	w.notify(ctx, p, out)
	return nil
}

// whatChanged fills in what a scan opened and ended.
func (w *Worker) whatChanged(ctx context.Context, sc *store.Scan, out *alert.Outcome) error {
	opened, ended, err := w.Store.ScanIncidents(ctx, sc.ID)
	if err != nil {
		return err
	}
	for _, x := range opened {
		if x.Rule == diff.NotChecked && x.Before != 0 {
			continue // left out by the settings, and said before
		}
		f := x.Finding
		if x.Times > 1 {
			f.Why = fmt.Sprintf("came back, it was gone in scan #%d", x.Before)
		} else if x.Before != 0 {
			f.Why = fmt.Sprintf("was seen before, until scan #%d", x.Before)
		}
		out.Opened = append(out.Opened, f)
	}
	for _, x := range ended {
		f := x.Finding
		switch {
		case x.Kind == store.KindScanner:
			out.Back = true
		case x.Rule == diff.NotChecked:
		case x.State == store.IncidentFixed:
			out.Fixed = append(out.Fixed, f)
		default:
			f.Why = x.Note
			out.Closed = append(out.Closed, f)
		}
	}
	open, err := w.Store.Incidents(ctx, sc.ProjectID, true, 1000)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, x := range open {
		if x.Kind != store.KindScanner && x.Rule != diff.NotChecked && !seen[x.Fingerprint] {
			seen[x.Fingerprint] = true
			out.Open++
		}
	}
	return nil
}

func (w *Worker) reportURL(scanID int64) string {
	if w.PublicURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/scans/%d", w.PublicURL, scanID)
}

func (w *Worker) notify(ctx context.Context, p *store.Project, out alert.Outcome) {
	if w.Notifier == nil {
		return
	}
	ev := alert.Decide(out)
	if ev == nil {
		return
	}
	for _, to := range p.AlertTargets() {
		if err := w.Notifier.Send(ctx, to, ev); err != nil {
			w.Log.Warn("alert not delivered", "project", p.Name, "scan", out.ScanID, "err", err)
		}
	}
}

// Loop processes scans until ctx is cancelled.
func (w *Worker) Loop(ctx context.Context) {
	poll := w.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	for ctx.Err() == nil {
		worked, err := w.RunNext(ctx)
		if err != nil && ctx.Err() == nil {
			w.Log.Error("worker", "err", err)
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
