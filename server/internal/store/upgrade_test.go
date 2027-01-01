package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
)

// oldDatabase is one that a TagProof without workspaces wrote, with a scan that failed, one that passed, an audit and a
// comparison of orders.
func oldDatabase(t *testing.T) string {
	t.Helper()
	ddl, err := os.ReadFile(filepath.Join("testdata", "version-0.sql"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "tagproof.db")
	db := raw(t, file)
	if _, err := db.Exec(string(ddl)); err != nil {
		t.Fatal(err)
	}
	return file
}

func raw(t *testing.T, file string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

// dump writes down everything a database holds, or what of it was there before when old is given.
func dump(t *testing.T, file string, old map[string]string) map[string]string {
	t.Helper()
	db := raw(t, file)
	defer db.Close()
	columns := map[string]string{}
	if old == nil {
		rows, err := db.Query(`SELECT m.name, group_concat('quote("' || c.name || '")', '||'',''||') FROM sqlite_master m, pragma_table_info(m.name) c WHERE m.type='table' AND m.name NOT LIKE 'sqlite_%' GROUP BY m.name`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var name, cols string
			if err := rows.Scan(&name, &cols); err != nil {
				t.Fatal(err)
			}
			columns[name] = cols
		}
		rows.Close()
	} else {
		for k := range old {
			name, cols, _ := strings.Cut(k, "\x00")
			columns[name] = cols
		}
	}
	out := map[string]string{}
	for name, cols := range columns {
		var all sql.NullString
		if err := db.QueryRow(`SELECT group_concat(x, char(10)) FROM (SELECT ` + cols + ` AS x FROM "` + name + `" ORDER BY 1)`).Scan(&all); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name+"\x00"+cols] = all.String
	}
	return out
}

func same(t *testing.T, what string, a, b map[string]string) {
	t.Helper()
	for k, v := range a {
		if b[k] != v {
			name, _, _ := strings.Cut(k, "\x00")
			t.Errorf("%s: table %s changed\nbefore: %.300s\nafter:  %.300s", what, name, v, b[k])
		}
	}
}

func TestUpgradeKeepsEverything(t *testing.T) {
	ctx := context.Background()
	file := oldDatabase(t)
	was := dump(t, file, nil)
	if len(was) < 15 {
		t.Fatalf("the old database has %d tables only", len(was))
	}

	tried, err := store.TryUpgrade(ctx, file)
	if err != nil || tried.From != 0 || tried.To != store.Version {
		t.Fatalf("dry run: %+v %v", tried, err)
	}
	same(t, "dry run", was, dump(t, file, nil))
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".upgrade-*")); len(left) > 0 {
		t.Errorf("the dry run left %v", left)
	}

	st, u, err := store.OpenUpgraded(file)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(u.Rows) != fmt.Sprint(tried.Rows) || len(u.Lost()) > 0 {
		t.Errorf("the dry run said %v, the upgrade did %v", tried.Rows, u.Rows)
	}
	// Everything belongs to the first workspace, and is found there only.
	mine, other := store.In(ctx, store.FirstWorkspace), store.In(ctx, 2)
	ps, err := st.ListProjects(mine)
	if err != nil || len(ps) != 2 || ps[0].Name != "Shop one" || ps[0].WorkspaceID != store.FirstWorkspace {
		t.Fatalf("projects after the upgrade: %+v %v", ps, err)
	}
	if ps, _ := st.ListProjects(other); len(ps) != 0 {
		t.Errorf("another workspace sees %d projects", len(ps))
	}
	if as, _ := st.ListAudits(mine, 0); len(as) != 1 {
		t.Errorf("%d audits", len(as))
	}
	// The reports are looked for where the database is now.
	sc, err := st.GetScan(ctx, 4)
	if want := filepath.Join(filepath.Dir(file), "reports", "4"); err != nil || sc.ReportDir != want {
		t.Errorf("report of scan 4 in %q, want %q (%v)", sc.ReportDir, want, err)
	}
	st.Close()

	now := dump(t, file, was)
	for k := range was { // these moved, as checked above
		if name, _, _ := strings.Cut(k, "\x00"); name == "scans" || name == "audits" || name == "recon_runs" {
			was[k], now[k] = "", ""
		}
	}
	same(t, "upgrade", was, now)

	// Going back is putting the copy in place.
	was = dump(t, oldDatabase(t), nil)
	same(t, "the copy from before", was, dump(t, u.Backup, nil))

	// The second start has nothing to do.
	st, u, err = store.OpenUpgraded(file)
	if err != nil || u != nil {
		t.Fatalf("second start: %+v %v", u, err)
	}
	defer st.Close()

	// The table that was written anew still has all that hangs on it.
	two := &store.Project{Name: "Shop one", Journeys: "j", Plan: "p"}
	if err := st.CreateProject(mine, two); err == nil {
		t.Error("two projects of one workspace have the same name")
	}
	w, err := st.CreateWorkspace(ctx, "Another client")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateProject(store.In(ctx, w.ID), two); err != nil {
		t.Errorf("another workspace cannot use the name: %v", err)
	}
	if err := st.DeleteProject(mine, ps[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetScan(ctx, 4); err == nil {
		t.Error("a scan of the deleted project is still there")
	}
	three := &store.Project{Name: "Shop one", Journeys: "j", Plan: "p"}
	if err := st.CreateProject(mine, three); err != nil || three.ID <= two.ID {
		t.Errorf("number %d was given out again (%v)", three.ID, err)
	}
}

func TestUpgradeThatFailsChangesNothing(t *testing.T) {
	file := oldDatabase(t)
	db := raw(t, file)
	// A scan of a project that is not there: something no upgrade can put right.
	if _, err := db.Exec(`PRAGMA foreign_keys=0; INSERT INTO scans (id, project_id, status, trigger, queued_at) VALUES (99, 77, 'passed', 'manual', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	was := dump(t, file, nil)
	_, _, err := store.OpenUpgraded(file)
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") || !strings.Contains(err.Error(), "scans") {
		t.Fatalf("got %v", err)
	}
	same(t, "after a failed upgrade", was, dump(t, file, nil))
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tagproof.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db := raw(t, file)
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, store.Version+1)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := store.Open(file); err == nil || !strings.Contains(err.Error(), "newer TagProof") {
		t.Fatalf("got %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), store.BackupDir, "*")); len(left) > 0 {
		t.Errorf("a new database was copied: %v", left)
	}
}

// The step from the version before this one: nothing is lost, and what is new works at once.
func TestUpgradeFromVersion2(t *testing.T) {
	ctx := context.Background()
	file := oldDatabase(t)
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db := raw(t, file)
	for _, q := range []string{`DROP TABLE tasks`, `DROP TABLE notes`, `ALTER TABLE audits DROP COLUMN approved_by`, `ALTER TABLE audits DROP COLUMN approved_at`, `PRAGMA user_version=2`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()
	was := dump(t, file, nil)
	st, u, err := store.OpenUpgraded(file)
	if err != nil || u == nil || u.From != 2 || u.To != store.Version || u.Backup == "" {
		t.Fatalf("%+v %v", u, err)
	}
	sub := store.Subject{Project: 1, Topic: "x"}
	if _, err := st.AddNote(ctx, store.FirstWorkspace, sub, 0, "me", "works"); err != nil {
		t.Error(err)
	}
	if a, err := st.GetAudit(ctx, 1); err != nil || a.ApprovedBy != "" || a.ApprovedAt != nil {
		t.Errorf("an old audit counts as approved: %+v %v", a, err)
	}
	st.Close()
	same(t, "upgrade", was, dump(t, file, was))
	same(t, "backup", was, dump(t, u.Backup, was))
}

// Connections made before stay as they are: with a key made by hand.
func TestUpgradeFromVersion3(t *testing.T) {
	ctx := context.Background()
	file := oldDatabase(t)
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	c := &store.Connection{ProjectID: 1, Slot: "orders", Kind: store.KindShopify, Account: "a.myshopify.com", Secret: []byte("sealed"), Zone: "UTC"}
	if err := errors.Join(st.SaveDraft(ctx, c), st.ConfirmDraft(ctx, 1, "orders", c.ID)); err != nil {
		t.Fatal(err)
	}
	st.Close()
	db := raw(t, file)
	for _, q := range []string{`DROP TABLE oauth_flows`, `DROP TABLE shops`, `DROP TABLE shop_projects`, `DROP TABLE shop_events`, `DROP TABLE forgotten_orders`, `ALTER TABLE connections DROP COLUMN via`, `PRAGMA user_version=3`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()
	was := dump(t, file, nil)
	st, u, err := store.OpenUpgraded(file)
	if err != nil || u == nil || u.From != 3 || u.To != store.Version || u.Backup == "" {
		t.Fatalf("%+v %v", u, err)
	}
	got, err := st.Connection(ctx, 1, "orders", false)
	if err != nil || got.Via != store.ViaKey || string(got.Secret) != "sealed" {
		t.Errorf("%+v %v", got, err)
	}
	if err := st.SaveShop(ctx, "a.myshopify.com", []byte("x"), time.Now()); err != nil {
		t.Error(err)
	}
	st.Close()
	same(t, "upgrade", was, dump(t, file, was))
	same(t, "backup", was, dump(t, u.Backup, was))
}

// Nobody gets a limit by the upgrade, and accounts from before can come with Google afterwards.
func TestUpgradeFromVersion4(t *testing.T) {
	ctx := context.Background()
	file := oldDatabase(t)
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	u, _, err := st.SignUp(ctx, "ann@ann.example", "hash", "ann")
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db := raw(t, file)
	for _, q := range []string{`DROP TABLE google_logins`, `DROP TABLE audit_starts`, `ALTER TABLE workspaces DROP COLUMN max_daily`, `PRAGMA user_version=4`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()
	was := dump(t, file, nil)
	st, up, err := store.OpenUpgraded(file)
	if err != nil || up == nil || up.From != 4 || up.To != store.Version || up.Backup == "" {
		t.Fatalf("%+v %v", up, err)
	}
	if a, err := st.Allowance(ctx, store.FirstWorkspace, time.Now()); err != nil || a.Max != 0 {
		t.Errorf("%+v %v", a, err)
	}
	if err := st.LinkGoogle(ctx, u.ID, "1001"); err != nil {
		t.Error(err)
	}
	if got, err := st.UserByGoogle(ctx, "1001"); err != nil || got.ID != u.ID {
		t.Error(got, err)
	}
	st.Close()
	same(t, "upgrade", was, dump(t, file, was))
	same(t, "backup", was, dump(t, up.Backup, was))
}
