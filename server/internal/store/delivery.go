package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Messages wait here until they are accepted by whoever receives them. What a scan found and that somebody still has to
// be told about it are stored together, so a stop of the server between the two loses nothing. There is one row for each
// recipient: one that fails holds up nobody else.

const (
	DeliveryQueued  = "queued"
	DeliverySending = "sending"
	DeliverySent    = "sent"    // accepted by the mail server or the webhook; nobody knows whether it was read
	DeliveryFailed  = "failed"  // given up after the last try
	DeliveryDropped = "dropped" // the recipient was taken off the project before it went out
)

// Sources of a message; with the number behind it, each tells a recipient once.
const (
	FromScan  = "scan"
	FromRecon = "recon"
	FromTest  = "test"
)

type Delivery struct {
	ID        int64      `json:"id"`
	ProjectID int64      `json:"project_id"`
	Source    string     `json:"source"` // "scan:12"
	Kind      string     `json:"kind"`   // of the alert.Event
	Target    string     `json:"-"`      // a webhook address is a secret
	State     string     `json:"state"`
	Attempts  int        `json:"attempts"`
	Error     string     `json:"error,omitempty"` // of the last try
	CreatedAt time.Time  `json:"created_at"`
	NextAt    *time.Time `json:"next_at,omitempty"`
	EndAt     *time.Time `json:"end_at,omitempty"` // accepted, given up or dropped
	// Token is the same on every try, so that a receiver can tell a repeated message from a new one.
	Token string `json:"token"`
	Body  []byte `json:"-"` // the alert.Event as JSON
}

const deliverySchema = `
CREATE TABLE IF NOT EXISTS deliveries (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  source     TEXT NOT NULL,
  kind       TEXT NOT NULL,
  target     TEXT NOT NULL,
  state      TEXT NOT NULL,
  attempts   INTEGER NOT NULL DEFAULT 0,
  error      TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  next_at    INTEGER,
  end_at     INTEGER,
  token      TEXT NOT NULL,
  body       BLOB NOT NULL,
  UNIQUE (project_id, source, target)
);
CREATE TABLE IF NOT EXISTS stop_links ( -- what is in each email, so that its reader can end them
  token      TEXT PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  email      TEXT NOT NULL,
  UNIQUE (project_id, email)
);
CREATE INDEX IF NOT EXISTS deliveries_due ON deliveries(state, next_at);
`

const deliveryCols = `id, project_id, source, kind, target, state, attempts, error, created_at, next_at, end_at, token, body`

func scanDelivery(row interface{ Scan(...any) error }) (*Delivery, error) {
	var d Delivery
	var created int64
	var next, end sql.NullInt64
	err := row.Scan(&d.ID, &d.ProjectID, &d.Source, &d.Kind, &d.Target, &d.State, &d.Attempts, &d.Error, &created, &next, &end, &d.Token, &d.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.CreatedAt, d.NextAt, d.EndAt = time.UnixMilli(created).UTC(), fromUnix(next), fromUnix(end)
	return &d, nil
}

func toldTable(source string) (string, error) {
	switch source {
	case FromScan:
		return "scans", nil
	case FromRecon:
		return "recon_runs", nil
	}
	return "", fmt.Errorf("no source %q", source)
}

// Untold lists the finished scans (or reconciliations) nobody has thought about telling yet, oldest first.
func (s *Store) Untold(ctx context.Context, source string) ([]int64, error) {
	table, err := toldTable(source)
	if err != nil {
		return nil, err
	}
	rows, err := s.read.QueryContext(ctx, `SELECT id FROM `+table+` WHERE told=0 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Tell queues what a finished scan or reconciliation has to say, for each of the targets, and marks it as dealt with.
// Without an event nothing is worth a message. Doing it twice sends nothing twice.
func (s *Store) Tell(ctx context.Context, source string, id, projectID int64, kind string, event any, targets []string) error {
	table, err := toldTable(source)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if event != nil {
		if err := queue(ctx, tx, projectID, fmt.Sprintf("%s:%d", source, id), kind, event, targets); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET told=1 WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func queue(ctx context.Context, tx *sql.Tx, projectID int64, source, kind string, event any, targets []string) error {
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	now := unix(time.Now())
	for _, to := range targets {
		// One that waits for its next try goes first, and there is a reason to try now.
		if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET next_at=? WHERE project_id=? AND target=? AND state=? AND next_at>?`, now, projectID, to, DeliveryQueued, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries (project_id, source, kind, target, state, created_at, next_at, token, body) VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
			projectID, source, kind, to, DeliveryQueued, now, now, NewToken(), body); err != nil {
			return err
		}
	}
	return nil
}

