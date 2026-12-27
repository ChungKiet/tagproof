package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Reconciliation inside the service: per project, where its orders / tracked purchases / daily
// event counts come from, a schedule, and the history of runs with their findings and incidents.

const reconSchema = `
CREATE TABLE IF NOT EXISTS recon_configs (
  project_id INTEGER PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  sources TEXT NOT NULL DEFAULT '[]',
  exclude TEXT NOT NULL DEFAULT '',
  ratios TEXT NOT NULL DEFAULT '',
  window_days INTEGER NOT NULL DEFAULT 63,
  schedule TEXT NOT NULL DEFAULT '',
  next_run_at INTEGER,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS recon_runs (
  id INTEGER PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  status TEXT NOT NULL,
  trigger TEXT NOT NULL,
  queued_at INTEGER NOT NULL,
  started_at INTEGER,
  finished_at INTEGER,
  orders INTEGER NOT NULL DEFAULT 0,
  summary TEXT NOT NULL DEFAULT '{}',
  message TEXT NOT NULL DEFAULT '',
  report_dir TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS recon_runs_project ON recon_runs(project_id, id);
CREATE INDEX IF NOT EXISTS recon_runs_status ON recon_runs(status, id);
CREATE TABLE IF NOT EXISTS recon_issues (
  run_id INTEGER NOT NULL REFERENCES recon_runs(id) ON DELETE CASCADE,
  fingerprint TEXT NOT NULL,
  kind TEXT NOT NULL,      -- finding | incident
  severity TEXT NOT NULL,  -- critical | serious | warning
  text TEXT NOT NULL,
  start_day TEXT NOT NULL DEFAULT '',
  end_day TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS recon_issues_run ON recon_issues(run_id);
`

// ReconSource is one input of a reconciliation.
type ReconSource struct {
	Role string `json:"role"`           // orders | tracked | daily
	Name string `json:"name,omitempty"` // tracked: the tool, e.g. ga4, meta
	URL  string `json:"url,omitempty"`  // fetched at every run; empty: the uploaded file
	Live bool   `json:"live,omitempty"` // loaded through the connection of this source
	File string `json:"file,omitempty"` // uploaded file name in the project's recon folder
	// Uploaded is when the file was last replaced (pipelines push fresh exports through the API).
	Uploaded *time.Time `json:"uploaded,omitempty"`
	// How to read the file where its column names and times leave it open.
	Columns map[string]string `json:"columns,omitempty"`  // field to header; "" as header: the file has none
	Zone    string            `json:"timezone,omitempty"` // of times without one; empty: the project's
	// What the uploaded file held.
	Count  int       `json:"count,omitempty"`  // orders, or purchases
	Days   [2]string `json:"days,omitzero"`    // it covers
	Locked bool      `json:"locked,omitempty"` // it has no order ids: nothing can be compared order by order
}

// Read forgets what an uploaded file held, but not how to read the next one.
func (s ReconSource) Read() ReconSource {
	return ReconSource{Role: s.Role, Name: s.Name, Columns: s.Columns, Zone: s.Zone}
}

type ReconConfig struct {
	ProjectID  int64         `json:"project_id"`
	Sources    []ReconSource `json:"sources"`
	Exclude    string        `json:"exclude_statuses"`
	Ratios     string        `json:"ratios"`
	WindowDays int           `json:"window_days"`
	Schedule   string        `json:"schedule,omitempty"`
	NextRunAt  *time.Time    `json:"next_run_at,omitempty"`
	UpdatedAt  time.Time     `json:"updated_at"`
}

const (
	ReconQueued  = "queued"
	ReconRunning = "running"
	ReconDone    = "done"
	ReconError   = "error"
)

