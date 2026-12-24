// Package schedule turns project schedules into queued scans.
//
// Schedules are standard 5-field cron expressions ("0 * * * *") or descriptors
// ("@hourly", "@daily", "@every 30m"). The next run time is stored on the project,
// so a restart neither loses nor repeats runs.
package schedule

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/robfig/cron/v3"

	"tagproof/server/internal/store"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// MinInterval stops a schedule from launching browsers more often than this.
const MinInterval = 5 * time.Minute

// Next validates spec and returns the first run after `after`. An empty spec means "not scheduled".
func Next(spec string, after time.Time) (*time.Time, error) {
	if spec == "" {
		return nil, nil
	}
	s, err := parser.Parse(spec)
	if err != nil {
		return nil, fmt.Errorf("invalid schedule %q: %w", spec, err)
	}
	first := s.Next(after)
	if second := s.Next(first); second.Sub(first) < MinInterval {
		return nil, fmt.Errorf("schedule %q runs more often than every %s", spec, MinInterval)
	}
	return &first, nil
}

type Scheduler struct {
	Store *store.Store
	Log   *slog.Logger
	Tick  time.Duration // default 30s
	Now   func() time.Time
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// RunOnce queues a scan for every project that is due and moves its next run forward.
func (s *Scheduler) RunOnce(ctx context.Context) (queued int, err error) {
	now := s.now()
	due, err := s.Store.DueProjects(ctx, now)
	if err != nil {
		return 0, err
	}
	for _, p := range due {
		if _, created, err := s.Store.Enqueue(ctx, p.ID, "schedule", ""); err != nil {
			return queued, err
		} else if created {
			queued++
		}
		next, err := Next(p.Schedule, now)
		if err != nil { // schedule became invalid (edited directly in the DB): stop scheduling it
			s.Log.Warn("disabling invalid schedule", "project", p.Name, "err", err)
			next = nil
		}
		if err := s.Store.SetNextRun(ctx, p.ID, next); err != nil {
			return queued, err
		}
	}
	return queued, nil
}

// RunRecon queues a reconciliation for every project whose recon schedule is due.
func (s *Scheduler) RunRecon(ctx context.Context) (queued int, err error) {
	now := s.now()
	due, err := s.Store.DueRecon(ctx, now)
	if err != nil {
		return 0, err
	}
	for _, c := range due {
		if _, created, err := s.Store.EnqueueRecon(ctx, c.ProjectID, "schedule"); err != nil {
			return queued, err
		} else if created {
			queued++
		}
		next, err := Next(c.Schedule, now)
		if err != nil {
			s.Log.Warn("disabling invalid recon schedule", "project", c.ProjectID, "err", err)
			next = nil
		}
		if err := s.Store.SetReconNextRun(ctx, c.ProjectID, next); err != nil {
			return queued, err
		}
	}
	return queued, nil
}

func (s *Scheduler) Loop(ctx context.Context) {
	tick := s.Tick
	if tick == 0 {
		tick = 30 * time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if n, err := s.RunOnce(ctx); err != nil {
			s.Log.Error("scheduler", "err", err)
		} else if n > 0 {
			s.Log.Info("scheduled scans queued", "count", n)
		}
		if n, err := s.RunRecon(ctx); err != nil {
			s.Log.Error("scheduler (recon)", "err", err)
		} else if n > 0 {
			s.Log.Info("scheduled reconciliations queued", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
