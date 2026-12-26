// Package worker takes scans off the queue, runs them, stores the results and queues what has to be told about them.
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

type Worker struct {
	Name      string
	Store     *store.Store
	Scanner   scanner.Scanner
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
	ready := sc.QueuedAt
	if sc.NotBefore != nil {
		ready = *sc.NotBefore
	}
	runID, logErr := w.Store.BeginRun(ctx, store.RunScan, sc.ID, sc.ProjectID, ready)
	if logErr != nil {
		w.Log.Warn("run not noted", "scan", sc.ID, "err", logErr)
	}
	var end ending
	err = w.process(ctx, sc, &end)
	if ctx.Err() != nil {
		return true, err // the next start notes that the server stopped
	}
	switch {
	case errors.Is(err, store.ErrCancelled):
		end.How = store.EndCancelled
	case err != nil:
		end.How = store.EndInternal
		w.giveUp(ctx, sc, err)
	}
	if err := w.Store.EndRun(ctx, runID, end.How, end.CPU, end.Memory); err != nil {
		w.Log.Warn("end of run not noted", "scan", sc.ID, "err", err)
	}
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

// ending is how a scan ended for the log of the server, and what it took.
type ending struct {
	How string
	scanner.Usage
}

// giveUp ends a scan whose result could not be stored. Left as running, it would keep its project from being checked.
func (w *Worker) giveUp(ctx context.Context, sc *store.Scan, cause error) {
	msg := "The result could not be stored: " + cause.Error()
	if sc.AllowOrders {
		msg += ". " + store.MaybeOrdered
	}
	for try := range 3 {
		now, err := w.Store.GetScan(ctx, sc.ID)
		if errors.Is(err, store.ErrNotFound) || err == nil && now.Status != store.StatusRunning {
			return
		}
		if err == nil {
			err = w.Store.FailScan(ctx, sc.ID, msg, "")
		}
		if err == nil || errors.Is(err, store.ErrCancelled) {
			return
		}
		w.Log.Error("scan cannot be ended", "scan", sc.ID, "try", try+1, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(try+1) * time.Second):
		}
	}
	// Store.FreeStuck ends it later.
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

func (w *Worker) process(ctx context.Context, sc *store.Scan, end *ending) error {
	end.How = store.EndInternal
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
	job.Used = func(u scanner.Usage) { end.Usage = u }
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

	status, bad, warnings := store.StatusError, 0, 0
	if runErr != nil {
		msg := runErr.Error()
		var cfg *scanner.ConfigError
		var late *scanner.TimeoutError
		end.How = store.EndCrashed
		if errors.As(runErr, &late) {
			end.How = store.EndTimeout
		}
		if errors.As(runErr, &cfg) {
			end.How = store.EndConfig
			msg = "invalid configuration: " + cfg.Msg
		} else if sc.AllowOrders {
			msg += ". " + store.MaybeOrdered
		}
		log.Warn("scan could not run", "err", msg)
		if err := w.Store.FailScan(ctx, sc.ID, msg, dir); err != nil {
			return err
		}
	} else {
		end.How = store.EndDone
		if err := w.Store.CompleteScan(ctx, sc.ID, rep, dir); err != nil {
			return err
		}
		status, bad, warnings = store.ScanStatus(rep), rep.Summary.Errors, rep.Summary.Warnings
	}
	log.Info("scan finished", "status", status, "errors", bad, "warnings", warnings, "took", time.Since(started).Round(time.Second))
	if err := w.tell(ctx, sc.ID); err != nil && ctx.Err() == nil {
		log.Error("alert not queued, trying again later", "err", err) // TellAll does
	}
	return nil
}

// TellAll queues the messages about scans that finished, but were not told: the server stopped right then.
func (w *Worker) TellAll(ctx context.Context) error {
	ids, err := w.Store.Untold(ctx, store.FromScan)
	for _, id := range ids {
		err = errors.Join(err, w.tell(ctx, id))
	}
	return err
}

// tell queues the message about a finished scan, if it is worth one. It only uses what is stored, so that it can be done
// again after a restart.
func (w *Worker) tell(ctx context.Context, id int64) error {
	sc, err := w.Store.GetScan(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted meanwhile
	}
	if err != nil {
		return err
	}
	p, err := w.Store.GetProject(ctx, sc.ProjectID)
	if err != nil {
		return err
	}
	out := alert.Outcome{Project: p.Name, ScanID: sc.ID, After: sc.TriggerRef, Status: sc.Status, Errors: sc.Errors, Warnings: sc.Warnings, Message: sc.Message}
	if sc.Status != store.StatusError {
		out.ReportURL = w.reportURL(sc.ID)
	}
	if err := w.whatChanged(ctx, sc, &out); err != nil {
		return err
	}
	ev := alert.Decide(out)
	if ev == nil {
		return w.Store.Tell(ctx, store.FromScan, sc.ID, p.ID, "", nil, nil)
	}
	return w.Store.Tell(ctx, store.FromScan, sc.ID, p.ID, ev.Kind, ev, p.AlertTargets())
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

// Loop processes scans until ctx is cancelled.
func (w *Worker) Loop(ctx context.Context) {
	poll := w.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	for ctx.Err() == nil {
		if err := w.TellAll(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error("alerts not queued", "err", err)
		}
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
