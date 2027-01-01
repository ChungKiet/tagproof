package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Version is the shape of the database. A newer TagProof upgrades an older one; the other way round it refuses.
const Version = 5

// BackupDir is where the database is copied to before an upgrade, next to it.
const BackupDir = "backups"

func open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)", path))
	if err != nil {
		return nil, err
	}
	// One connection: SQLite serialises writes anyway, and this keeps the queue claim race-free.
	db.SetMaxOpenConns(1)
	return db, nil
}

// withReaders is the store on a database that has its shape.
func withReaders(db *sql.DB, path string) (*Store, error) {
	read, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=query_only(1)", path))
	if err != nil {
		db.Close()
		return nil, err
	}
	n := max(4, runtime.NumCPU())
	read.SetMaxOpenConns(n)
	read.SetMaxIdleConns(n)
	return &Store{db: db, read: read}, nil
}

// Upgrade is what an upgrade did, or would do.
type Upgrade struct {
	From, To int
	Backup   string // the database as it was
	Rows     []Rows
	Took     time.Duration
}

// Rows compares one table before and after.
type Rows struct {
	Table         string
	Before, After int
}

// Lost lists the tables that have fewer rows than before. An upgrade may add some, and deletes none.
func (u Upgrade) Lost() (out []string) {
	for _, r := range u.Rows {
		if r.After < r.Before {
			out = append(out, fmt.Sprintf("%s: %d before, %d after", r.Table, r.Before, r.After))
		}
	}
	return out
}

func shape(db *sql.DB) (version int, empty bool, err error) {
	var tables int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table'`).Scan(&tables); err != nil {
		return 0, false, err
	}
	err = db.QueryRow(`PRAGMA user_version`).Scan(&version)
	return version, tables == 0, err
}

func countRows(db *sql.DB) (map[string]int, error) {
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, n := range names {
		var c int
		if err := db.QueryRow(`SELECT count(*) FROM "` + strings.ReplaceAll(n, `"`, `""`) + `"`).Scan(&c); err != nil {
			return nil, err
		}
		out[n] = c
	}
	return out, nil
}

// copyTo writes a whole, compact copy of an open database, also while others use it.
func copyTo(ctx context.Context, db *sql.DB, file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, file); err != nil {
		os.Remove(file)
		return err
	}
	return os.Chmod(file, 0o600)
}

// TryUpgrade upgrades a copy of a database and says what would happen. The database itself is only read.
func TryUpgrade(ctx context.Context, path string) (Upgrade, error) {
	if _, err := os.Stat(path); err != nil {
		return Upgrade{}, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".upgrade-")
	if err != nil {
		return Upgrade{}, err
	}
	defer os.RemoveAll(dir)
	db, err := open(path)
	if err != nil {
		return Upgrade{}, err
	}
	trial := filepath.Join(dir, "trial.db")
	err = errors.Join(copyTo(ctx, db, trial), db.Close())
	if err != nil {
		return Upgrade{}, fmt.Errorf("copy the database to try the upgrade: %w", err)
	}
	if db, err = open(trial); err != nil {
		return Upgrade{}, err
	}
	defer db.Close()
	return upgrade(db)
}

// upgrade brings an open database to the shape of this version, and checks that nothing got lost.
func upgrade(db *sql.DB) (Upgrade, error) {
	from, _, err := shape(db)
	u := Upgrade{From: from, To: Version}
	if err != nil {
		return u, err
	}
	start := time.Now()
	before, err := countRows(db)
	if err != nil {
		return u, err
	}
	if err := migrate(db); err != nil {
		return u, err
	}
	after, err := countRows(db)
	if err != nil {
		return u, err
	}
	for t, n := range before {
		u.Rows = append(u.Rows, Rows{t, n, after[t]})
	}
	sort.Slice(u.Rows, func(i, j int) bool { return u.Rows[i].Table < u.Rows[j].Table })
	u.Took = time.Since(start)
	if lost := u.Lost(); len(lost) > 0 {
		return u, fmt.Errorf("rows got lost: %s", strings.Join(lost, "; "))
	}
	var says string
	if err := db.QueryRow(`PRAGMA integrity_check(1)`).Scan(&says); err != nil || says != "ok" {
		return u, fmt.Errorf("the database is damaged: %s %w", says, err)
	}
	_, err = db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, Version))
	return u, err
}

// Open opens the database, and upgrades it if an older TagProof wrote it: first it is copied to backups/, then the upgrade
// is tried on another copy, and only if that went well it is done.
func Open(path string) (*Store, error) {
	s, _, err := OpenUpgraded(path)
	return s, err
}

