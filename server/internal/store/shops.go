package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// Shops in which the app of this server is installed, people on their way through a sign-in at Google or Shopify, and
// what Shopify asks for later: to say what is known of a customer, to forget one, to forget a shop.

const shopSchema = `
CREATE TABLE IF NOT EXISTS oauth_flows (
  hash TEXT PRIMARY KEY,        -- of the state that goes to the other side and comes back
  browser TEXT NOT NULL,        -- hash of the cookie of the browser it began in
  kind TEXT NOT NULL,           -- ga4 | shopify
  workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE, -- NULL: it began at Shopify
  project_id INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  user_id INTEGER NOT NULL DEFAULT 0, -- 0: with the token of the server
  shop TEXT NOT NULL DEFAULT '',
  secret BLOB,                  -- ga4, signed in: the sealed key, until a property is chosen
  choices TEXT NOT NULL DEFAULT '', -- the properties to choose from
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS shops (
  shop TEXT PRIMARY KEY,
  workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE, -- NULL: installed, and nobody has said yet for which project
  secret BLOB,                  -- NULL: the app was removed from the shop
  installed_at INTEGER NOT NULL,
  gone_at INTEGER,
  claim TEXT NOT NULL DEFAULT '', -- hash of what the browser holds that came from the shop
  claim_until INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS shop_projects ( -- whose results hold orders of the shop
  shop TEXT NOT NULL,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  PRIMARY KEY (shop, project_id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS shop_events (
  id TEXT PRIMARY KEY,          -- of Shopify: it sends the same one again until it hears an answer
  topic TEXT NOT NULL,
  shop TEXT NOT NULL,
  request TEXT NOT NULL DEFAULT '', -- the number Shopify gave a request for data
  orders TEXT NOT NULL DEFAULT '[]', -- numbers of orders, until it is done. Nothing else of the customer is kept
  sent_at INTEGER NOT NULL,
  received_at INTEGER NOT NULL,
  done_at INTEGER,
  answer TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS shop_events_open ON shop_events(done_at, received_at);
CREATE TABLE IF NOT EXISTS forgotten_orders ( -- so that the next load does not bring them back
  shop TEXT NOT NULL,
  mark TEXT NOT NULL,           -- keyed hash of the number
  PRIMARY KEY (shop, mark)
) WITHOUT ROWID;
`

// How a connection got its key.
const (
	ViaKey     = ""        // made by hand
	ViaGoogle  = "google"  // a person signed in
	ViaInstall = "install" // the app of this server is installed in the shop
)

// Flow is somebody who was sent to Google or Shopify and has not come back, or not chosen yet.
type Flow struct {
	Hash, Browser string
	Kind          string
	Workspace     int64 // 0: it began at Shopify
	Project       int64
	User          int64
	Shop          string
	Secret        []byte
	Choices       string
	CreatedAt     time.Time
}

func (s *Store) SaveFlow(ctx context.Context, f *Flow) error {
	f.CreatedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `INSERT INTO oauth_flows (hash, browser, kind, workspace_id, project_id, user_id, shop, secret, choices, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		f.Hash, f.Browser, f.Kind, some(f.Workspace), some(f.Project), f.User, f.Shop, f.Secret, f.Choices, unix(f.CreatedAt))
	return err
}

const flowCols = `hash, browser, kind, coalesce(workspace_id,0), coalesce(project_id,0), user_id, shop, secret, choices, created_at`

func scanFlow(row *sql.Row) (*Flow, error) {
	var f Flow
	var at int64
	err := row.Scan(&f.Hash, &f.Browser, &f.Kind, &f.Workspace, &f.Project, &f.User, &f.Shop, &f.Secret, &f.Choices, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	f.CreatedAt = time.UnixMilli(at).UTC()
	return &f, err
}

// TakeFlow finds where somebody came from and forgets it, so that the same answer counts once.
func (s *Store) TakeFlow(ctx context.Context, kind, hash string, since time.Time) (*Flow, error) {
	return scanFlow(s.db.QueryRowContext(ctx, `DELETE FROM oauth_flows WHERE hash=? AND kind=? AND created_at>=? AND secret IS NULL RETURNING `+flowCols, hash, kind, unix(since)))
}

// OpenChoice finds the sign-in of a person who still has to choose a property for a project.
func (s *Store) OpenChoice(ctx context.Context, projectID, user int64, since time.Time) (*Flow, error) {
	return scanFlow(s.read.QueryRowContext(ctx, `SELECT `+flowCols+` FROM oauth_flows WHERE project_id=? AND user_id=? AND created_at>=? AND secret IS NOT NULL ORDER BY created_at DESC LIMIT 1`, projectID, user, unix(since)))
}

// DropChoices forgets the sign-ins for a project that wait for a choice, and gives back their keys.
func (s *Store) DropChoices(ctx context.Context, projectID int64) (secrets [][]byte, err error) {
	rows, err := s.db.QueryContext(ctx, `DELETE FROM oauth_flows WHERE project_id=? AND secret IS NOT NULL RETURNING secret`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		secrets = append(secrets, b)
	}
	return secrets, rows.Err()
}

// OthersVia says whether another connection, or a sign-in that is not finished, got its key the same way.
func (s *Store) OthersVia(ctx context.Context, via string) (bool, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM connections WHERE via=?1) + (SELECT count(*) FROM oauth_flows WHERE kind='ga4' AND secret IS NOT NULL AND ?1='google')`, via).Scan(&n)
	return n > 0, err
}

