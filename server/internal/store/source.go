package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// Connections load orders and purchases from the shop and from GA4 themselves. A day is stored whole or not at all, so
// it is always known which days are there: that is the checkpoint of a source.

const sourceSchema = `
CREATE TABLE IF NOT EXISTS connections (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  slot TEXT NOT NULL,              -- the source it fills: orders | tracked-ga4
  draft INTEGER NOT NULL,          -- 1: checked, but nobody has said yet that it is the right shop
  kind TEXT NOT NULL,              -- shopify | ga4
  account TEXT NOT NULL,           -- the address of the shop, the number of the property
  secret BLOB NOT NULL,            -- sealed, see package vault
  name TEXT NOT NULL DEFAULT '',
  zone TEXT NOT NULL DEFAULT '',
  currency TEXT NOT NULL DEFAULT '',
  reach INTEGER NOT NULL DEFAULT 0, -- days back it may read; 0: all
  extra TEXT NOT NULL DEFAULT '',   -- rights it has and does not need
  recent INTEGER NOT NULL DEFAULT 0, -- orders or purchases of the last 7 days when it was checked
  state TEXT NOT NULL DEFAULT '',   -- '' not tried yet | ok | why the last load ended early
  message TEXT NOT NULL DEFAULT '',
  fails INTEGER NOT NULL DEFAULT 0,
  asked INTEGER NOT NULL DEFAULT 0, -- a person asked for the next load
  created_at INTEGER NOT NULL,
  running_at INTEGER,
  tried_at INTEGER,
  done_at INTEGER,    -- the last load that got everything it wanted
  next_at INTEGER,
  changes_at INTEGER, -- orders changed before then are known
  UNIQUE (project_id, slot, draft)
);
CREATE TABLE IF NOT EXISTS source_days (
  connection_id INTEGER NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  day TEXT NOT NULL,          -- in the time zone of the source
  from_at INTEGER NOT NULL,
  to_at INTEGER NOT NULL,
  loaded_at INTEGER,          -- NULL: could not be loaded, the note says why
  count INTEGER NOT NULL DEFAULT 0,
  incomplete TEXT NOT NULL DEFAULT '', -- why rows may be missing although the source answered
  stale INTEGER NOT NULL DEFAULT 0,    -- something in it changed since
  note TEXT NOT NULL DEFAULT '',       -- why it was not loaded (again)
  pages BLOB,                          -- the answers, compressed
  PRIMARY KEY (connection_id, day)
) WITHOUT ROWID;
`

type Connection struct {
	ID        int64
	ProjectID int64
	Slot      string
	Draft     bool
	Kind      string
	Via       string // how it got its key: ViaKey, ViaGoogle, ViaInstall
	Account   string
	Secret    []byte // sealed
	Name      string
	Zone      string
	Currency  string
	Reach     int
	Extra     string
	Recent    int
	State     string
	Message   string
	Fails     int
	Asked     bool
	CreatedAt time.Time
	RunningAt *time.Time
	TriedAt   *time.Time
	DoneAt    *time.Time
	NextAt    *time.Time
	ChangesAt *time.Time
}

const (
	KindShopify = "shopify"
	KindGA4     = "ga4"
	SourceOK    = "ok"
)

// SourceDay is what is known of one day of a source.
type SourceDay struct {
	Day        string
	From, To   time.Time
	LoadedAt   *time.Time
	Count      int
	Incomplete string
	Stale      bool
	Note       string
	Pages      []byte // only from LoadedDays
}

const connCols = `id, project_id, slot, draft, kind, via, account, secret, name, zone, currency, reach, extra, recent, state, message, fails, asked, created_at, running_at, tried_at, done_at, next_at, changes_at`