// Test queues a test message for each of the targets that has none on its way.
func (s *Store) Test(ctx context.Context, projectID int64, event any, targets []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var free []string
	for _, to := range targets {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM deliveries WHERE project_id=? AND target=? AND kind=? AND state IN ('queued','sending')`, projectID, to, FromTest).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			free = append(free, to)
		}
	}
	if err := queue(ctx, tx, projectID, FromTest+":"+NewToken()[:12], FromTest, event, free); err != nil {
		return err
	}
	return tx.Commit()
}

// ClaimDelivery takes the next message that is due. Messages to one recipient keep their order: "fixed" must not arrive
// before "broken". Only a test does not wait for the others: somebody is looking.
func (s *Store) ClaimDelivery(ctx context.Context, now time.Time) (*Delivery, error) {
	return scanDelivery(s.db.QueryRowContext(ctx, `UPDATE deliveries SET state='sending', attempts=attempts+1 WHERE id=(
		SELECT d.id FROM deliveries d WHERE d.state='queued' AND d.next_at<=? AND (d.kind='test' OR NOT EXISTS (
			SELECT 1 FROM deliveries o WHERE o.project_id=d.project_id AND o.target=d.target AND o.id<d.id AND o.kind<>'test' AND o.state IN ('queued','sending')))
		ORDER BY d.next_at, d.id LIMIT 1) RETURNING `+deliveryCols, unix(now)))
}

// EndDelivery records that a message was accepted, given up or dropped.
func (s *Store) EndDelivery(ctx context.Context, id int64, state, why string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deliveries SET state=?, error=?, next_at=NULL, end_at=? WHERE id=? AND state='sending'`, state, why, unix(time.Now()), id)
	return err
}

// RetryDelivery puts a message back that did not go through.
func (s *Store) RetryDelivery(ctx context.Context, id int64, why string, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deliveries SET state='queued', error=?, next_at=? WHERE id=? AND state='sending'`, why, unix(next), id)
	return err
}

// RecoverDeliveries puts back what was being sent when the server stopped. Nobody knows whether it arrived: a message
// that comes twice, with the same token, is better than one that never comes.
func (s *Store) RecoverDeliveries(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE deliveries SET state='queued', next_at=?, error='the server stopped while it was being sent' WHERE state='sending'`, unix(time.Now()))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Resend starts again with a message that was given up. ErrNotFound: there is no such message, or it is under way.
func (s *Store) Resend(ctx context.Context, projectID, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE deliveries SET state='queued', attempts=0, next_at=?, end_at=NULL WHERE id=? AND project_id=? AND state='failed'`, unix(time.Now()), id, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Deliveries lists the messages of a project, newest first.
func (s *Store) Deliveries(ctx context.Context, projectID int64, limit int) ([]Delivery, error) {
	return s.deliveries(ctx, `SELECT `+deliveryCols+` FROM deliveries WHERE project_id=? ORDER BY id DESC LIMIT ?`, projectID, limit)
}

// LastDeliveries is the newest message to each of the targets.
func (s *Store) LastDeliveries(ctx context.Context, projectID int64, targets []string) ([]Delivery, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	args := []any{projectID}
	for _, t := range targets {
		args = append(args, t)
	}
	return s.deliveries(ctx, `SELECT `+deliveryCols+` FROM deliveries WHERE id IN (SELECT max(id) FROM deliveries WHERE project_id=? AND state<>'dropped' AND target IN (?`+strings.Repeat(",?", len(targets)-1)+`) GROUP BY target) ORDER BY id`, args...)
}

func (s *Store) deliveries(ctx context.Context, q string, args ...any) ([]Delivery, error) {
	rows, err := s.read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// StopLink is the secret in the emails of a project to one address, with which its reader can end them.
func (s *Store) StopLink(ctx context.Context, projectID int64, email string) (token string, err error) {
	email = strings.ToLower(email)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO stop_links (token, project_id, email) VALUES (?,?,?) ON CONFLICT DO NOTHING`, NewToken(), projectID, email); err != nil {
		return "", err
	}
	err = s.read.QueryRowContext(ctx, `SELECT token FROM stop_links WHERE project_id=? AND email=?`, projectID, email).Scan(&token)
	return token, err
}

// StopLinkOf finds the project and the address behind the secret of an email.
func (s *Store) StopLinkOf(ctx context.Context, token string) (p *Project, email string, err error) {
	var id int64
	err = s.read.QueryRowContext(ctx, `SELECT project_id, email FROM stop_links WHERE token=?`, token).Scan(&id, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	p, err = s.GetProject(ctx, id)
	return p, email, err
}

// StopAlerts ends the messages of a project to an address, or lets them go out again, on the word of its owner.
func (s *Store) StopAlerts(ctx context.Context, projectID int64, email string, stop bool) error {
	email = strings.ToLower(email)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var was string
	err = tx.QueryRowContext(ctx, `SELECT alert_stopped FROM projects WHERE id=?`, projectID).Scan(&was)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	list := slices.DeleteFunc(strings.Split(was, ", "), func(a string) bool { return a == "" || a == email })
	if stop {
		list = append(list, email)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET alert_stopped=? WHERE id=?`, strings.Join(list, ", "), projectID); err != nil {
		return err
	}
	return tx.Commit()
}