// Shop is one in which the app of this server is, or was, installed.
type Shop struct {
	Shop        string
	Workspace   int64 // 0: nobody has said yet for which project
	Secret      []byte
	InstalledAt time.Time
	GoneAt      *time.Time
	Claim       string
	ClaimUntil  time.Time
}

func (s *Store) GetShop(ctx context.Context, shop string) (*Shop, error) {
	var x Shop
	var at, until int64
	var gone sql.NullInt64
	err := s.read.QueryRowContext(ctx, `SELECT shop, coalesce(workspace_id,0), secret, installed_at, gone_at, claim, claim_until FROM shops WHERE shop=?`, shop).
		Scan(&x.Shop, &x.Workspace, &x.Secret, &at, &gone, &x.Claim, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	x.InstalledAt, x.GoneAt, x.ClaimUntil = time.UnixMilli(at).UTC(), fromUnix(gone), time.UnixMilli(until).UTC()
	return &x, err
}

// SaveShop notes that the app was installed. A shop that had removed it belongs to nobody then, until ClaimShop.
func (s *Store) SaveShop(ctx context.Context, shop string, secret []byte, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO shops (shop, secret, installed_at) VALUES (?,?,?) ON CONFLICT(shop) DO UPDATE SET secret=excluded.secret, installed_at=excluded.installed_at,
		workspace_id=CASE WHEN gone_at IS NULL THEN workspace_id END, gone_at=NULL`,
		shop, secret, unix(at))
	return err
}

// RenewShop keeps new keys. If the app was removed or installed again meanwhile, they are of no use and false comes back.
func (s *Store) RenewShop(ctx context.Context, x *Shop, secret []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE shops SET secret=? WHERE shop=? AND installed_at=? AND gone_at IS NULL`, secret, x.Shop, unix(x.InstalledAt))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// OfferShop lets a browser that came from the shop say for which project it is.
func (s *Store) OfferShop(ctx context.Context, shop, claim string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE shops SET claim=?, claim_until=? WHERE shop=?`, claim, unix(until), shop)
	return err
}

func (s *Store) ClaimedShop(ctx context.Context, claim string, now time.Time) (*Shop, error) {
	var shop string
	err := s.read.QueryRowContext(ctx, `SELECT shop FROM shops WHERE claim=? AND claim<>'' AND claim_until>? AND gone_at IS NULL`, claim, unix(now)).Scan(&shop)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetShop(ctx, shop)
}

// ErrOtherWorkspace is returned when a shop belongs to another workspace already.
var ErrOtherWorkspace = errors.New("the shop is connected in another workspace")

// ClaimShop gives a shop to a workspace. One shop belongs to one workspace at a time.
func (s *Store) ClaimShop(ctx context.Context, shop string, workspace int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE shops SET workspace_id=?1, claim='', claim_until=0 WHERE shop=?2 AND gone_at IS NULL AND (workspace_id IS NULL OR workspace_id=?1)`, workspace, shop)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrOtherWorkspace
	}
	return nil
}

// shopGone ends the key of a shop. What was loaded stays until it is asked for, or until the time for it is over.
func shopGone(ctx context.Context, tx *sql.Tx, shop string, at time.Time, why string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO shops (shop, installed_at, gone_at) SELECT ?1, ?2, ?2 WHERE EXISTS (SELECT 1 FROM shop_projects WHERE shop=?1) OR EXISTS (SELECT 1 FROM shops WHERE shop=?1)
		ON CONFLICT(shop) DO UPDATE SET secret=NULL, gone_at=coalesce(gone_at, excluded.gone_at), claim=''`, shop, unix(at)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE draft=1 AND kind='shopify' AND via='install' AND account=?`, shop); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE connections SET state='refused', message=?, next_at=NULL, asked=0 WHERE kind='shopify' AND via='install' AND account=?`, why, shop)
	return err
}

// EndShop notes that the app was removed at that time. It is false when that was known, or when the app was installed again
// after it.
func (s *Store) EndShop(ctx context.Context, shop string, at time.Time, why string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var settled int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM shops WHERE shop=? AND (gone_at IS NOT NULL OR installed_at>?)`, shop, unix(at)).Scan(&settled); err != nil || settled > 0 {
		return false, err
	}
	if err := shopGone(ctx, tx, shop, at, why); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, s.forget(ctx)
}