// ReconRun is one reconciliation. Summary is what the pages show without opening the report.
type ReconRun struct {
	ID         int64        `json:"id"`
	ProjectID  int64        `json:"project_id"`
	Status     string       `json:"status"`
	Trigger    string       `json:"trigger"`
	QueuedAt   time.Time    `json:"queued_at"`
	StartedAt  *time.Time   `json:"started_at,omitempty"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
	Orders     int          `json:"orders"`
	Summary    ReconSummary `json:"summary"`
	Message    string       `json:"message,omitempty"`
	ReportDir  string       `json:"-"`
}

type ReconSummary struct {
	Period       [2]string   `json:"period,omitzero"`
	LastDay      string      `json:"last_day,omitempty"` // last day of daily counts
	Destinations []ReconDest `json:"destinations,omitempty"`
	Findings     int         `json:"findings"`
	Incidents    int         `json:"incidents"`
}

type ReconDest struct {
	Name           string  `json:"name"`
	NothingShared  bool    `json:"nothing_shared,omitempty"` // no order could be compared: Received says nothing
	Locked         string  `json:"locked,omitempty"`         // why the orders were not compared one by one
	Orders         int     `json:"orders"`                   // compared: the denominator of Received
	Missing        int     `json:"missing"`                  // of those, without a purchase
	MissingValue   string  `json:"missing_value"`            // their order value, per currency
	Pending        int     `json:"pending,omitempty"`        // too recent to judge
	Unclear        int     `json:"unclear,omitempty"`        // orders, purchases and amounts the files leave open
	NotCompared    int     `json:"not_compared,omitempty"`   // orders outside the days its file covers
	Received       float64 `json:"received"`                 // share of orders the tool got
	Low            float64 `json:"received_low"`
	High           float64 `json:"received_high"`
	MissingRevenue float64 `json:"missing_revenue,omitempty"` // of runs before amounts were kept per currency
	Duplicated     int     `json:"duplicated"`
	Mismatched     int     `json:"mismatched"`
}

type ReconIssue struct {
	Fingerprint string `json:"fingerprint"`
	Kind        string `json:"kind"`
	Severity    string `json:"severity"`
	Text        string `json:"text"`
	Start       string `json:"start,omitempty"`
	End         string `json:"end,omitempty"`
}

func (s *Store) GetReconConfig(ctx context.Context, projectID int64) (*ReconConfig, error) {
	var c ReconConfig
	var sources string
	var next sql.NullInt64
	var updated int64
	err := s.read.QueryRowContext(ctx, `SELECT project_id, sources, exclude, ratios, window_days, schedule, next_run_at, updated_at FROM recon_configs WHERE project_id=?`, projectID).
		Scan(&c.ProjectID, &sources, &c.Exclude, &c.Ratios, &c.WindowDays, &c.Schedule, &next, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(sources), &c.Sources); err != nil {
		return nil, err
	}
	c.NextRunAt = fromUnix(next)
	c.UpdatedAt = time.UnixMilli(updated).UTC()
	return &c, nil
}

func (s *Store) SaveReconConfig(ctx context.Context, c *ReconConfig) error {
	c.UpdatedAt = time.Now().UTC()
	src, _ := json.Marshal(c.Sources)
	_, err := s.db.ExecContext(ctx, `INSERT INTO recon_configs (project_id, sources, exclude, ratios, window_days, schedule, next_run_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET sources=excluded.sources, exclude=excluded.exclude, ratios=excluded.ratios,
		  window_days=excluded.window_days, schedule=excluded.schedule, next_run_at=excluded.next_run_at, updated_at=excluded.updated_at`,
		c.ProjectID, string(src), c.Exclude, c.Ratios, c.WindowDays, c.Schedule, nullTime(c.NextRunAt), unix(c.UpdatedAt))
	return err
}

// DueRecon returns the configs whose scheduled run time has passed.
func (s *Store) DueRecon(ctx context.Context, now time.Time) ([]ReconConfig, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT c.project_id FROM recon_configs c JOIN projects p ON p.id=c.project_id WHERE p.paused_at IS NULL AND c.next_run_at IS NOT NULL AND c.next_run_at <= ?`, unix(now))
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	var out []ReconConfig
	for _, id := range ids {
		c, err := s.GetReconConfig(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, nil
}

func (s *Store) SetReconNextRun(ctx context.Context, projectID int64, next *time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE recon_configs SET next_run_at=? WHERE project_id=?`, nullTime(next), projectID)
	return err
}

const reconRunCols = `id, project_id, status, trigger, queued_at, started_at, finished_at, orders, summary, message, report_dir`

func scanReconRun(row interface{ Scan(...any) error }) (*ReconRun, error) {
	var r ReconRun
	var queued int64
	var started, finished sql.NullInt64
	var summary string
	err := row.Scan(&r.ID, &r.ProjectID, &r.Status, &r.Trigger, &queued, &started, &finished, &r.Orders, &summary, &r.Message, &r.ReportDir)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.QueuedAt = time.UnixMilli(queued).UTC()
	r.StartedAt, r.FinishedAt = fromUnix(started), fromUnix(finished)
	_ = json.Unmarshal([]byte(summary), &r.Summary)
	return &r, nil
}

// EnqueueRecon queues a run unless one is already queued for the project (then that one is returned).
func (s *Store) EnqueueRecon(ctx context.Context, projectID int64, trigger string) (*ReconRun, bool, error) {
	if r, err := scanReconRun(s.read.QueryRowContext(ctx, `SELECT `+reconRunCols+` FROM recon_runs WHERE project_id=? AND status=? ORDER BY id LIMIT 1`, projectID, ReconQueued)); err == nil {
		return r, false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	r, err := scanReconRun(s.db.QueryRowContext(ctx, `INSERT INTO recon_runs (id, project_id, status, trigger, queued_at) VALUES (`+newID("recon_runs")+`,?,?,?,?) RETURNING `+reconRunCols,
		projectID, ReconQueued, trigger, unix(time.Now())))
	return r, err == nil, err
}

func (s *Store) ClaimRecon(ctx context.Context) (*ReconRun, error) {
	return scanReconRun(s.db.QueryRowContext(ctx,
		`UPDATE recon_runs SET status=?, started_at=? WHERE id = (SELECT id FROM recon_runs WHERE status=? ORDER BY id LIMIT 1) RETURNING `+reconRunCols,
		ReconRunning, unix(time.Now()), ReconQueued))
}

func (s *Store) FailRecon(ctx context.Context, id int64, msg, dir string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE recon_runs SET status=?, finished_at=?, message=?, report_dir=?, told=0 WHERE id=?`, ReconError, unix(time.Now()), msg, dir, id)
	return err
}

// CompleteRecon stores a finished run with its findings and incidents.
func (s *Store) CompleteRecon(ctx context.Context, id int64, orders int, sum ReconSummary, issues []ReconIssue, dir string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b, _ := json.Marshal(sum)
	if _, err := tx.ExecContext(ctx, `UPDATE recon_runs SET status=?, finished_at=?, orders=?, summary=?, report_dir=?, message='', told=0 WHERE id=?`,
		ReconDone, unix(time.Now()), orders, string(b), dir, id); err != nil {
		return err
	}
	for _, i := range issues {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recon_issues (run_id, fingerprint, kind, severity, text, start_day, end_day) VALUES (?,?,?,?,?,?,?)`,
			id, i.Fingerprint, i.Kind, i.Severity, i.Text, i.Start, i.End); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetReconRun(ctx context.Context, id int64) (*ReconRun, error) {
	return scanReconRun(s.read.QueryRowContext(ctx, `SELECT `+reconRunCols+` FROM recon_runs WHERE id=?`+ofScope(ctx, "project_id"), id))
}

func (s *Store) ListReconRuns(ctx context.Context, projectID int64, limit int) ([]ReconRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.read.QueryContext(ctx, `SELECT `+reconRunCols+` FROM recon_runs WHERE project_id=? ORDER BY id DESC LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReconRun
	for rows.Next() {
		r, err := scanReconRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// PreviousReconDone is the last finished run of the project before run id.
func (s *Store) PreviousReconDone(ctx context.Context, projectID, id int64) (*ReconRun, error) {
	return scanReconRun(s.read.QueryRowContext(ctx, `SELECT `+reconRunCols+` FROM recon_runs WHERE project_id=? AND id<? AND status=? ORDER BY id DESC LIMIT 1`,
		projectID, id, ReconDone))
}

func (s *Store) ReconIssues(ctx context.Context, runID int64) ([]ReconIssue, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT fingerprint, kind, severity, text, start_day, end_day FROM recon_issues WHERE run_id=? ORDER BY rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReconIssue
	for rows.Next() {
		var i ReconIssue
		if err := rows.Scan(&i.Fingerprint, &i.Kind, &i.Severity, &i.Text, &i.Start, &i.End); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// RecoverInterruptedRecon marks runs left running by a stopped server.
func (s *Store) RecoverInterruptedRecon(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE recon_runs SET status=?, finished_at=?, message='interrupted: the server stopped during this run' WHERE status=?`,
		ReconError, unix(time.Now()), ReconRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
