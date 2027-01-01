package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A workspace holds the shops of one client or team: its projects and audits, and through them everything else. People
// belong to workspaces with a role. See docs/workspaces.md.

const workspaceSchema = `
CREATE TABLE IF NOT EXISTS workspaces (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT NOT NULL,
  max_running INTEGER NOT NULL DEFAULT 0, -- scans and audits at once, 0: as many as there are workers
  max_waiting INTEGER NOT NULL DEFAULT 0, -- audits in the queue, 0: no limit
  created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS users (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  email      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  name       TEXT NOT NULL DEFAULT '',
  password   TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS memberships (
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role         TEXT NOT NULL,
  added_at     INTEGER NOT NULL,
  PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX IF NOT EXISTS memberships_user ON memberships(user_id);
CREATE TABLE IF NOT EXISTS sessions (
  hash       TEXT PRIMARY KEY, -- of what the browser holds
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_user ON sessions(user_id);
CREATE TABLE IF NOT EXISTS invites (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  hash         TEXT NOT NULL UNIQUE,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  email        TEXT NOT NULL COLLATE NOCASE,
  role         TEXT NOT NULL,
  invited_by   TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  UNIQUE (workspace_id, email)
);
CREATE TABLE IF NOT EXISTS resets ( -- links to set a new password
  hash       TEXT PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS access_tokens (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  role         TEXT NOT NULL,
  hash         TEXT NOT NULL UNIQUE,
  created_by   TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  used_at      INTEGER
);
CREATE TABLE IF NOT EXISTS activity ( -- who did what
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  project_id   INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  audit_id     INTEGER REFERENCES audits(id) ON DELETE CASCADE,
  at           INTEGER NOT NULL,
  who          TEXT NOT NULL,
  what         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS activity_workspace ON activity(workspace_id, id);
INSERT INTO workspaces (id, name, created_at) SELECT 1, 'My workspace', CAST(strftime('%s','now') AS INTEGER)*1000 WHERE NOT EXISTS (SELECT 1 FROM workspaces);
`

// FirstWorkspace is where everything is that was there before there were workspaces, and what visitors ask for.
const FirstWorkspace int64 = 1

type Workspace struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	MaxRunning int       `json:"max_running"`
	MaxWaiting int       `json:"max_waiting"`
	MaxDaily   int       `json:"max_daily"` // audits within 24 hours
	CreatedAt  time.Time `json:"created_at"`
}

type scopeKey struct{}

// In limits what the store finds to one workspace. Everything done for a person goes through it; the workers, which act
// for nobody, use a context without it. A query that is given the number of another workspace's project finds nothing.
func In(ctx context.Context, workspace int64) context.Context {
	if workspace <= 0 {
		workspace = -1 // nobody's: finds nothing, rather than everything
	}
	return context.WithValue(ctx, scopeKey{}, workspace)
}

// scope is the workspace a context is limited to, 0: none.
func scope(ctx context.Context) int64 {
	id, _ := ctx.Value(scopeKey{}).(int64)
	return id
}

// home is where something new goes.
func home(ctx context.Context) int64 {
	if id := scope(ctx); id != 0 {
		return id
	}
	return FirstWorkspace
}

// inScope is the condition for a table with a workspace_id. It takes no argument: the number comes from In.
func inScope(ctx context.Context, column string) string {
	if id := scope(ctx); id != 0 {
		return fmt.Sprintf(" AND %s=%d", column, id)
	}
	return ""
}

// ofScope is the same for a table with a project_id.
func ofScope(ctx context.Context, column string) string {
	if id := scope(ctx); id != 0 {
		return fmt.Sprintf(" AND %s IN (SELECT id FROM projects WHERE workspace_id=%d)", column, id)
	}
	return ""
}

// busy is the SQL that counts what runs for a workspace now, mayRun whether it may start one more.
func busy(workspace string) string {
	return `((SELECT count(*) FROM scans rs JOIN projects rp ON rp.id=rs.project_id WHERE rs.status='running' AND rp.workspace_id=` + workspace + `)
 + (SELECT count(*) FROM audits ra WHERE ra.status='running' AND ra.workspace_id=` + workspace + `))`
}

func mayRun(workspace string) string {
	max := `(SELECT max_running FROM workspaces WHERE id=` + workspace + `)`
	return `(` + max + `=0 OR ` + busy(workspace) + `<` + max + `)`
}

// ErrWorkspaceFull is returned when as many audits wait as the workspace may have waiting. Scans need no such limit: of a
// project only one waits at a time.
var ErrWorkspaceFull = errors.New("too many audits of this workspace are waiting. Try again when some are done")

// room says whether one more audit may wait. Two at the same moment can both get in: the limit is there for hundreds.
func (s *Store) room(ctx context.Context, workspace int64) error {
	var full bool
	err := s.read.QueryRowContext(ctx, `SELECT max_waiting>0 AND max_waiting<=(SELECT count(*) FROM audits WHERE status='queued' AND public=0 AND workspace_id=w.id) FROM workspaces w WHERE id=?`, workspace).Scan(&full)
	if err == nil && full {
		return ErrWorkspaceFull
	}
	if err != nil {
		return err
	}
	a, err := s.Allowance(ctx, workspace, time.Now())
	if err == nil && a.Max > 0 && a.Left == 0 {
		return &ErrDayFull{a}
	}
	return err
}

