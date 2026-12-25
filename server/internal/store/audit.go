package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Audits check a site from its address alone. They belong to no project; one can be turned into a project.

const auditSchema = `
CREATE TABLE IF NOT EXISTS audits (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  url         TEXT NOT NULL,
  status      TEXT NOT NULL,
  public      INTEGER NOT NULL DEFAULT 0,
  progress    INTEGER NOT NULL DEFAULT 0,
  stage       TEXT NOT NULL DEFAULT '',
  message     TEXT NOT NULL DEFAULT '',
  errors      INTEGER NOT NULL DEFAULT 0,
  warnings    INTEGER NOT NULL DEFAULT 0,
  areas       TEXT NOT NULL DEFAULT '[]',
  share_token TEXT NOT NULL DEFAULT '',
  project_id  INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  report_dir  TEXT NOT NULL DEFAULT '',
  queued_at   INTEGER NOT NULL,
  started_at  INTEGER,
  finished_at INTEGER
);
CREATE INDEX IF NOT EXISTS audits_queue ON audits(status, id);
CREATE UNIQUE INDEX IF NOT EXISTS audits_share ON audits(share_token) WHERE share_token != '';
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

const (
	AuditQueued  = "queued"
	AuditRunning = "running"
	AuditDone    = "done"
	AuditError   = "error"
)

// ErrQueueFull is returned when too many public audits are waiting.
var ErrQueueFull = errors.New("too many audits are waiting")

// AuditArea is the result of one part of an audit: consent, shop events, ...
type AuditArea struct {
	Area   string `json:"area"`
	Status string `json:"status"` // pass | warning | fail | skipped
	Note   string `json:"note"`
}

type Audit struct {
	ID         int64       `json:"id"`
	URL        string      `json:"url"`
	Status     string      `json:"status"`
	Public     bool        `json:"public"` // asked for by a visitor without an account
	Progress   int         `json:"progress"`
	Stage      string      `json:"stage,omitempty"`
	Message    string      `json:"message,omitempty"`
	Errors     int         `json:"errors"`
	Warnings   int         `json:"warnings"`
	Areas      []AuditArea `json:"areas"`
	ShareToken string      `json:"-"`
	ProjectID  int64       `json:"project_id,omitempty"`
	ReportDir  string      `json:"-"`
	QueuedAt   time.Time   `json:"queued_at"`
	StartedAt  *time.Time  `json:"started_at"`
	FinishedAt *time.Time  `json:"finished_at"`
}

// Active says the audit is still waiting or running.
func (a Audit) Active() bool { return a.Status == AuditQueued || a.Status == AuditRunning }
func (a Audit) Done() bool   { return a.Status == AuditDone }

const auditCols = `id, url, status, public, progress, stage, message, errors, warnings, areas, share_token, project_id, report_dir, queued_at, started_at, finished_at`

func scanAudit(row interface{ Scan(...any) error }) (*Audit, error) {
	var a Audit
	var areas string
	var queued int64
	var project, started, finished sql.NullInt64
	err := row.Scan(&a.ID, &a.URL, &a.Status, &a.Public, &a.Progress, &a.Stage, &a.Message, &a.Errors, &a.Warnings, &areas,
		&a.ShareToken, &project, &a.ReportDir, &queued, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(areas), &a.Areas); err != nil {
		return nil, err
	}
	a.ProjectID = project.Int64
	a.QueuedAt, a.StartedAt, a.FinishedAt = time.UnixMilli(queued).UTC(), fromUnix(started), fromUnix(finished)
	return &a, nil
}

// EnqueueAudit queues an audit. The same address waiting already is returned instead of queued twice,
// except for public audits: each visitor gets a private link of their own.
func (s *Store) EnqueueAudit(ctx context.Context, url string) (*Audit, bool, error) {
	a, err := scanAudit(s.db.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE url=? AND status=? AND public=0 ORDER BY id LIMIT 1`, url, AuditQueued))
	if err == nil {
		return a, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	a, err = scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, queued_at) VALUES (?,?,?) RETURNING `+auditCols, url, AuditQueued, unix(time.Now())))
	return a, err == nil, err
}

// EnqueuePublicAudit queues an audit for a visitor, reachable only by its random link.
// maxWaiting limits how many public audits may wait at once.
func (s *Store) EnqueuePublicAudit(ctx context.Context, url string, maxWaiting int) (*Audit, error) {
	a, err := scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, public, share_token, queued_at)
		SELECT ?,?,1,?,? WHERE (SELECT count(*) FROM audits WHERE public=1 AND status=?) < ? RETURNING `+auditCols,
		url, AuditQueued, NewToken(), unix(time.Now()), AuditQueued, maxWaiting))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrQueueFull
	}
	return a, err
}