func scanConnection(row interface{ Scan(...any) error }) (*Connection, error) {
	var c Connection
	var created int64
	var running, tried, done, next, changes sql.NullInt64
	err := row.Scan(&c.ID, &c.ProjectID, &c.Slot, &c.Draft, &c.Kind, &c.Via, &c.Account, &c.Secret, &c.Name, &c.Zone, &c.Currency, &c.Reach, &c.Extra, &c.Recent,
		&c.State, &c.Message, &c.Fails, &c.Asked, &created, &running, &tried, &done, &next, &changes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.CreatedAt = time.UnixMilli(created).UTC()
	c.RunningAt, c.TriedAt, c.DoneAt, c.NextAt, c.ChangesAt = fromUnix(running), fromUnix(tried), fromUnix(done), fromUnix(next), fromUnix(changes)
	return &c, nil
}

// Connection finds the connection of a source, or the draft of one.
func (s *Store) Connection(ctx context.Context, projectID int64, slot string, draft bool) (*Connection, error) {
	return scanConnection(s.read.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE project_id=? AND slot=? AND draft=?`, projectID, slot, draft))
}

func (s *Store) connections(ctx context.Context, where string, args ...any) ([]Connection, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+connCols+` FROM connections WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Connection
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// Connections of a project, without drafts.
func (s *Store) Connections(ctx context.Context, projectID int64) ([]Connection, error) {
	return s.connections(ctx, `project_id=? AND draft=0 ORDER BY slot`, projectID)
}

// DueConnections are those whose next load has come, the longest waiting first. A paused project loads only on request.
func (s *Store) DueConnections(ctx context.Context, now time.Time) ([]Connection, error) {
	return s.connections(ctx, `draft=0 AND running_at IS NULL AND next_at <= ? AND (asked=1 OR project_id IN (SELECT id FROM projects WHERE paused_at IS NULL)) ORDER BY asked DESC, next_at, id`, unix(now))
}

// SaveDraft keeps a connection that was checked until somebody confirms it. It replaces an earlier draft.
func (s *Store) SaveDraft(ctx context.Context, c *Connection) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE project_id=? AND slot=? AND draft=1`, c.ProjectID, c.Slot); err != nil {
		return err
	}
	c.CreatedAt, c.Draft = time.Now().UTC(), true
	res, err := tx.ExecContext(ctx, `INSERT INTO connections (project_id, slot, draft, kind, via, account, secret, name, zone, currency, reach, extra, recent, created_at) VALUES (?,?,1,?,?,?,?,?,?,?,?,?,?,?)`,
		c.ProjectID, c.Slot, c.Kind, c.Via, c.Account, c.Secret, c.Name, c.Zone, c.Currency, c.Reach, c.Extra, c.Recent, unix(c.CreatedAt))
	if err != nil {
		return err
	}
	if c.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	return tx.Commit()
}

// ConfirmDraft puts a draft into use. A new key for the same account goes on with the days that are there; another
// account begins anew, so that the orders of two shops never mix.
func (s *Store) ConfirmDraft(ctx context.Context, projectID int64, slot string, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	d, err := scanConnection(tx.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE id=? AND project_id=? AND slot=? AND draft=1`, id, projectID, slot))
	if err != nil {
		return err
	}
	now := unix(time.Now())
	if d.Via == ViaInstall {
		if _, err := tx.ExecContext(ctx, `INSERT INTO shop_projects (shop, project_id) VALUES (?,?) ON CONFLICT DO NOTHING`, d.Account, projectID); err != nil {
			return err
		}
	}
	old, err := scanConnection(tx.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE project_id=? AND slot=? AND draft=0`, projectID, slot))
	switch {
	case err == nil && old.Kind == d.Kind && old.Account == d.Account && old.Zone == d.Zone:
		if _, err := tx.ExecContext(ctx, `UPDATE connections SET secret=?, via=?, name=?, currency=?, reach=?, extra=?, recent=?, state='', message='', fails=0, asked=1, next_at=? WHERE id=?`,
			d.Secret, d.Via, d.Name, d.Currency, d.Reach, d.Extra, d.Recent, now, old.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id=?`, d.ID); err != nil {
			return err
		}
		return tx.Commit()
	case err == nil:
		if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id=?`, old.ID); err != nil {
			return err
		}
	case !errors.Is(err, ErrNotFound):
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE connections SET draft=0, asked=1, next_at=? WHERE id=?`, now, d.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// DropConnection forgets a connection with its key and all that was loaded through it.
func (s *Store) DropConnection(ctx context.Context, projectID int64, slot string, draft bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind, via, account string
	err = tx.QueryRowContext(ctx, `DELETE FROM connections WHERE project_id=? AND slot=? AND draft=? RETURNING kind, via, account`, projectID, slot, draft).Scan(&kind, &via, &account)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind == KindShopify && via == ViaInstall {
		if _, err := tx.ExecContext(ctx, unusedShops+` AND shop=?`, math.MaxInt64, math.MaxInt64, account); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.forget(ctx)
}

// DropDrafts forgets the keys of connections that nobody confirmed.
func (s *Store) DropDrafts(ctx context.Context, before time.Time) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM connections WHERE draft=1 AND created_at < ?`, unix(before))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	return s.forget(ctx)
}

// AskConnection lets the next load begin at once.
func (s *Store) AskConnection(ctx context.Context, projectID int64, slot string) error {
	return s.AskConnectionAt(ctx, projectID, slot, time.Now())
}

// AskConnectionAt uses the same clock as the caller that polls DueConnections.
func (s *Store) AskConnectionAt(ctx context.Context, projectID int64, slot string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE connections SET asked=1, next_at=? WHERE project_id=? AND slot=? AND draft=0`, unix(at), projectID, slot)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RestConnection stops the loads of a connection that nothing uses, until a person asks for one.
func (s *Store) RestConnection(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE connections SET asked=0, next_at=NULL WHERE id=?`, id)
	return err
}

// BeginLoad notes that a load runs. It is false if one runs already. A request that comes while it runs is kept for
// afterwards.
func (s *Store) BeginLoad(ctx context.Context, id int64, at time.Time) (mine bool, err error) {
	res, err := s.db.ExecContext(ctx, `UPDATE connections SET running_at=?, asked=0 WHERE id=? AND running_at IS NULL`, unix(at), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// EndLoad notes how a load ended and when the next one comes; nil: when a person asks for it.
func (s *Store) EndLoad(ctx context.Context, c *Connection) error {
	_, err := s.db.ExecContext(ctx, `UPDATE connections SET running_at=NULL, tried_at=?, done_at=?, state=?, message=?, fails=?, next_at=CASE WHEN asked=1 THEN next_at ELSE ? END WHERE id=?`,
		nullTime(c.TriedAt), nullTime(c.DoneAt), c.State, c.Message, c.Fails, nullTime(c.NextAt), c.ID)
	return err
}

// RecoverLoads clears the marks of loads that a stopped server left behind. They go on where they were.
func (s *Store) RecoverLoads(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE connections SET running_at=NULL WHERE running_at IS NOT NULL`)
	return err
}

