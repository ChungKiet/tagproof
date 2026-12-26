package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Earlier journeys and plans of a project, kept each time an upgrade or a restore replaces them.

const versionSchema = `
CREATE TABLE IF NOT EXISTS plan_versions (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  journeys    TEXT NOT NULL,
  plan        TEXT NOT NULL,
  base_audit  INTEGER NOT NULL DEFAULT 0,
  reason      TEXT NOT NULL,
  replaced_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS plan_versions_project ON plan_versions(project_id, id);
`

// ErrChanged is returned when the files are no longer the ones that were looked at.
var ErrChanged = errors.New("the plan was changed in the meantime")

const keepVersions = 50 // per project

// PlanVersion is what a project checked until ReplacedAt.
type PlanVersion struct {
	ID         int64     `json:"id"`
	Journeys   string    `json:"journeys"`
	Plan       string    `json:"plan"`
	BaseAudit  int64     `json:"base_audit,omitempty"`
	Reason     string    `json:"reason"` // what replaced it: upgrade | restore
	ReplacedAt time.Time `json:"replaced_at"`
}

// ReplacePlan puts other journeys and another plan in place and keeps the ones there were. Nothing else of the project
// changes. was is the project as it was read: if its files have changed since, nothing is written.
func (s *Store) ReplacePlan(ctx context.Context, was *Project, journeys, plan string, baseAudit int64, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	journeys = markOrder(journeys, plan) // an old version can come back
	now := unix(time.Now())
	if _, err := tx.ExecContext(ctx, dropPermission, was.ID, journeys, was.BaseURL); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE projects SET journeys=?, plan=?, base_audit=?, updated_at=? WHERE id=? AND journeys=? AND plan=?`,
		journeys, plan, baseAudit, now, was.ID, was.Journeys, was.Plan)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrChanged
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO plan_versions (project_id, journeys, plan, base_audit, reason, replaced_at) VALUES (?,?,?,?,?,?)`,
		was.ID, was.Journeys, was.Plan, was.BaseAudit, reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM plan_versions WHERE project_id=? AND id NOT IN (SELECT id FROM plan_versions WHERE project_id=? ORDER BY id DESC LIMIT ?)`, was.ID, was.ID, keepVersions); err != nil {
		return err
	}
	return tx.Commit()
}

const versionCols = `id, journeys, plan, base_audit, reason, replaced_at`

func scanVersion(row interface{ Scan(...any) error }) (*PlanVersion, error) {
	var v PlanVersion
	var at int64
	err := row.Scan(&v.ID, &v.Journeys, &v.Plan, &v.BaseAudit, &v.Reason, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	v.ReplacedAt = time.UnixMilli(at).UTC()
	return &v, err
}

// PlanVersions lists the earlier files of a project, newest first.
func (s *Store) PlanVersions(ctx context.Context, projectID int64, limit int) ([]PlanVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+versionCols+` FROM plan_versions WHERE project_id=? ORDER BY id DESC LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanVersion{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func (s *Store) PlanVersion(ctx context.Context, projectID, id int64) (*PlanVersion, error) {
	return scanVersion(s.db.QueryRowContext(ctx, `SELECT `+versionCols+` FROM plan_versions WHERE project_id=? AND id=?`, projectID, id))
}

// EnqueueUpgradeAudit queues an audit that looks for new checks for a project. One that is under way is returned instead.
func (s *Store) EnqueueUpgradeAudit(ctx context.Context, projectID int64, url, product string) (*Audit, bool, error) {
	a, err := s.UpgradeAudit(ctx, projectID)
	if err == nil && a.Active() {
		return a, false, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	a, err = scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, queued_at, for_project, product) VALUES (?,?,?,?,?) RETURNING `+auditCols, url, AuditQueued, unix(time.Now()), projectID, product))
	return a, err == nil, err
}

// UpgradeAudit is the last audit that looked for new checks for a project.
func (s *Store) UpgradeAudit(ctx context.Context, projectID int64) (*Audit, error) {
	return scanAudit(s.db.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE for_project=? ORDER BY id DESC LIMIT 1`, projectID))
}

// DropUpgrade forgets the proposals for a project. The audits stay in the list, as audits of their own.
func (s *Store) DropUpgrade(ctx context.Context, projectID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET for_project=NULL WHERE for_project=? AND id != (SELECT base_audit FROM projects WHERE id=?)`, projectID, projectID)
	return err
}

// FirstAudit is the audit a project was made from.
func (s *Store) FirstAudit(ctx context.Context, projectID int64) (*Audit, error) {
	return scanAudit(s.db.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE project_id=? ORDER BY id LIMIT 1`, projectID))
}