// ClaimAudit takes the next audit. Audits asked for by the owner go before public ones.
func (s *Store) ClaimAudit(ctx context.Context) (*Audit, error) {
	return scanAudit(s.db.QueryRowContext(ctx,
		`UPDATE audits SET status=?, started_at=?, progress=0, stage='Starting the browser' WHERE id = (SELECT id FROM audits WHERE status=? ORDER BY public, id LIMIT 1) RETURNING `+auditCols,
		AuditRunning, unix(time.Now()), AuditQueued))
}

func (s *Store) AuditProgress(ctx context.Context, id int64, progress int, stage string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET progress=?, stage=? WHERE id=? AND status=?`, progress, stage, id, AuditRunning)
	return err
}

func (s *Store) FailAudit(ctx context.Context, id int64, msg, dir string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET status=?, finished_at=?, message=?, report_dir=? WHERE id=?`, AuditError, unix(time.Now()), msg, dir, id)
	return err
}

func (s *Store) CompleteAudit(ctx context.Context, id int64, errs, warnings int, areas []AuditArea, dir string) error {
	if areas == nil {
		areas = []AuditArea{}
	}
	b, err := json.Marshal(areas)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE audits SET status=?, finished_at=?, progress=100, stage='', message='', errors=?, warnings=?, areas=?, report_dir=? WHERE id=?`,
		AuditDone, unix(time.Now()), errs, warnings, string(b), dir, id)
	return err
}

func (s *Store) GetAudit(ctx context.Context, id int64) (*Audit, error) {
	return scanAudit(s.db.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE id=?`, id))
}

func (s *Store) AuditByShareToken(ctx context.Context, token string) (*Audit, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	return scanAudit(s.db.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE share_token=?`, token))
}

func (s *Store) audits(ctx context.Context, query string, args ...any) ([]Audit, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Audit{}
	for rows.Next() {
		a, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ListAudits returns the newest audits first.
func (s *Store) ListAudits(ctx context.Context, limit int) ([]Audit, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.audits(ctx, `SELECT `+auditCols+` FROM audits ORDER BY id DESC LIMIT ?`, limit)
}

// AuditsAhead counts the audits that will run before this queued one.
func (s *Store) AuditsAhead(ctx context.Context, a *Audit) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM audits WHERE status=? OR (status=? AND (public < ? OR (public = ? AND id < ?)))`,
		AuditRunning, AuditQueued, a.Public, a.Public, a.ID).Scan(&n)
	return n, err
}

// ShareAudit turns the public link of an audit on (a new random link) or off.
func (s *Store) ShareAudit(ctx context.Context, id int64, on bool) (string, error) {
	token := ""
	if on {
		token = NewToken()
	}
	res, err := s.db.ExecContext(ctx, `UPDATE audits SET share_token=? WHERE id=?`, token, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return token, nil
}

func (s *Store) LinkAudit(ctx context.Context, id, projectID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET project_id=? WHERE id=?`, projectID, id)
	return err
}

// DeleteAudit removes a finished or waiting audit and returns its report folder. A running one is refused.
func (s *Store) DeleteAudit(ctx context.Context, id int64) (string, error) {
	var dir string
	err := s.db.QueryRowContext(ctx, `DELETE FROM audits WHERE id=? AND status != ? RETURNING report_dir`, id, AuditRunning).Scan(&dir)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return dir, err
}

// OldPublicAudits lists finished public audits older than the given time, to delete them.
func (s *Store) OldPublicAudits(ctx context.Context, before time.Time) ([]Audit, error) {
	return s.audits(ctx, `SELECT `+auditCols+` FROM audits WHERE public=1 AND status IN (?,?) AND finished_at < ? LIMIT 100`, AuditDone, AuditError, unix(before))
}

// RecoverInterruptedAudits puts audits left running by a stopped server back in the queue: somebody is waiting for
// the result. Once only, so that a site that brings the server down does not do it again and again.
func (s *Store) RecoverInterruptedAudits(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE audits SET restarts=restarts+1, progress=0, stage='',
		status=CASE WHEN restarts=0 THEN ? ELSE ? END, started_at=CASE WHEN restarts=0 THEN NULL ELSE started_at END,
		finished_at=CASE WHEN restarts=0 THEN NULL ELSE ? END,
		message=CASE WHEN restarts=0 THEN '' ELSE 'The server stopped twice during this audit. Run it again later.' END
		WHERE status=?`, AuditQueued, AuditError, unix(time.Now()), AuditRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Setting returns a server-wide setting, "" when it was never set.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