const workspaceCols = `id, name, max_running, max_waiting, max_daily, created_at`

func scanWorkspace(row interface{ Scan(...any) error }) (*Workspace, error) {
	var w Workspace
	var at int64
	err := row.Scan(&w.ID, &w.Name, &w.MaxRunning, &w.MaxWaiting, &w.MaxDaily, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	w.CreatedAt = time.UnixMilli(at).UTC()
	return &w, err
}

func (s *Store) GetWorkspace(ctx context.Context, id int64) (*Workspace, error) {
	return scanWorkspace(s.read.QueryRowContext(ctx, `SELECT `+workspaceCols+` FROM workspaces WHERE id=?`, id))
}

func (s *Store) Workspaces(ctx context.Context) (out []Workspace, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+workspaceCols+` FROM workspaces ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

func (s *Store) CreateWorkspace(ctx context.Context, name string) (*Workspace, error) {
	return scanWorkspace(s.db.QueryRowContext(ctx, `INSERT INTO workspaces (name, created_at) VALUES (?,?) RETURNING `+workspaceCols, name, unix(time.Now())))
}

func (s *Store) SaveWorkspace(ctx context.Context, w *Workspace) error {
	res, err := s.db.ExecContext(ctx, `UPDATE workspaces SET name=?, max_running=?, max_waiting=?, max_daily=? WHERE id=?`, w.Name, w.MaxRunning, w.MaxWaiting, w.MaxDaily, w.ID)
	return oneRow(res, err)
}

func oneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// WorkspaceOf says whose something is.
func (s *Store) WorkspaceOf(ctx context.Context, kind string, id int64) (int64, error) {
	q := map[string]string{
		"projects":   `SELECT workspace_id FROM projects WHERE id=?`,
		"audits":     `SELECT workspace_id FROM audits WHERE id=?`,
		"scans":      `SELECT p.workspace_id FROM scans x JOIN projects p ON p.id=x.project_id WHERE x.id=?`,
		"recon-runs": `SELECT p.workspace_id FROM recon_runs x JOIN projects p ON p.id=x.project_id WHERE x.id=?`,
	}[kind]
	if q == "" {
		return 0, fmt.Errorf("nothing belongs to a workspace as %q", kind)
	}
	var w int64
	err := s.read.QueryRowContext(ctx, q, id).Scan(&w)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return w, err
}

// Names were unique on the whole server. That would tell one workspace what another calls its projects, so the table is
// written anew: SQLite cannot drop the rule. Numbers, rows and everything that points to them stay.
const nameOnce = "name TEXT NOT NULL UNIQUE"

func namesPerWorkspace(db *sql.DB) error {
	var ddl string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='projects'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(ddl, nameOnce) {
		if err := rewriteProjects(db, strings.Replace(ddl[strings.Index(ddl, "("):], nameOnce, "name TEXT NOT NULL", 1)); err != nil {
			return err
		}
	}
	_, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS projects_name ON projects(workspace_id, name);
CREATE INDEX IF NOT EXISTS audits_workspace ON audits(workspace_id, id)`)
	return err
}

func rewriteProjects(db *sql.DB, columns string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`CREATE TABLE projects_next ` + columns, `INSERT INTO projects_next SELECT * FROM projects`, `DROP TABLE projects`, `ALTER TABLE projects_next RENAME TO projects`} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	var table string
	switch err := tx.QueryRow(`SELECT "table" FROM pragma_foreign_key_check LIMIT 1`).Scan(&table); {
	case err == nil:
		return fmt.Errorf("rows of %s point to nothing", table)
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	return tx.Commit()
}

var (
	// ErrFirstWorkspace is returned for the workspace everything of the server falls back to.
	ErrFirstWorkspace = errors.New("the first workspace cannot be deleted. Rename it, or delete its projects")
	// ErrBusy is returned while something that runs would write into what is to be deleted.
	ErrBusy = errors.New("an audit of this workspace is still running. Try again when it is done")
)

// DeleteWorkspace ends the service for a client: its projects, audits, members, invitations, tokens, settings and history
// go. People who belong to no other workspace go too. Its files are removed by package tidy.
func (s *Store) DeleteWorkspace(ctx context.Context, id int64) error {
	if id == FirstWorkspace {
		return ErrFirstWorkspace
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var running int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM audits WHERE workspace_id=? AND status=?`, id, AuditRunning).Scan(&running); err != nil {
		return err
	}
	if running > 0 {
		return ErrBusy
	}
	for _, q := range []string{
		`DELETE FROM users WHERE id IN (SELECT user_id FROM memberships WHERE workspace_id=?1) AND NOT EXISTS (SELECT 1 FROM memberships m WHERE m.user_id=users.id AND m.workspace_id<>?1)`,
		`DELETE FROM audits WHERE workspace_id=?1`,
		`DELETE FROM projects WHERE workspace_id=?1`,
		`DELETE FROM settings WHERE key LIKE ?1||'/%'`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := oneRow(tx.ExecContext(ctx, `DELETE FROM workspaces WHERE id=?`, id)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.forget(ctx)
}
