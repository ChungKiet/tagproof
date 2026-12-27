package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

// Deleting: what belongs to a project goes with it, what is older than agreed goes by itself, and a number is never
// given out twice. Files are named after these numbers, and old links and alerts carry them: a new project must not
// find the files of a deleted one, and an old link must not open the scan of somebody else.

const goneSchema = `
CREATE TABLE IF NOT EXISTS last_ids (name TEXT PRIMARY KEY, id INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS projects_gone AFTER DELETE ON projects BEGIN
  INSERT INTO last_ids VALUES ('projects', OLD.id) ON CONFLICT(name) DO UPDATE SET id=max(id, excluded.id); END;
CREATE TRIGGER IF NOT EXISTS scans_gone AFTER DELETE ON scans BEGIN
  INSERT INTO last_ids VALUES ('scans', OLD.id) ON CONFLICT(name) DO UPDATE SET id=max(id, excluded.id); END;
CREATE TRIGGER IF NOT EXISTS recon_runs_gone AFTER DELETE ON recon_runs BEGIN
  INSERT INTO last_ids VALUES ('recon_runs', OLD.id) ON CONFLICT(name) DO UPDATE SET id=max(id, excluded.id); END;
`

// newID is the SQL for the next number of a table, larger than any it ever had.
func newID(table string) string {
	return `(SELECT 1 + max(coalesce((SELECT max(id) FROM ` + table + `), 0), coalesce((SELECT id FROM last_ids WHERE name='` + table + `'), 0)))`
}

// DeleteProject removes a project with its scans, reconciliations, settings and history. With audits, the audits it was
// made from and upgraded with go too; otherwise they stay in the list of audits. Its files are removed by package tidy.
func (s *Store) DeleteProject(ctx context.Context, id int64, audits bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if audits {
		// One that runs now stops being the project's, and is deleted by hand or by age.
		if _, err := tx.ExecContext(ctx, `DELETE FROM audits WHERE (project_id=?1 OR for_project=?1) AND status != ?2`+inScope(ctx, "workspace_id"), id, AuditRunning); err != nil {
			return err
		}
	}
	var shops []string
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT account FROM connections WHERE project_id=? AND via='install'`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var shop string
		if err := rows.Scan(&shop); err != nil {
			rows.Close()
			return err
		}
		shops = append(shops, shop)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id=?`+inScope(ctx, "workspace_id"), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	for _, shop := range shops { // the key of the shop goes with the last project that used it
		if _, err := tx.ExecContext(ctx, unusedShops+` AND shop=?`, math.MaxInt64, math.MaxInt64, shop); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.forget(ctx)
}

// DeleteBefore removes the results of everything that ended before the given time: scans, reconciliations and audits.
// Projects and their settings stay.
func (s *Store) DeleteBefore(ctx context.Context, before time.Time) (int64, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM run_log WHERE started_at < ? AND end <> ''`, unix(before)); err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM activity WHERE at < ?`, unix(before)); err != nil {
		return 0, err
	}
	var n int64
	for _, q := range []string{
		`DELETE FROM scans WHERE finished_at < ?`,
		`DELETE FROM incidents WHERE coalesce(end_at, last_at) < ?`,
		`DELETE FROM deliveries WHERE coalesce(end_at, created_at) < ?`,
		`DELETE FROM recon_runs WHERE finished_at < ?`,
		`DELETE FROM source_days WHERE to_at < ?`,
		`DELETE FROM audits WHERE finished_at < ? AND status IN ('done','error')`,
	} {
		res, err := s.db.ExecContext(ctx, q, unix(before))
		if err != nil {
			return n, err
		}
		rows, _ := res.RowsAffected()
		n += rows
	}
	if n == 0 {
		return 0, nil
	}
	return n, s.forget(ctx)
}

// forget empties the write-ahead log, which still holds what was just deleted. The database itself overwrites deleted
// rows (secure_delete).
func (s *Store) forget(ctx context.Context) error {
	var busy, pages, moved int
	// Waits up to five seconds for pages that are being read. If somebody reads for ever, it is emptied the next time.
	return s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &pages, &moved)
}

// Has says which numbers a table still holds.
func (s *Store) Has(ctx context.Context, table string) (map[int64]bool, error) {
	switch table {
	case "projects", "scans", "recon_runs", "audits", "workspaces":
	default:
		return nil, fmt.Errorf("no table %q", table)
	}
	rows, err := s.read.QueryContext(ctx, `SELECT id FROM `+table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ErrInUse is returned when another server works in the data directory.
var ErrInUse = errors.New("another tagproof-server is using this data directory; give each server its own with -data")

// Lock keeps a data directory for this process until the returned function is called or the process ends. Two servers
// in one directory would mix the data of two clients and stop each other's scans.
func Lock(dir string) (release func(), err error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(3000)", filepath.Join(dir, "server.lock")))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`BEGIN EXCLUSIVE`); err != nil {
		db.Close()
		return nil, fmt.Errorf("%w (%s: %v)", ErrInUse, dir, err)
	}
	return func() { db.Close() }, nil
}
