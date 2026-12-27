package store

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

// The log of the server's own work: how long each scan, audit and reconciliation waited and ran, what it took, and how it
// ended. It says nothing about the websites. What a scan found is not its business: a scan that finds ten errors went
// well. It holds no names and no addresses, and goes after runLogKept.

const (
	RunScan  = "scan"
	RunAudit = "audit"
	RunRecon = "recon"
)

// How a run ended.
const (
	EndDone      = "done"      // there is a result, good or bad
	EndCancelled = "cancelled" // by a person
	EndTimeout   = "timeout"   // it took too long and was ended
	EndConfig    = "config"    // the files or data of the project cannot be used
	EndSite      = "site"      // the site cannot be audited: no such address, no answer
	EndCrashed   = "crashed"   // the scanner or its browser ended without a result
	EndInternal  = "internal"  // the server could not store or read something
	EndStopped   = "stopped"   // the server stopped in the middle
	EndStuck     = "stuck"     // it never came back
)

// Failed says that a run gave no result for a reason that is not a person's wish.
func Failed(end string) bool { return end != "" && end != EndDone && end != EndCancelled }

const runLogKept = 90 * 24 * time.Hour

type Run struct {
	ID        int64      `json:"-"`
	Kind      string     `json:"kind"`
	JobID     int64      `json:"id"` // of the scan, audit or reconciliation
	ProjectID int64      `json:"project_id,omitempty"`
	ReadyAt   time.Time  `json:"ready_at"` // from when on it could have started
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	End       string     `json:"end,omitempty"` // empty: still running
	// CPU is the processor time of the run with its browsers, Memory the most it held at a time. 0: not known.
	CPU    time.Duration `json:"-"`
	Memory int64         `json:"memory_bytes,omitempty"`
}

const runLogSchema = `
CREATE TABLE IF NOT EXISTS run_log (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  kind       TEXT NOT NULL,
  job_id     INTEGER NOT NULL,
  project_id INTEGER NOT NULL DEFAULT 0,
  ready_at   INTEGER NOT NULL,
  started_at INTEGER NOT NULL,
  ended_at   INTEGER,
  end        TEXT NOT NULL DEFAULT '',
  cpu_ms     INTEGER NOT NULL DEFAULT 0,
  memory     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS run_log_time ON run_log(started_at);
CREATE INDEX IF NOT EXISTS run_log_open ON run_log(id) WHERE end='';
`

// BeginRun notes that a job starts now. ready is when it could have started.
func (s *Store) BeginRun(ctx context.Context, kind string, jobID, projectID int64, ready time.Time) (int64, error) {
	now := time.Now()
	if ready.After(now) {
		ready = now
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `INSERT INTO run_log (kind, job_id, project_id, ready_at, started_at) VALUES (?,?,?,?,?) RETURNING id`,
		kind, jobID, projectID, unix(ready), unix(now)).Scan(&id)
	return id, err
}

// EndRun notes how a run ended and what it took.
func (s *Store) EndRun(ctx context.Context, id int64, end string, cpu time.Duration, memory int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE run_log SET ended_at=?, end=?, cpu_ms=?, memory=? WHERE id=?`, unix(time.Now()), end, cpu.Milliseconds(), memory, id)
	return err
}

// CloseRunLog ends what a stopped server left open, and forgets what is old. Call it before anything runs.
func (s *Store) CloseRunLog(ctx context.Context) error {
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `UPDATE run_log SET ended_at=?, end=? WHERE end=''`, unix(now), EndStopped); err != nil {
		return err
	}
	return s.TrimRunLog(ctx, now)
}

// TrimRunLog forgets what is older than the log is kept.
func (s *Store) TrimRunLog(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM run_log WHERE started_at<?`, unix(now.Add(-runLogKept)))
	return err
}