// OpenUpgraded is Open, and says what the upgrade did. nil: there was nothing to do.
func OpenUpgraded(path string) (*Store, *Upgrade, error) {
	db, err := open(path)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*Store, *Upgrade, error) {
		db.Close()
		return nil, nil, err
	}
	version, empty, err := shape(db)
	if err != nil {
		return fail(err)
	}
	if version > Version {
		return fail(fmt.Errorf("%s was written by a newer TagProof (database version %d, this one knows %d). Use that version, or go back to a copy in %s", path, version, Version, BackupDir))
	}
	if version == Version || empty {
		if err := migrate(db); err != nil {
			return fail(fmt.Errorf("migrate: %w", err))
		}
		if empty {
			if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, Version)); err != nil {
				return fail(err)
			}
		}
		if err := reportsHere(db, filepath.Dir(path)); err != nil {
			return fail(err)
		}
		st, err := withReaders(db, path)
		return st, nil, err
	}
	ctx := context.Background()
	backup := filepath.Join(filepath.Dir(path), BackupDir, fmt.Sprintf("version-%d-%s.db", version, time.Now().UTC().Format("20060102T150405.000")))
	if err := copyTo(ctx, db, backup); err != nil {
		return fail(fmt.Errorf("the database needs an upgrade, but could not be copied first, so nothing was changed (is the disk full?): %w", err))
	}
	if _, err := TryUpgrade(ctx, path); err != nil {
		return fail(fmt.Errorf("the upgrade of the database was tried on a copy and failed, so nothing was changed. The version you had still works: %w", err))
	}
	u, err := upgrade(db)
	u.Backup = backup
	if err != nil {
		return fail(fmt.Errorf("the upgrade of the database failed. Put %s in the place of %s and use the version you had: %w", backup, path, err))
	}
	if err := reportsHere(db, filepath.Dir(path)); err != nil {
		return fail(err)
	}
	st, err := withReaders(db, path)
	return st, &u, err
}

// reportsHere lets the results find their files when the data directory was moved, or came out of a backup: the folder of a
// report is kept with the directory it was in.
func reportsHere(db *sql.DB, dir string) error {
	for _, t := range []struct{ table, folder string }{{"scans", "reports"}, {"audits", "audits"}, {"recon_runs", filepath.Join("recon", "runs")}} {
		here := filepath.Join(dir, t.folder) + string(filepath.Separator)
		slashes, last := `replace(report_dir, char(92), '/')`, `/`+filepath.ToSlash(t.folder)+`/`
		if _, err := db.Exec(`UPDATE `+t.table+` SET report_dir=?1||id WHERE report_dir<>'' AND report_dir<>?1||id AND substr(`+slashes+`, -length(?2||id))=?2||id`, here, last); err != nil {
			return err
		}
	}
	return nil
}

// migrate makes what is missing. It can run any number of times. The keys between tables are off meanwhile: SQLite adds no
// column that points to another table while they are on, and a table that is written anew would take its rows along.
func migrate(db *sql.DB) (err error) {
	if _, err := db.Exec(`PRAGMA foreign_keys=0`); err != nil {
		return err
	}
	defer func() {
		if _, e := db.Exec(`PRAGMA foreign_keys=1`); err == nil {
			err = e
		}
	}()
	for _, ddl := range []string{schema, reconSchema, auditSchema, watchSchema, versionSchema, orderSchema, goneSchema, deliverySchema, runLogSchema, sourceSchema, workspaceSchema, googleSchema, allowanceSchema, workSchema, shopSchema} {
		if _, err := db.Exec(ddl); err != nil {
			return err
		}
	}
	for _, step := range []func(*sql.DB) error{addColumns, namesPerWorkspace, markers, markOldOrders, seeIncidents} {
		if err := step(db); err != nil {
			return err
		}
	}
	return nil
}

// Copied is what a copy of the database holds.
type Copied struct {
	Version int            `json:"version"`
	Rows    map[string]int `json:"rows"`
}

// Copy writes a copy of a database to a new file, also while a server works with it, and counts what is in the copy.
func Copy(ctx context.Context, path, file string) (Copied, error) {
	if _, err := os.Stat(path); err != nil {
		return Copied{}, err
	}
	db, err := open(path)
	if err != nil {
		return Copied{}, err
	}
	if err := errors.Join(copyTo(ctx, db, file), db.Close()); err != nil {
		return Copied{}, err
	}
	return Look(ctx, file)
}

// Look reads a database without changing it: whether it is whole, and what it holds.
func Look(ctx context.Context, file string) (c Copied, err error) {
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro&immutable=1")
	if err != nil {
		return c, err
	}
	defer db.Close()
	var says string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&says); err != nil {
		return c, fmt.Errorf("the database cannot be read: %w", err)
	}
	if says != "ok" {
		return c, fmt.Errorf("the database is damaged: %s", says)
	}
	if c.Version, _, err = shape(db); err != nil {
		return c, err
	}
	c.Rows, err = countRows(db)
	return c, err
}