// ForgetShop deletes all that was loaded from a shop through the app, and every comparison that was made with it. What
// belongs to the workspace keep stays; 0: nothing does. It gives back the projects that lost something.
func (s *Store) ForgetShop(ctx context.Context, shop string, keep int64) ([]int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT p.id, coalesce(c.sources, '[]') FROM shop_projects x JOIN projects p ON p.id=x.project_id LEFT JOIN recon_configs c ON c.project_id=p.id WHERE x.shop=? AND p.workspace_id<>?`, shop, keep)
	if err != nil {
		return nil, err
	}
	sources, ids := map[int64]string{}, []int64{}
	for rows.Next() {
		var id int64
		var list string
		if err := rows.Scan(&id, &list); err != nil {
			rows.Close()
			return nil, err
		}
		ids, sources[id] = append(ids, id), list
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE project_id=? AND kind='shopify' AND via='install' AND account=?`, id, shop)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 { // the project no longer compares what is not there
			var list []ReconSource
			if err := json.Unmarshal([]byte(sources[id]), &list); err != nil {
				return nil, err
			}
			list = slices.DeleteFunc(list, func(x ReconSource) bool { return x.Role == "orders" && x.Live })
			b, _ := json.Marshal(append([]ReconSource{}, list...))
			if _, err := tx.ExecContext(ctx, `UPDATE recon_configs SET sources=? WHERE project_id=?`, string(b), id); err != nil {
				return nil, err
			}
		}
		for _, q := range []string{`DELETE FROM recon_runs WHERE project_id=?1`, `DELETE FROM shop_projects WHERE project_id=?1 AND shop=?2`} {
			if _, err := tx.ExecContext(ctx, q, id, shop); err != nil {
				return nil, err
			}
		}
	}
	if keep == 0 {
		for _, q := range []string{`DELETE FROM shops WHERE shop=?`, `DELETE FROM forgotten_orders WHERE shop=?`, `DELETE FROM shop_events WHERE shop=? AND done_at IS NOT NULL`, `DELETE FROM oauth_flows WHERE shop=?`} {
			if _, err := tx.ExecContext(ctx, q, shop); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, s.forget(ctx)
}

// unusedShops deletes the keys of shops that nothing is connected to, except while somebody is connecting one.
const unusedShops = `DELETE FROM shops WHERE gone_at IS NULL AND installed_at < ? AND claim_until < ? AND NOT EXISTS (SELECT 1 FROM connections c WHERE c.kind='shopify' AND c.via='install' AND c.account=shops.shop)`

// TidyShops forgets sign-ins nobody finished, keys nobody uses, and answers that were given long ago.
func (s *Store) TidyShops(ctx context.Context, now time.Time) error {
	var n int64
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM oauth_flows WHERE created_at < ?`, []any{unix(now.Add(-time.Hour))}},
		{unusedShops, []any{unix(now.Add(-24 * time.Hour)), unix(now)}},
		{`DELETE FROM forgotten_orders WHERE NOT EXISTS (SELECT 1 FROM shop_projects x WHERE x.shop=forgotten_orders.shop)`, nil},
		{`DELETE FROM shop_events WHERE done_at < ?`, []any{unix(now.Add(-90 * 24 * time.Hour))}},
	} {
		res, err := s.db.ExecContext(ctx, q.sql, q.args...)
		if err != nil {
			return err
		}
		k, _ := res.RowsAffected()
		n += k
	}
	if n == 0 {
		return nil
	}
	return s.forget(ctx)
}

// ShopsGone lists the shops that removed the app before that time.
func (s *Store) ShopsGone(ctx context.Context, before time.Time) ([]string, error) {
	return s.texts(ctx, `SELECT shop FROM shops WHERE gone_at < ? ORDER BY gone_at`, unix(before))
}

// ShopsInUse lists the shops that belong to a workspace and have the app.
func (s *Store) ShopsInUse(ctx context.Context) ([]string, error) {
	return s.texts(ctx, `SELECT shop FROM shops WHERE gone_at IS NULL AND workspace_id IS NOT NULL ORDER BY shop`)
}

func (s *Store) texts(ctx context.Context, q string, args ...any) (out []string, err error) {
	rows, err := s.read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ShopProjects lists the projects whose results hold orders of a shop.
func (s *Store) ShopProjects(ctx context.Context, shop string) (out []Project, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT project_id FROM shop_projects WHERE shop=? ORDER BY project_id`, shop)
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
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, id := range ids {
		p, err := s.GetProject(ctx, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// ShopConnections lists the connections to a shop through the app.
func (s *Store) ShopConnections(ctx context.Context, shop string) ([]Connection, error) {
	return s.connections(ctx, `kind='shopify' AND via='install' AND account=? AND draft=0 ORDER BY id`, shop)
}

// ShopEvent is something Shopify told or asked.
type ShopEvent struct {
	ID         string
	Topic      string
	Shop       string
	Request    string
	Orders     []string
	SentAt     time.Time
	ReceivedAt time.Time
	DoneAt     *time.Time
	Answer     string
}

// AddShopEvent keeps an event until it is worked on. One that came before is not added again.
func (s *Store) AddShopEvent(ctx context.Context, e *ShopEvent) error {
	orders, _ := json.Marshal(append([]string{}, e.Orders...))
	_, err := s.db.ExecContext(ctx, `INSERT INTO shop_events (id, topic, shop, request, orders, sent_at, received_at) VALUES (?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		e.ID, e.Topic, e.Shop, e.Request, string(orders), unix(e.SentAt), unix(time.Now()))
	return err
}

func (s *Store) shopEvents(ctx context.Context, where string, args ...any) (out []ShopEvent, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id, topic, shop, request, orders, sent_at, received_at, done_at, answer FROM shop_events WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e ShopEvent
		var orders string
		var sent, received int64
		var done sql.NullInt64
		if err := rows.Scan(&e.ID, &e.Topic, &e.Shop, &e.Request, &orders, &sent, &received, &done, &e.Answer); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(orders), &e.Orders); err != nil {
			return nil, err
		}
		e.SentAt, e.ReceivedAt, e.DoneAt = time.UnixMilli(sent).UTC(), time.UnixMilli(received).UTC(), fromUnix(done)
		out = append(out, e)
	}
	return out, rows.Err()
}

// NextShopEvents are those nobody has worked on, in the order Shopify sent them.
func (s *Store) NextShopEvents(ctx context.Context) ([]ShopEvent, error) {
	return s.shopEvents(ctx, `done_at IS NULL ORDER BY sent_at, received_at LIMIT 50`)
}

// DataRequests lists what customers of a shop asked to know, newest first.
func (s *Store) DataRequests(ctx context.Context, shop string) ([]ShopEvent, error) {
	return s.shopEvents(ctx, `topic='customers/data_request' AND done_at IS NOT NULL AND shop=? ORDER BY received_at DESC LIMIT 20`, shop)
}

// EndShopEvent notes what was done, and forgets which orders it was about.
func (s *Store) EndShopEvent(ctx context.Context, id, answer string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE shop_events SET done_at=?, answer=?, orders='[]' WHERE id=?`, unix(time.Now()), answer, id)
	return err
}

// ForgetOrders remembers the marks of orders that must not come back.
func (s *Store) ForgetOrders(ctx context.Context, shop string, marks []string) error {
	for _, m := range marks {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO forgotten_orders (shop, mark) VALUES (?,?) ON CONFLICT DO NOTHING`, shop, m); err != nil {
			return err
		}
	}
	return nil
}

// ReplacePages puts a day back without the orders that were taken out of it.
func (s *Store) ReplacePages(ctx context.Context, connection int64, day string, count int, pages []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE source_days SET pages=?, count=? WHERE connection_id=? AND day=?`, pages, count, connection, day)
	return err
}

// DropReconRun deletes one comparison. Its files are removed by package tidy.
func (s *Store) DropReconRun(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM recon_runs WHERE id=?`, id)
	return err
}

// Emptied overwrites what was deleted, also in the log of the database.
func (s *Store) Emptied(ctx context.Context) error { return s.forget(ctx) }

// Owners lists the email addresses of the owners of a workspace.
func (s *Store) Owners(ctx context.Context, workspace int64) ([]string, error) {
	return s.texts(ctx, `SELECT u.email FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND m.role=? ORDER BY u.email`, workspace, Owner)
}

// ForgottenIn are the marks of the orders that must not come back into a project.
func (s *Store) ForgottenIn(ctx context.Context, projectID int64) (map[string]bool, error) {
	list, err := s.texts(ctx, `SELECT f.mark FROM forgotten_orders f JOIN shop_projects x ON x.shop=f.shop WHERE x.project_id=?`, projectID)
	out := map[string]bool{}
	for _, m := range list {
		out[m] = true
	}
	return out, err
}