// SetSourceZone notes what a source says about itself. In another time zone its days begin at another hour, so the days
// that are there are forgotten.
func (s *Store) SetSourceZone(ctx context.Context, c *Connection, zone string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if zone != c.Zone {
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_days WHERE connection_id=?`, c.ID); err != nil {
			return err
		}
		c.ChangesAt = nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE connections SET name=?, zone=?, currency=?, reach=?, extra=?, changes_at=? WHERE id=?`,
		c.Name, zone, c.Currency, c.Reach, c.Extra, nullTime(c.ChangesAt), c.ID); err != nil {
		return err
	}
	c.Zone = zone
	return tx.Commit()
}

// EndOfSource notes how far back a source goes, and forgets the notes about days from there on that were never loaded:
// nobody waits for them.
func (s *Store) EndOfSource(ctx context.Context, c *Connection, day string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE connections SET reach=? WHERE id=?`, c.Reach, c.ID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM source_days WHERE connection_id=? AND day<=? AND loaded_at IS NULL`, c.ID, day)
	return err
}

// SaveDay replaces one day, whole.
func (s *Store) SaveDay(ctx context.Context, id int64, d SourceDay) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO source_days (connection_id, day, from_at, to_at, loaded_at, count, incomplete, pages) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(connection_id, day) DO UPDATE SET from_at=excluded.from_at, to_at=excluded.to_at, loaded_at=excluded.loaded_at, count=excluded.count,
		  incomplete=excluded.incomplete, pages=excluded.pages, stale=0, note=''`,
		id, d.Day, unix(d.From), unix(d.To), nullTime(d.LoadedAt), d.Count, d.Incomplete, d.Pages)
	return err
}

// NoteDay says why a day was not loaded. What was loaded of it before stays.
func (s *Store) NoteDay(ctx context.Context, id int64, d SourceDay) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO source_days (connection_id, day, from_at, to_at, note) VALUES (?,?,?,?,?)
		ON CONFLICT(connection_id, day) DO UPDATE SET note=excluded.note`, id, d.Day, unix(d.From), unix(d.To), d.Note)
	return err
}

// ChangedDays marks days whose orders changed, and until when that is known, both or neither.
func (s *Store) ChangedDays(ctx context.Context, id int64, days []string, until time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range days {
		if _, err := tx.ExecContext(ctx, `UPDATE source_days SET stale=1 WHERE connection_id=? AND day=?`, id, d); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE connections SET changes_at=? WHERE id=?`, unix(until), id); err != nil {
		return err
	}
	return tx.Commit()
}

// SourceDays lists what is known of the days of a connection, oldest first; with their data, only the loaded ones.
func (s *Store) SourceDays(ctx context.Context, id int64, data bool) ([]SourceDay, error) {
	pages, where := `NULL`, ``
	if data {
		pages, where = `pages`, ` AND loaded_at IS NOT NULL`
	}
	rows, err := s.read.QueryContext(ctx, `SELECT day, from_at, to_at, loaded_at, count, incomplete, stale, note, `+pages+` FROM source_days WHERE connection_id=?`+where+` ORDER BY day`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceDay
	for rows.Next() {
		var d SourceDay
		var from, to int64
		var loaded sql.NullInt64
		if err := rows.Scan(&d.Day, &from, &to, &loaded, &d.Count, &d.Incomplete, &d.Stale, &d.Note, &d.Pages); err != nil {
			return nil, err
		}
		d.From, d.To, d.LoadedAt = time.UnixMilli(from).UTC(), time.UnixMilli(to).UTC(), fromUnix(loaded)
		out = append(out, d)
	}
	return out, rows.Err()
}
