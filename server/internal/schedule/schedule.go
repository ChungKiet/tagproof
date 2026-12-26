// Package schedule turns project schedules into queued scans.
//
// Schedules are standard 5-field cron expressions ("0 6 * * 1-5") or descriptors ("@hourly", "@daily", "@every 30m"),
// read in the time zone of the project. The next run time is stored on the project, so a restart neither loses nor
// repeats runs: what fell due while the server was down runs once when it is back.
package schedule

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	_ "time/tzdata" // the zones, also where the system has none (Windows, small containers)

	"github.com/robfig/cron/v3"

	"tagproof/server/internal/store"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// MinInterval stops a schedule from launching browsers more often than this.
const MinInterval = 5 * time.Minute

const everyHour = 1 << 63 // how the cron package marks a "*"

// Zone finds a time zone by its name, such as "Europe/Berlin". An empty name is the zone of the server.
func Zone(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return nil, fmt.Errorf("unknown time zone %q: use a name such as Europe/Berlin or Asia/Ho_Chi_Minh", name)
	}
	return loc, nil
}

func parse(spec string, loc *time.Location) (cron.Schedule, *time.Location, error) {
	rest := spec
	for _, p := range []string{"TZ=", "CRON_TZ="} { // written into the expression, it goes before the one of the project
		if after, ok := strings.CutPrefix(spec, p); ok {
			name, r, _ := strings.Cut(after, " ")
			l, err := Zone(name)
			if err != nil {
				return nil, nil, err
			}
			rest, loc = strings.TrimSpace(r), l
		}
	}
	s, err := parser.Parse(rest)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid schedule %q: %w", spec, err)
	}
	return s, loc, nil
}

// Check says why a schedule cannot be used.
func Check(spec string, loc *time.Location) error {
	if spec == "" {
		return nil
	}
	s, _, err := parse(spec, loc)
	if err != nil {
		return err
	}
	// Without a time zone, so that every day has 24 hours. Enough runs to see all minutes of a busy hour and the next day.
	at := s.Next(time.Date(2023, 12, 31, 23, 59, 59, 0, time.UTC))
	if at.IsZero() {
		return fmt.Errorf("schedule %q never comes: no year has that day", spec)
	}
	for range 100 {
		next := s.Next(at)
		if next.IsZero() {
			break
		}
		if next.Sub(at) < MinInterval {
			return fmt.Errorf("schedule %q runs more often than every %s", spec, MinInterval)
		}
		at = next
	}
	return nil
}

// Next is the first run after `after`, or nil when nothing is scheduled.
//
// When the clocks change, a schedule at fixed hours still runs once a day: a time that is skipped runs as soon as the
// clocks have moved on, and a time that comes twice runs the first time only. "Every hour" follows the real hours.
func Next(spec string, loc *time.Location, after time.Time) (*time.Time, error) {
	if spec == "" {
		return nil, nil
	}
	s, loc, err := parse(spec, loc)
	if err != nil {
		return nil, err
	}
	if c, ok := s.(*cron.SpecSchedule); !ok || c.Hour&everyHour != 0 {
		return orNever(spec, s.Next(after.In(loc)))
	}
	// What the clock on the wall shows, kept as if it were UTC: there it never jumps.
	l := after.In(loc)
	wall := time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), 0, time.UTC)
	for {
		if wall = s.Next(wall); wall.IsZero() {
			return orNever(spec, wall)
		}
		if at := fromWall(wall, loc); at.After(after) {
			return &at, nil
		}
	}
}

func orNever(spec string, t time.Time) (*time.Time, error) {
	if t.IsZero() {
		return nil, fmt.Errorf("schedule %q never comes", spec)
	}
	return &t, nil
}

// fromWall is the moment at which the clocks of a zone first show this, or have moved past it.
func fromWall(wall time.Time, loc *time.Location) time.Time {
	at := func(near time.Duration) time.Time {
		_, offset := wall.Add(near).In(loc).Zone()
		return wall.Add(-time.Duration(offset) * time.Second).In(loc)
	}
	const shown = "2006-01-02 15:04:05"
	before, after := at(-24*time.Hour), at(24*time.Hour)
	for _, t := range []time.Time{before, after} {
		if t.Format(shown) == wall.Format(shown) {
			return t
		}
	}
	start, _ := before.ZoneBounds()
	return start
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

// RunOnce queues a scan for every project that is due and moves its next run forward, both or neither.
func (s *Scheduler) RunOnce(ctx context.Context) (queued int, err error) {
	now := s.now()
	due, err := s.Store.DueProjects(ctx, now)
	if err != nil {
		return 0, err
	}
	for _, p := range due {
		next, err := nextIn(p.Schedule, p.Timezone, now)
		if err != nil { // schedule became invalid (edited directly in the DB): stop scheduling it
			s.Log.Warn("disabling invalid schedule", "project", p.Name, "err", err)
			next = nil
		}
		if created, err := s.Store.RunDue(ctx, &p, next); err != nil {
			return queued, err
		} else if created {
			queued++
		}
	}
	return queued, nil
}

func nextIn(spec, zone string, after time.Time) (*time.Time, error) {
	loc, err := Zone(zone)
	if err != nil {
		return nil, err
	}
	return Next(spec, loc, after)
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
		var next *time.Time
		p, err := s.Store.GetProject(ctx, c.ProjectID)
		if err == nil {
			next, err = nextIn(c.Schedule, p.Timezone, now)
		}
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
