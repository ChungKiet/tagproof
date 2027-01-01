package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// How many audits a workspace may start within 24 hours. What was started is noted apart from the audits, so that
// deleting one gives nothing back. An audit that failed does not count: that was no fault of whoever asked.

const allowanceSchema = `
CREATE TABLE IF NOT EXISTS audit_starts (
  audit_id     INTEGER PRIMARY KEY, -- no reference: it stays when the audit goes
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  at           INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_starts_workspace ON audit_starts(workspace_id, at);
`

const allowanceTime = 24 * time.Hour

// Allowance is what a workspace has left. Max 0: no limit.
type Allowance struct {
	Max, Left int
	Next      time.Time // when one more is free, if none is left
}

// ErrDayFull is returned when a workspace has started as many audits as it may within 24 hours.
type ErrDayFull struct{ Allowance }

func (e *ErrDayFull) Error() string {
	return fmt.Sprintf("all %d audits of 24 hours are used. The next one can start at %s", e.Max, e.Next.UTC().Format("2 January 15:04 UTC"))
}

func (s *Store) Allowance(ctx context.Context, workspace int64, now time.Time) (a Allowance, err error) {
	if err = s.read.QueryRowContext(ctx, `SELECT max_daily FROM workspaces WHERE id=?`, workspace).Scan(&a.Max); err != nil || a.Max == 0 {
		return a, err
	}
	// The newest ones, as many as are allowed: when all places are taken, the oldest of them is the next to be free.
	var used int
	var first sql.NullInt64
	err = s.read.QueryRowContext(ctx, `SELECT count(*), min(at) FROM (SELECT t.at FROM audit_starts t LEFT JOIN audits a ON a.id=t.audit_id
		WHERE t.workspace_id=? AND t.at>? AND coalesce(a.status,'')<>? ORDER BY t.at DESC LIMIT ?)`, workspace, unix(now.Add(-allowanceTime)), AuditError, a.Max).Scan(&used, &first)
	if a.Left = a.Max - used; a.Left == 0 {
		a.Next = time.UnixMilli(first.Int64).Add(allowanceTime)
	}
	return a, err
}

func (s *Store) noteStart(ctx context.Context, a *Audit) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO audit_starts (audit_id, workspace_id, at) VALUES (?,?,?)`, a.ID, a.WorkspaceID, unix(time.Now()))
	return err
}
