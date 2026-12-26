package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Starting later, not at all, and stopping: scans after a deploy, the pause of a project, and scans that are cancelled.

// ErrCancelled is returned for a result that comes after somebody stopped the scan.
var ErrCancelled = errors.New("the scan was cancelled")

func unlessCancelled(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCancelled
	}
	return nil
}

// RunDue queues the scan of a schedule and moves the next run forward, in one step: a stop in between neither loses the
// scan nor repeats it. p is the project as it was found due. When it was edited, paused or served since, nothing happens.
// A scan with the same settings that already runs is the answer too.
func (s *Store) RunDue(ctx context.Context, p *Project, next *time.Time) (created bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE projects SET next_run_at=? WHERE id=? AND paused_at IS NULL AND schedule=? AND timezone=? AND next_run_at=?`,
		nullTime(next), p.ID, p.Schedule, p.Timezone, nullTime(p.NextRunAt))
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	var running int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scans WHERE project_id=? AND status=? AND outdated=0`, p.ID, StatusRunning).Scan(&running); err != nil {
		return false, err
	}
	if running == 0 {
		if _, created, err = enqueue(ctx, tx, p.ID, "schedule", "", false); err != nil {
			return false, err
		}
	}
	return created, tx.Commit()
}

// Deployed queues the scan after a deploy, as long after it as the project says. Another deploy while it waits starts the
// wait again, up to four times as long in all, and there is one scan for both. The same named deploy reported again while
// its scan runs is that scan. Without a scan and an error, the project is paused.
func (s *Store) Deployed(ctx context.Context, p *Project, ref string) (*Scan, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var paused sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT paused_at FROM projects WHERE id=?`, p.ID).Scan(&paused); err != nil || paused.Valid {
		return nil, false, err
	}
	if ref != "" {
		sc, err := scanScan(tx.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? AND status=? AND trigger='deploy' AND trigger_ref=? AND outdated=0 ORDER BY id DESC LIMIT 1`, p.ID, StatusRunning, ref))
		if !errors.Is(err, ErrNotFound) {
			return sc, false, err
		}
	}
	if p.DeployDelay <= 0 {
		sc, created, err := enqueue(ctx, tx, p.ID, "deploy", ref, false)
		if err != nil {
			return nil, false, err
		}
		return sc, created, tx.Commit()
	}
	now, delay := time.Now(), time.Duration(p.DeployDelay)*time.Minute
	at := now.Add(delay)
	sc, err := scanScan(tx.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? AND status=? AND not_before>? ORDER BY id LIMIT 1`, p.ID, StatusQueued, unix(now)))
	if err == nil {
		if last := sc.QueuedAt.Add(4 * delay); at.After(last) {
			at = last
		}
		if at.Before(*sc.NotBefore) { // the wait was shortened in the settings: what was promised stays
			at = *sc.NotBefore
		}
		if ref != "" && !strings.Contains(sc.TriggerRef, ref) {
			if sc.TriggerRef != "" {
				ref = sc.TriggerRef + ", " + ref
			}
			sc.TriggerRef = ClipRef(ref)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE scans SET not_before=?, trigger_ref=? WHERE id=?`, unix(at), sc.TriggerRef, sc.ID); err != nil {
			return nil, false, err
		}
		at = at.UTC()
		sc.NotBefore = &at
		return sc, false, tx.Commit()
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	sc, err = scanScan(tx.QueryRowContext(ctx, `INSERT INTO scans (id, project_id, status, trigger, trigger_ref, queued_at, not_before) VALUES (`+newID("scans")+`,?,?,?,?,?,?) RETURNING `+scanCols,
		p.ID, StatusQueued, "deploy", ref, unix(now), unix(at)))
	if err != nil {
		return nil, false, err
	}
	return sc, true, tx.Commit()
}

// StartNow ends the wait of a scan.
func (s *Store) StartNow(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE scans SET not_before=NULL WHERE id=? AND status=?`, id, StatusQueued)
	return err
}

// Pause keeps scans of a project from starting by themselves, and cancels the ones that wait for that. What a person
// starts still runs.
func (s *Store) Pause(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := unix(time.Now())
	res, err := tx.ExecContext(ctx, `UPDATE projects SET paused_at=coalesce(paused_at, ?), next_run_at=NULL WHERE id=?`, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE scans SET status=?, finished_at=?, message='Automatic checks were paused before it started.' WHERE project_id=? AND status=? AND trigger IN ('schedule','deploy') AND allow_orders=0`,
		StatusCancelled, now, id, StatusQueued); err != nil {
		return err
	}
	return tx.Commit()
}

// Resume lets scans start by themselves again. What fell due during the pause is not made up for: next and nextRecon are
// the first runs from now on.
func (s *Store) Resume(ctx context.Context, id int64, next, nextRecon *time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE projects SET paused_at=NULL, next_run_at=? WHERE id=? AND paused_at IS NOT NULL`, nullTime(next), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // it was not paused
	}
	if _, err := tx.ExecContext(ctx, `UPDATE recon_configs SET next_run_at=? WHERE project_id=?`, nullTime(nextRecon), id); err != nil {
		return err
	}
	return tx.Commit()
}

// CancelScan stops a scan that waits or runs. The worker notices that a running one was cancelled and ends its browsers.
// It says whether there was something to stop.
func (s *Store) CancelScan(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE scans SET status=?1, finished_at=?2,
  message=CASE WHEN status=?3 AND allow_orders=1 THEN 'Stopped while it ran. `+MaybeOrdered+`.' WHEN status=?3 THEN 'Stopped while it ran.' ELSE 'Cancelled before it started.' END
  WHERE id=?4 AND status IN (?3, ?5)`, StatusCancelled, unix(time.Now()), StatusRunning, id, StatusQueued)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