// Runs lists what started since then, and what still runs, oldest first.
func (s *Store) Runs(ctx context.Context, since time.Time) ([]Run, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id, kind, job_id, project_id, ready_at, started_at, ended_at, end, cpu_ms, memory FROM run_log WHERE started_at>=? OR end='' ORDER BY id`, unix(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var ready, started, cpu int64
		var ended sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Kind, &r.JobID, &r.ProjectID, &ready, &started, &ended, &r.End, &cpu, &r.Memory); err != nil {
			return nil, err
		}
		r.ReadyAt, r.StartedAt, r.EndedAt = time.UnixMilli(ready).UTC(), time.UnixMilli(started).UTC(), fromUnix(ended)
		r.CPU = time.Duration(cpu) * time.Millisecond
		out = append(out, r)
	}
	return out, rows.Err()
}

// Waiting is a job in the queue that could start now.
type Waiting struct {
	Kind    string    `json:"kind"`
	JobID   int64     `json:"id"`
	ReadyAt time.Time `json:"ready_at"`
}

// WaitingRuns lists the jobs that could start now and have not, the longest wait first. A scan that waits after a deploy
// is not one of them, and neither is one whose project already runs and allows no second, or whose workspace runs as much as it may.
func (s *Store) WaitingRuns(ctx context.Context) ([]Waiting, error) {
	now := unix(time.Now())
	rows, err := s.read.QueryContext(ctx, `
SELECT 'scan', q.id, max(q.queued_at, coalesce(q.not_before, 0)) AS ready FROM scans q JOIN projects p ON p.id=q.project_id WHERE q.status='queued' AND coalesce(q.not_before, 0)<=?1
  AND (p.ingest_token='' OR NOT EXISTS (SELECT 1 FROM scans r WHERE r.project_id=q.project_id AND r.status='running'))
  AND `+mayRun("p.workspace_id")+`
UNION ALL SELECT 'audit', id, queued_at FROM audits q WHERE status='queued' AND `+mayRun("q.workspace_id")+`
UNION ALL SELECT 'recon', id, queued_at FROM recon_runs WHERE status='queued'
ORDER BY 3`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Waiting{}
	for rows.Next() {
		var w Waiting
		var ready int64
		if err := rows.Scan(&w.Kind, &w.JobID, &ready); err != nil {
			return nil, err
		}
		w.ReadyAt = time.UnixMilli(ready).UTC()
		out = append(out, w)
	}
	return out, rows.Err()
}

// FreeStuck ends jobs that run for longer than any may: the program that worked on them never came back, or its result
// could not be stored. Left alone, they would keep the project from being checked for ever. limits says how long each
// kind may take, everything included.
func (s *Store) FreeStuck(ctx context.Context, limits map[string]time.Duration) (freed []Run, err error) {
	runs, err := s.Runs(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	const why = "This never came to an end, so the server gave it up. The page about this server says what to do."
	for _, r := range runs {
		limit, ok := limits[r.Kind]
		if r.End != "" || !ok || time.Since(r.StartedAt) < limit {
			continue
		}
		var err error
		switch r.Kind {
		case RunScan:
			var sc *Scan
			if sc, err = s.GetScan(ctx, r.JobID); err == nil && sc.Status == StatusRunning {
				msg := why
				if sc.AllowOrders {
					msg += " " + MaybeOrdered + "."
				}
				err = s.FailScan(ctx, sc.ID, msg, sc.ReportDir)
			}
		case RunAudit:
			var a *Audit
			if a, err = s.GetAudit(ctx, r.JobID); err == nil && a.Status == AuditRunning {
				err = s.FailAudit(ctx, a.ID, why, a.ReportDir)
			}
		case RunRecon:
			var x *ReconRun
			if x, err = s.GetReconRun(ctx, r.JobID); err == nil && x.Status == ReconRunning {
				err = s.FailRecon(ctx, x.ID, why, x.ReportDir)
			}
		}
		if err != nil && !slices.Contains([]error{ErrNotFound, ErrCancelled}, err) {
			return freed, err
		}
		if err := s.EndRun(ctx, r.ID, EndStuck, 0, 0); err != nil {
			return freed, err
		}
		freed = append(freed, r)
	}
	return freed, nil
}

// outcomes is asked for with every list of projects. The plus keeps SQLite from reading every scan there ever was by its
// status instead of the last ones by their time.
const outcomes = `SELECT status, count(*) FROM scans WHERE finished_at>=? AND +status IN (?,?,?) GROUP BY +status`

// Outcomes counts the scans that ended since then by what they say about the websites.
func (s *Store) Outcomes(ctx context.Context, since time.Time) (map[string]int, error) {
	rows, err := s.read.QueryContext(ctx, outcomes, unix(since), StatusPassed, StatusFailed, StatusIncomplete)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

// Undelivered counts the messages that were given up since then and not sent again, and names the projects.
func (s *Store) Undelivered(ctx context.Context, since time.Time) (n int, projects []int64, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT project_id, count(*) FROM deliveries WHERE state='failed' AND kind<>'test' AND end_at>=? GROUP BY project_id ORDER BY project_id`, unix(since))
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var k int
		if err := rows.Scan(&id, &k); err != nil {
			return 0, nil, err
		}
		n, projects = n+k, append(projects, id)
	}
	return n, projects, rows.Err()
}
