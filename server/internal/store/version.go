package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// Versions: what a project checked before, kept each time an edit, an upgrade or a restore replaces it, and who approved it.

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

const keepVersions = 50 // per project; approved ones are kept longer, up to four times as many

// PlanVersion is what a project checked until ReplacedAt.
type PlanVersion struct {
	ID       int64  `json:"id"`
	Version  int    `json:"version"`
	Journeys string `json:"journeys"`
	Plan     string `json:"plan"`
	// BaseURL, Devices and ServerEvents say something only when Complete is set: older versions of TagProof did not note them.
	Complete     bool       `json:"complete"`
	BaseURL      string     `json:"base_url,omitempty"`
	Devices      []string   `json:"devices,omitempty"`
	ServerEvents bool       `json:"server_events"`
	BaseAudit    int64      `json:"base_audit,omitempty"`
	Reason       string     `json:"reason"` // what replaced it: edit | upgrade | restore
	ReplacedAt   time.Time  `json:"replaced_at"`
	ApprovedAt   *time.Time `json:"approved_at,omitempty"`
	ApprovedBy   string     `json:"approved_by,omitempty"`
}

// SameChecks says that two states of a project check the same things. A form gives the lines other ends and the devices
// another order, and that is no change.
func (p *Project) SameChecks(o *Project) bool {
	text := func(s string) string {
		return strings.TrimRight(strings.TrimLeft(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), " \n")
	}
	devices := func(p *Project) []string { return slices.Sorted(slices.Values(p.Devices)) }
	return p.BaseURL == o.BaseURL && slices.Equal(devices(p), devices(o)) && text(p.Journeys) == text(o.Journeys) && text(p.Plan) == text(o.Plan) && (p.IngestToken != "") == (o.IngestToken != "")
}

// At is the project as it was in that version. What the version does not say, and whether server events are on, stays.
func (v *PlanVersion) At(p *Project) *Project {
	out := *p
	out.Journeys, out.Plan, out.BaseAudit = v.Journeys, v.Plan, v.BaseAudit
	if v.Complete {
		out.BaseURL, out.Devices = v.BaseURL, v.Devices
	}
	out.ApprovedAt, out.ApprovedBy = nil, ""
	if v.Complete && v.ServerEvents == (p.IngestToken != "") { // exactly what was approved
		out.ApprovedAt, out.ApprovedBy = v.ApprovedAt, v.ApprovedBy
	}
	return &out
}

func numberVersions(db *sql.DB) error {
	_, err := db.Exec(`UPDATE plan_versions SET version=(SELECT count(*) FROM plan_versions o WHERE o.project_id=plan_versions.project_id AND o.id<=plan_versions.id) WHERE version=0;
UPDATE projects SET version=1+(SELECT coalesce(max(version),0) FROM plan_versions v WHERE v.project_id=projects.id) WHERE version=0`)
	return err
}

func keepVersion(ctx context.Context, tx *sql.Tx, was *Project, reason string, at time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO plan_versions (project_id, version, base_url, devices, server_events, journeys, plan, base_audit, reason, replaced_at, approved_at, approved_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		was.ID, was.Version, was.BaseURL, strings.Join(was.Devices, ","), was.IngestToken != "", was.Journeys, was.Plan, was.BaseAudit, reason, unix(at), nullTime(was.ApprovedAt), was.ApprovedBy); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM plan_versions WHERE project_id=?1
  AND (approved_at IS NULL AND id NOT IN (SELECT id FROM plan_versions WHERE project_id=?1 ORDER BY id DESC LIMIT ?2)
    OR id NOT IN (SELECT id FROM plan_versions WHERE project_id=?1 ORDER BY id DESC LIMIT ?3))`, was.ID, keepVersions, 4*keepVersions)
	return err
}

// ApprovePlan records that somebody agreed to what the project checks. was is the project as they saw it.
func (s *Store) ApprovePlan(ctx context.Context, was *Project, by string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET approved_at=?, approved_by=? WHERE id=? AND version=?`, unix(time.Now()), by, was.ID, was.Version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrChanged
	}
	return nil
}

