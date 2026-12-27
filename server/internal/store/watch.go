package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// What is live on a watched site (GTM container versions, Shopify theme). See package watch.

const watchSchema = `
CREATE TABLE IF NOT EXISTS watches (
  project_id INTEGER PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  state      TEXT NOT NULL,
  next_at    INTEGER NOT NULL
);
`

// LiveItem is one thing that can change: a container version or a theme.
type LiveItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Watch is what the last checks saw.
type Watch struct {
	Site       string              `json:"site"`
	Live       map[string]LiveItem `json:"live,omitempty"`    // by container id, or "theme"
	Pending    map[string]LiveItem `json:"pending,omitempty"` // new values seen once
	CheckedAt  *time.Time          `json:"checked_at,omitempty"`
	Message    string              `json:"message,omitempty"` // why the last check saw nothing
	LastChange string              `json:"last_change,omitempty"`
	ChangedAt  *time.Time          `json:"changed_at,omitempty"`
	ScanID     int64               `json:"scan_id,omitempty"` // the scan started for the last change
	NextAt     time.Time           `json:"next_at"`
}

// DueWatches returns the projects whose site has to be looked at.
func (s *Store) DueWatches(ctx context.Context, now time.Time) ([]Project, error) {
	return s.projects(ctx, `SELECT `+projectCols+` FROM projects WHERE watch_changes=1 AND paused_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM watches w WHERE w.project_id=projects.id AND w.next_at > ?) ORDER BY id`, unix(now))
}

func (s *Store) GetWatch(ctx context.Context, projectID int64) (*Watch, error) {
	var raw string
	err := s.read.QueryRowContext(ctx, `SELECT state FROM watches WHERE project_id=?`, projectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var w Watch
	return &w, json.Unmarshal([]byte(raw), &w)
}

// SaveWatch keeps the state, unless watching was turned off while the site was being read.
func (s *Store) SaveWatch(ctx context.Context, projectID int64, w *Watch) error {
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO watches (project_id, state, next_at)
		SELECT id, ?, ? FROM projects WHERE id=? AND watch_changes=1
		ON CONFLICT (project_id) DO UPDATE SET state=excluded.state, next_at=excluded.next_at`, string(raw), unix(w.NextAt), projectID)
	return err
}

// SetWatch turns watching on or off. Off forgets what was live, so turning it on later starts fresh.
func (s *Store) SetWatch(ctx context.Context, projectID int64, on bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET watch_changes=? WHERE id=?`, on, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return s.forgetWatch(ctx, projectID, on)
}

func (s *Store) forgetWatch(ctx context.Context, projectID int64, on bool) error {
	if on {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM watches WHERE project_id=?`, projectID)
	return err
}