// ReplacePlan puts another version of what is checked in place and keeps the one there was. Of to it takes the site, the
// devices, both files, the audit they came from and the approval; nothing else of the project changes. was is the project
// as it was read: if it checks something else since, nothing is written.
func (s *Store) ReplacePlan(ctx context.Context, was, to *Project, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	journeys := markOrder(to.Journeys, to.Plan) // an old version can come back
	now := time.Now()
	if _, err := tx.ExecContext(ctx, dropPermission, was.ID, journeys, to.BaseURL); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE projects SET base_url=?, devices=?, journeys=?, plan=?, base_audit=?, updated_at=?, version=version+1, approved_at=?, approved_by=? WHERE id=? AND version=?`,
		to.BaseURL, strings.Join(to.Devices, ","), journeys, to.Plan, to.BaseAudit, unix(now), nullTime(to.ApprovedAt), to.ApprovedBy, was.ID, was.Version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrChanged
	}
	if err := keepVersion(ctx, tx, was, reason, now); err != nil {
		return err
	}
	return tx.Commit()
}

const versionCols = `id, version, base_url, devices, coalesce(server_events, 0), journeys, plan, base_audit, reason, replaced_at, approved_at, approved_by`

func scanVersion(row interface{ Scan(...any) error }) (*PlanVersion, error) {
	var v PlanVersion
	var at int64
	var site, devices sql.NullString
	var approved sql.NullInt64
	err := row.Scan(&v.ID, &v.Version, &site, &devices, &v.ServerEvents, &v.Journeys, &v.Plan, &v.BaseAudit, &v.Reason, &at, &approved, &v.ApprovedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	v.ReplacedAt, v.ApprovedAt = time.UnixMilli(at).UTC(), fromUnix(approved)
	if v.Complete, v.BaseURL = site.Valid, site.String; devices.String != "" {
		v.Devices = strings.Split(devices.String, ",")
	}
	return &v, err
}

// PlanVersions lists the earlier files of a project, newest first.
func (s *Store) PlanVersions(ctx context.Context, projectID int64, limit int) ([]PlanVersion, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+versionCols+` FROM plan_versions WHERE project_id=? ORDER BY id DESC LIMIT ?`, projectID, limit)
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
	return scanVersion(s.read.QueryRowContext(ctx, `SELECT `+versionCols+` FROM plan_versions WHERE project_id=? AND id=?`, projectID, id))
}

// LastApproved is the newest earlier version that somebody approved.
func (s *Store) LastApproved(ctx context.Context, projectID int64) (*PlanVersion, error) {
	return scanVersion(s.read.QueryRowContext(ctx, `SELECT `+versionCols+` FROM plan_versions WHERE project_id=? AND approved_at IS NOT NULL ORDER BY id DESC LIMIT 1`, projectID))
}

// VersionNumber finds an earlier version by its number.
func (s *Store) VersionNumber(ctx context.Context, projectID int64, version int) (*PlanVersion, error) {
	return scanVersion(s.read.QueryRowContext(ctx, `SELECT `+versionCols+` FROM plan_versions WHERE project_id=? AND version=?`, projectID, version))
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
	a, err = scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, queued_at, for_project, product, workspace_id) SELECT ?1,?2,?3,id,?5,workspace_id FROM projects WHERE id=?4 RETURNING `+auditCols, url, AuditQueued, unix(time.Now()), projectID, product))
	return a, err == nil, err
}

// UpgradeAudit is the last audit that looked for new checks for a project.
func (s *Store) UpgradeAudit(ctx context.Context, projectID int64) (*Audit, error) {
	return scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE for_project=? ORDER BY id DESC LIMIT 1`, projectID))
}

// DropUpgrade forgets the proposals for a project. The audits stay in the list, as audits of their own.
func (s *Store) DropUpgrade(ctx context.Context, projectID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET for_project=NULL WHERE for_project=? AND id != (SELECT base_audit FROM projects WHERE id=?)`, projectID, projectID)
	return err
}

// FirstAudit is the audit a project was made from.
func (s *Store) FirstAudit(ctx context.Context, projectID int64) (*Audit, error) {
	return scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE project_id=? ORDER BY id LIMIT 1`, projectID))
}
