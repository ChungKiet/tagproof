// Package store keeps projects, the scan queue and scan history in SQLite.
//
// SQLite keeps self-hosting to one binary and one file. The queue uses a single
// UPDATE ... RETURNING to claim work, so several workers never take the same scan.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/diff"
	"tagproof/server/internal/report"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// Store writes through one connection, one after the other, and reads through several: a page does not wait for a scan that
// is being saved, nor for another page. What was written is there for every read that begins afterwards.
type Store struct{ db, read *sql.DB }

type Project struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	BaseURL   string     `json:"base_url,omitempty"`
	Devices   []string   `json:"devices,omitempty"`
	Journeys  string     `json:"journeys"`
	Plan      string     `json:"plan"`
	Schedule  string     `json:"schedule,omitempty"`
	NextRunAt *time.Time `json:"next_run_at,omitempty"`
	// Timezone is where the hours of the schedules are meant, such as "Europe/Berlin"; empty: where the server is.
	Timezone string `json:"timezone,omitempty"`
	// DeployDelay is how many minutes after a deploy its scan starts: caches and content networks need a while.
	DeployDelay int `json:"deploy_delay,omitempty"`
	// PausedAt is set while no scan may start by itself: no schedule, no deploy, no change on the site.
	PausedAt   *time.Time `json:"paused_at,omitempty"`
	WebhookURL string     `json:"webhook_url,omitempty"`
	// AlertEmail is who gets alerts by email: addresses separated by ", ".
	AlertEmail string `json:"alert_email,omitempty"`
	// AlertStopped are the addresses whose owners stopped the messages of this project themselves. Taking them off
	// AlertEmail and putting them back does not change that.
	AlertStopped string `json:"alert_stopped,omitempty"`
	DeployToken  string `json:"deploy_token,omitempty"`
	// WorkspaceID is whose it is.
	WorkspaceID int64 `json:"workspace_id"`
	// IngestToken, when set, turns on server-side event checks: the site's backend sends its
	// Conversions API / Measurement Protocol / Events API calls to /ingest/<token>/ during scans.
	IngestToken string `json:"ingest_token,omitempty"`
	// WatchChanges starts a scan when a new GTM version or another Shopify theme goes live.
	WatchChanges bool `json:"watch_changes"`
	// BaseAudit is the audit whose checks the plan was last brought up to; 0 when it was never upgraded.
	BaseAudit int64 `json:"base_audit,omitempty"`
	// Version counts what the project checks: the site, the devices and both files. Any change of them is a new version,
	// and nobody has approved that one yet.
	Version    int        `json:"version"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	ApprovedBy string     `json:"approved_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// StoppedBy says that the owner of an address wants no messages of this project.
func (p Project) StoppedBy(email string) bool {
	return slices.Contains(strings.Split(p.AlertStopped, ", "), strings.ToLower(email))
}

// AlertTargets lists where alerts go, in the form alert.Sender takes.
func (p Project) AlertTargets() []string {
	var out []string
	if p.WebhookURL != "" {
		out = append(out, p.WebhookURL)
	}
	for a := range strings.SplitSeq(p.AlertEmail, ", ") { // one message each: a wrong address stops nobody else's
		if a != "" && !p.StoppedBy(a) && !slices.Contains(out, "mailto:"+a) {
			out = append(out, "mailto:"+a)
		}
	}
	return out
}

const (
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusPassed  = "passed"
	StatusFailed  = "failed"
	// StatusIncomplete: a step could not run or a required event could not be checked, and no tracking error was found in the rest. Not a pass, and never
	// the scan others are compared with: what it did not see is not fixed.
	StatusIncomplete = "incomplete"
	StatusError      = "error" // the scan itself could not run (bad config, timeout, crash)
	// StatusCancelled: a person stopped it, before or while it ran. It says nothing about the site.
	StatusCancelled = "cancelled"
)

type Scan struct {
	ID         int64      `json:"id"`
	ProjectID  int64      `json:"project_id"`
	Status     string     `json:"status"`
	Trigger    string     `json:"trigger"`
	TriggerRef string     `json:"trigger_ref,omitempty"`
	QueuedAt   time.Time  `json:"queued_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Runs       int        `json:"runs"`
	Hits       int        `json:"hits"`
	Errors     int        `json:"errors"`
	Warnings   int        `json:"warnings"`
	Message    string     `json:"message,omitempty"`
	ReportDir  string     `json:"-"`
	// AllowOrders: a person asked for this very scan to place the test order of the project.
	AllowOrders bool `json:"allow_orders,omitempty"`
	// Parts says how far each visit got.
	Parts []Part `json:"parts,omitempty"`
	// Setup is a hash of the settings it ran with. Empty for scans of older versions.
	Setup string `json:"-"`
	// PlanVersion is the version of the project it ran with, 0 for scans of older versions.
	PlanVersion int `json:"plan_version,omitempty"`
	// NotBefore holds a waiting scan back until then: some time after a deploy.
	NotBefore *time.Time `json:"not_before,omitempty"`
	Restarts  int        `json:"restarts,omitempty"` // the server stopped during it and it began again
}

// Setup names the settings of a project that decide what a scan looks at.
func (p *Project) Setup() string {
	b, _ := json.Marshal([]any{p.BaseURL, p.Devices, p.Journeys, p.Plan, p.IngestToken != ""})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// SettingsNote says why findings of the scan before cannot be called fixed by the scan now, or "" when both did the same.
func SettingsNote(p *Project, before, now *Scan) string {
	switch {
	case before.Setup != "" && before.Setup == now.Setup:
		return ""
	case before.Setup == "" && before.StartedAt != nil && p.UpdatedAt.Before(*before.StartedAt):
		return "" // from an older version, and nothing was edited since
	case before.Setup == "":
		return fmt.Sprintf("the project was edited since scan #%d, and that scan did not record its settings", before.ID)
	}
	return fmt.Sprintf("the website, devices, journeys or plan of the project were changed after scan #%d", before.ID)
}

// Done reports whether the scan produced a result that can be compared.
func (s Scan) Done() bool {
	return s.Status == StatusPassed || s.Status == StatusFailed || s.Status == StatusIncomplete
}

const schema = `
CREATE TABLE IF NOT EXISTS projects (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL, -- once in a workspace
  base_url TEXT NOT NULL DEFAULT '',
  devices TEXT NOT NULL DEFAULT '',
  journeys TEXT NOT NULL,
  plan TEXT NOT NULL,
  schedule TEXT NOT NULL DEFAULT '',
  next_run_at INTEGER,
  webhook_url TEXT NOT NULL DEFAULT '',
  deploy_token TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS scans (
  id INTEGER PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  status TEXT NOT NULL,
  trigger TEXT NOT NULL,
  trigger_ref TEXT NOT NULL DEFAULT '',
  queued_at INTEGER NOT NULL,
  started_at INTEGER,
  finished_at INTEGER,
  runs INTEGER NOT NULL DEFAULT 0,
  hits INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  warnings INTEGER NOT NULL DEFAULT 0,
  message TEXT NOT NULL DEFAULT '',
  report_dir TEXT NOT NULL DEFAULT '',
  worker TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS scans_project ON scans(project_id, id);
CREATE INDEX IF NOT EXISTS scans_status ON scans(status, id);
CREATE TABLE IF NOT EXISTS issues (
  scan_id INTEGER NOT NULL REFERENCES scans(id) ON DELETE CASCADE,
  fingerprint TEXT NOT NULL,
  rule TEXT NOT NULL,
  severity TEXT NOT NULL,
  journey TEXT NOT NULL,
  device TEXT NOT NULL,
  step_index INTEGER,
  plan_event TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS issues_scan ON issues(scan_id);
-- Event volumes per scan: the history that later drives trend and anomaly views.
CREATE TABLE IF NOT EXISTS event_counts (
  scan_id INTEGER NOT NULL REFERENCES scans(id) ON DELETE CASCADE,
  journey TEXT NOT NULL,
  device TEXT NOT NULL,
  destination TEXT NOT NULL,
  event TEXT NOT NULL,
  count INTEGER NOT NULL,
  PRIMARY KEY (scan_id, journey, device, destination, event)
);
`

var reOldOrder = regexp.MustCompile(`(?m)^(  - name: Test order\r?\n)(    (?:devices|steps):)`)

// markOrder marks the test order in files the requirements form wrote before journeys said that they place one.
// Anything else stays as it is: the scanner does not run a visit that looks like buying until somebody marks it.
func markOrder(journeys, plan string) string {
	if !strings.Contains(plan, "Test orders were allowed by ") {
		return journeys
	}
	return reOldOrder.ReplaceAllString(journeys, "${1}    places_order: true\n${2}")
}

func markOldOrders(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, journeys, plan FROM projects WHERE plan LIKE '%Test orders were allowed by %' AND journeys NOT LIKE '%places_order%'`)
	if err != nil {
		return err
	}
	marked := map[int64]string{}
	for rows.Next() {
		var id int64
		var journeys, plan string
		if err := rows.Scan(&id, &journeys, &plan); err != nil {
			rows.Close()
			return err
		}
		if m := markOrder(journeys, plan); m != journeys {
			marked[id] = m
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, m := range marked {
		// Such a project had no schedule. One added by hand since then goes on, without the order.
		if _, err := db.Exec(`UPDATE projects SET journeys=? WHERE id=?`, m, id); err != nil {
			return err
		}
	}
	return nil
}

// addColumns upgrades databases created before a column existed (CREATE TABLE IF NOT EXISTS keeps the old shape).
func addColumns(db *sql.DB) error {
	for _, c := range []struct{ table, name, def string }{
		{"projects", "ingest_token", "TEXT NOT NULL DEFAULT ''"},
		{"projects", "watch_changes", "INTEGER NOT NULL DEFAULT 0"},
		{"projects", "alert_email", "TEXT NOT NULL DEFAULT ''"},
		{"projects", "base_audit", "INTEGER NOT NULL DEFAULT 0"},
		{"audits", "for_project", "INTEGER REFERENCES projects(id) ON DELETE SET NULL"},
		{"audits", "request_email", "TEXT NOT NULL DEFAULT ''"},
		{"audits", "request_note", "TEXT NOT NULL DEFAULT ''"},
		{"audits", "requested_at", "INTEGER"},
		{"audits", "restarts", "INTEGER NOT NULL DEFAULT 0"},
		{"audits", "test_lead", "INTEGER NOT NULL DEFAULT 0"},
		{"audits", "seen", "TEXT NOT NULL DEFAULT '[]'"},
		{"scans", "allow_orders", "INTEGER NOT NULL DEFAULT 0"},
		{"scans", "outdated", "INTEGER NOT NULL DEFAULT 0"}, // the project changed while it ran
		{"audits", "product", "TEXT NOT NULL DEFAULT ''"},
		{"audits", "parts", "TEXT NOT NULL DEFAULT '[]'"},
		{"audits", "once", "TEXT NOT NULL DEFAULT ''"},
		{"scans", "parts", "TEXT NOT NULL DEFAULT '[]'"},
		{"scans", "setup", "TEXT NOT NULL DEFAULT ''"},         // what the scan was told to do, as a hash
		{"audits", "recheck_of", "INTEGER NOT NULL DEFAULT 0"}, // the audit it is compared with; that one may be deleted
		{"audits", "share_until", "INTEGER"},                   // the link of an audit of the owner always ends
		{"audits", "owner_key", "TEXT NOT NULL DEFAULT ''"},    // held by the browser that started a public audit
		{"projects", "timezone", "TEXT NOT NULL DEFAULT ''"},
		{"projects", "deploy_delay", "INTEGER NOT NULL DEFAULT 0"},
		{"projects", "paused_at", "INTEGER"},
		{"projects", "alert_stopped", "TEXT NOT NULL DEFAULT ''"},
		{"scans", "not_before", "INTEGER"},
		{"scans", "restarts", "INTEGER NOT NULL DEFAULT 0"},
		{"projects", "version", "INTEGER NOT NULL DEFAULT 0"},
		{"projects", "approved_at", "INTEGER"},
		{"projects", "approved_by", "TEXT NOT NULL DEFAULT ''"},
		{"plan_versions", "version", "INTEGER NOT NULL DEFAULT 0"},
		{"plan_versions", "base_url", "TEXT"}, // NULL: replaced by an older TagProof, which did not note it
		{"plan_versions", "devices", "TEXT"},
		{"plan_versions", "server_events", "INTEGER"},
		{"plan_versions", "approved_at", "INTEGER"},
		{"plan_versions", "approved_by", "TEXT NOT NULL DEFAULT ''"},
		{"scans", "plan_version", "INTEGER NOT NULL DEFAULT 0"},
		{"scans", "told", "INTEGER NOT NULL DEFAULT 1"}, // 0: finished, and its alerts are not queued yet
		{"recon_runs", "told", "INTEGER NOT NULL DEFAULT 1"},
		{"connections", "via", "TEXT NOT NULL DEFAULT ''"}, // how it got its key: '' made by hand | google | install
		{"projects", "workspace_id", "INTEGER NOT NULL DEFAULT 1 REFERENCES workspaces(id)"},
		{"audits", "workspace_id", "INTEGER NOT NULL DEFAULT 1 REFERENCES workspaces(id)"},
		{"audits", "approved_by", "TEXT NOT NULL DEFAULT ''"},
		{"audits", "approved_at", "INTEGER"},
		{"workspaces", "max_daily", "INTEGER NOT NULL DEFAULT 0"}, // audits within 24 hours, 0: no limit
	} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name=?`, c.table, c.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	// Links made before they had an end get one now.
	if _, err := db.Exec(`UPDATE audits SET share_until=? WHERE share_until IS NULL AND public=0 AND share_token != ''`, unix(time.Now().Add(ShareFor))); err != nil {
		return err
	}
	return numberVersions(db)
}

// markers makes the indexes and triggers that need the columns above. They go with a table that is written anew.
func markers(db *sql.DB) error {
	_, err := db.Exec(goneSchema + `CREATE UNIQUE INDEX IF NOT EXISTS projects_ingest ON projects(ingest_token) WHERE ingest_token != '';
CREATE INDEX IF NOT EXISTS scans_untold ON scans(id) WHERE told=0;
CREATE INDEX IF NOT EXISTS scans_finished ON scans(finished_at, status);
CREATE INDEX IF NOT EXISTS recon_runs_untold ON recon_runs(id) WHERE told=0;
CREATE TRIGGER IF NOT EXISTS scans_outdated AFTER UPDATE OF base_url, devices, journeys, plan ON projects
WHEN OLD.base_url<>NEW.base_url OR OLD.devices<>NEW.devices OR OLD.journeys<>NEW.journeys OR OLD.plan<>NEW.plan
BEGIN UPDATE scans SET outdated=1 WHERE project_id=NEW.id AND status='running'; END`)
	return err
}

func (s *Store) Close() error { return errors.Join(s.read.Close(), s.db.Close()) }

func unix(t time.Time) int64 { return t.UTC().UnixMilli() }

func fromUnix(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return unix(*t)
}

func NewToken() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- projects ----

const projectCols = `id, name, base_url, devices, journeys, plan, schedule, next_run_at, webhook_url, deploy_token, ingest_token, watch_changes, alert_email, created_at, updated_at, base_audit, version, approved_at, approved_by, timezone, deploy_delay, paused_at, alert_stopped, workspace_id`

func scanProject(row interface{ Scan(...any) error }) (*Project, error) {
	var p Project
	var devices string
	var next, approved, paused sql.NullInt64
	var created, updated int64
	err := row.Scan(&p.ID, &p.Name, &p.BaseURL, &devices, &p.Journeys, &p.Plan, &p.Schedule, &next, &p.WebhookURL, &p.DeployToken, &p.IngestToken, &p.WatchChanges, &p.AlertEmail, &created, &updated, &p.BaseAudit, &p.Version, &approved, &p.ApprovedBy, &p.Timezone, &p.DeployDelay, &paused, &p.AlertStopped, &p.WorkspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if devices != "" {
		p.Devices = strings.Split(devices, ",")
	}
	p.NextRunAt, p.ApprovedAt, p.PausedAt = fromUnix(next), fromUnix(approved), fromUnix(paused)
	p.CreatedAt = time.UnixMilli(created).UTC()
	p.UpdatedAt = time.UnixMilli(updated).UTC()
	return &p, nil
}

func (s *Store) CreateProject(ctx context.Context, p *Project) error {
	now := time.Now()
	p.WorkspaceID = home(ctx)
	if p.DeployToken == "" {
		p.DeployToken = NewToken()
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO projects (id, name, base_url, devices, journeys, plan, schedule, next_run_at, webhook_url, deploy_token, ingest_token, watch_changes, alert_email, created_at, updated_at, version, approved_at, approved_by, timezone, deploy_delay, workspace_id)
		 VALUES (`+newID("projects")+`,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?,?)`,
		p.Name, p.BaseURL, strings.Join(p.Devices, ","), p.Journeys, p.Plan, p.Schedule, nullTime(p.NextRunAt), p.WebhookURL, p.DeployToken, p.IngestToken, p.WatchChanges, p.AlertEmail, unix(now), unix(now), nullTime(p.ApprovedAt), p.ApprovedBy, p.Timezone, p.DeployDelay, p.WorkspaceID)
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	p.Version = 1
	p.CreatedAt, p.UpdatedAt = now.UTC(), now.UTC()
	return nil
}

var rePlacesOrder = regexp.MustCompile(`(?m)^[ \t-]*["']?places_order["']?[ \t]*:[ \t]*true\b`)

// PlacesOrder says that a journey of the project places an order. For what the pages show: the CLI decides.
func (p Project) PlacesOrder() bool { return rePlacesOrder.MatchString(p.Journeys) }

// dropPermission takes back the permission for an order from a waiting scan: it was given for other steps.
const dropPermission = `UPDATE scans SET allow_orders=0 WHERE status='queued' AND project_id IN (SELECT id FROM projects WHERE id=? AND (journeys<>? OR base_url<>?))`

// UpdateProject saves the settings. When they change what is checked, the version there was is kept.
func (s *Store) UpdateProject(ctx context.Context, p *Project) error {
	p.UpdatedAt = time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	was, err := scanProject(tx.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id=?`+inScope(ctx, "workspace_id"), p.ID))
	if err != nil {
		return err
	}
	p.Version, p.ApprovedAt, p.ApprovedBy = was.Version, was.ApprovedAt, was.ApprovedBy
	// The scheduler may have moved the next run since p was read, and other settings must not make it skip or repeat one.
	if p.PausedAt = was.PausedAt; p.PausedAt != nil {
		p.NextRunAt = nil
	} else if p.Schedule == was.Schedule && p.Timezone == was.Timezone {
		p.NextRunAt = was.NextRunAt
	}
	if !was.SameChecks(p) {
		if err := keepVersion(ctx, tx, was, "edit", p.UpdatedAt); err != nil {
			return err
		}
		p.Version, p.ApprovedAt, p.ApprovedBy = was.Version+1, nil, ""
	}
	if _, err := tx.ExecContext(ctx, dropPermission, p.ID, p.Journeys, p.BaseURL); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE projects SET name=?, base_url=?, devices=?, journeys=?, plan=?, schedule=?, next_run_at=?, webhook_url=?, ingest_token=?, watch_changes=?, alert_email=?, updated_at=?, version=?, approved_at=?, approved_by=?, timezone=?, deploy_delay=? WHERE id=?`,
		p.Name, p.BaseURL, strings.Join(p.Devices, ","), p.Journeys, p.Plan, p.Schedule, nullTime(p.NextRunAt), p.WebhookURL, p.IngestToken, p.WatchChanges, p.AlertEmail, unix(p.UpdatedAt), p.Version, nullTime(p.ApprovedAt), p.ApprovedBy, p.Timezone, p.DeployDelay, p.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.forgetWatch(ctx, p.ID, p.WatchChanges)
}

// SetAlerts changes only where alerts go.
func (s *Store) SetAlerts(ctx context.Context, id int64, webhook, email string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET webhook_url=?, alert_email=?, updated_at=? WHERE id=?`+inScope(ctx, "workspace_id"), webhook, email, unix(time.Now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetProject(ctx context.Context, id int64) (*Project, error) {
	return scanProject(s.read.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id=?`+inScope(ctx, "workspace_id"), id))
}

func (s *Store) ProjectByToken(ctx context.Context, token string) (*Project, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	return scanProject(s.read.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE deploy_token=?`, token))
}

// ProjectByIngestToken finds the project whose backend sends server-side events to /ingest/<token>.
func (s *Store) ProjectByIngestToken(ctx context.Context, token string) (*Project, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	return scanProject(s.read.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE ingest_token=?`, token))
}

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	return s.projects(ctx, `SELECT `+projectCols+` FROM projects WHERE 1=1`+inScope(ctx, "workspace_id")+` ORDER BY name`)
}

func (s *Store) projects(ctx context.Context, query string, args ...any) ([]Project, error) {
	rows, err := s.read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// DueProjects returns scheduled projects whose next run is at or before now.
func (s *Store) DueProjects(ctx context.Context, now time.Time) ([]Project, error) {
	return s.projects(ctx, `SELECT `+projectCols+` FROM projects WHERE schedule != '' AND paused_at IS NULL AND next_run_at IS NOT NULL AND next_run_at <= ?`, unix(now))
}

// ---- scans ----

const scanCols = `id, project_id, status, trigger, trigger_ref, queued_at, started_at, finished_at, runs, hits, errors, warnings, message, report_dir, allow_orders, parts, setup, plan_version, not_before, restarts`

func scanScan(row interface{ Scan(...any) error }) (*Scan, error) {
	var sc Scan
	var queued int64
	var started, finished, notBefore sql.NullInt64
	var parts string
	err := row.Scan(&sc.ID, &sc.ProjectID, &sc.Status, &sc.Trigger, &sc.TriggerRef, &queued, &started, &finished, &sc.Runs, &sc.Hits, &sc.Errors, &sc.Warnings, &sc.Message, &sc.ReportDir, &sc.AllowOrders, &parts, &sc.Setup, &sc.PlanVersion, &notBefore, &sc.Restarts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(parts), &sc.Parts); err != nil {
		return nil, err
	}
	sc.QueuedAt = time.UnixMilli(queued).UTC()
	sc.StartedAt, sc.FinishedAt, sc.NotBefore = fromUnix(started), fromUnix(finished), fromUnix(notBefore)
	return &sc, nil
}

// ClipRef limits the name of a change to 200 bytes, without cutting a character in half.
func ClipRef(s string) string {
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.ToValidUTF8(s, "")
}

// Enqueue adds a scan unless one is already waiting for the project
// (a burst of deploy webhooks should not pile up identical scans).
// It returns the queued scan and whether it was newly created. Such a scan never places an order.
func (s *Store) Enqueue(ctx context.Context, projectID int64, trigger, ref string) (*Scan, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	sc, created, err := enqueue(ctx, tx, projectID, trigger, ref, false)
	if err != nil {
		return nil, false, err
	}
	return sc, created, tx.Commit()
}

const orderSchema = `
-- Each confirmation of a test order, and the scan it was used for. Kept when the scan is gone: it is used up.
CREATE TABLE IF NOT EXISTS order_requests (
  key        TEXT PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  scan_id    INTEGER NOT NULL,
  at         INTEGER NOT NULL
);
`

var (
	// ErrOrderKey is returned for a confirmation without a key of its own.
	ErrOrderKey = errors.New("a test order needs a key that names this one confirmation (8 to 200 characters)")
	// ErrOrderUsed is returned for a key that was used elsewhere, or whose scan is gone.
	ErrOrderUsed = errors.New("this confirmation of a test order was used already")
)

// EnqueueManual is Enqueue for a person who presses a button: a scan that already runs with the same settings is the
// answer to that, so a second press does not start a second scan.
func (s *Store) EnqueueManual(ctx context.Context, projectID int64) (*Scan, bool, error) {
	sc, err := scanScan(s.read.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? AND status=? AND outdated=0 ORDER BY id DESC LIMIT 1`, projectID, StatusRunning))
	if !errors.Is(err, ErrNotFound) {
		return sc, false, err
	}
	return s.Enqueue(ctx, projectID, "manual", "")
}

// EnqueueOrder is Enqueue for a scan that may place the project's test order. Only for a request that says so: a
// schedule, a deploy or a change of the site is no permission. key names the confirmation: sent again, at any time and
// whatever became of the scan, it returns that scan. Another confirmation joins the order scan that is waiting or
// running, so a project never has two of them at once.
func (s *Store) EnqueueOrder(ctx context.Context, projectID int64, trigger, ref, key string) (*Scan, bool, error) {
	if len(key) < 8 || len(key) > 200 {
		return nil, false, ErrOrderKey
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var project, scan int64
	switch err := tx.QueryRowContext(ctx, `SELECT project_id, scan_id FROM order_requests WHERE key=?`, key).Scan(&project, &scan); {
	case err == nil:
		if project != projectID {
			return nil, false, ErrOrderUsed
		}
		sc, err := scanScan(tx.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE id=? AND project_id=?`, scan, projectID))
		if errors.Is(err, ErrNotFound) {
			err = ErrOrderUsed
		}
		return sc, false, err
	case !errors.Is(err, sql.ErrNoRows):
		return nil, false, err
	}
	created := false
	sc, err := scanScan(tx.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? AND allow_orders=1 AND status IN (?,?) ORDER BY id LIMIT 1`, projectID, StatusQueued, StatusRunning))
	if errors.Is(err, ErrNotFound) {
		sc, created, err = enqueue(ctx, tx, projectID, trigger, ref, true)
	}
	if err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO order_requests (key, project_id, scan_id, at) VALUES (?,?,?,?)`, key, projectID, sc.ID, unix(time.Now())); err != nil {
		return nil, false, err
	}
	return sc, created, tx.Commit()
}

func enqueue(ctx context.Context, tx *sql.Tx, projectID int64, trigger, ref string, order bool) (*Scan, bool, error) {
	existing, err := scanScan(tx.QueryRowContext(ctx,
		`SELECT `+scanCols+` FROM scans WHERE project_id=? AND status=? AND coalesce(not_before, 0)<=? ORDER BY id LIMIT 1`, projectID, StatusQueued, unix(time.Now())))
	if err == nil {
		// The waiting scan will also be the first one after this change: keep its name.
		if ref != "" && !strings.Contains(existing.TriggerRef, ref) {
			if existing.TriggerRef != "" {
				ref = existing.TriggerRef + ", " + ref
			}
			existing.Trigger, existing.TriggerRef = trigger, ClipRef(ref)
			if _, err := tx.ExecContext(ctx, `UPDATE scans SET trigger=?, trigger_ref=? WHERE id=?`, existing.Trigger, existing.TriggerRef, existing.ID); err != nil {
				return nil, false, err
			}
		}
		if order && !existing.AllowOrders {
			existing.AllowOrders = true
			if _, err := tx.ExecContext(ctx, `UPDATE scans SET allow_orders=1 WHERE id=?`, existing.ID); err != nil {
				return nil, false, err
			}
		}
		return existing, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	now := time.Now()
	res, err := tx.ExecContext(ctx, `INSERT INTO scans (id, project_id, status, trigger, trigger_ref, queued_at, allow_orders) VALUES (`+newID("scans")+`,?,?,?,?,?,?)`,
		projectID, StatusQueued, trigger, ref, unix(now), order)
	if err != nil {
		return nil, false, err
	}
	id, _ := res.LastInsertId()
	return &Scan{ID: id, ProjectID: projectID, Status: StatusQueued, Trigger: trigger, TriggerRef: ref, QueuedAt: now.UTC(), AllowOrders: order}, true, nil
}

// Claim marks a queued scan as running and returns it, or ErrNotFound when there is none that may run. The workspace with
// the least running goes first, so one with many sites does not hold up the others; within it, the oldest.
func (s *Store) Claim(ctx context.Context, worker string) (*Scan, error) {
	return scanScan(s.db.QueryRowContext(ctx,
		`UPDATE scans SET status=?, started_at=?, worker=?
		 WHERE id = (SELECT q.id FROM scans q JOIN projects p ON p.id = q.project_id
		             WHERE q.status=? AND coalesce(q.not_before, 0)<=?
		               -- server-side events are attributed by time, so one scan per such project at a time
		               AND (p.ingest_token = '' OR NOT EXISTS (SELECT 1 FROM scans r WHERE r.project_id = q.project_id AND r.status=?))
		               AND `+mayRun("p.workspace_id")+`
		             ORDER BY `+busy("p.workspace_id")+`, q.id LIMIT 1)
		 RETURNING `+scanCols, StatusRunning, unix(time.Now()), worker, StatusQueued, unix(time.Now()), StatusRunning))
}

// ScansAhead says how many scans run or wait since before this one, and how long recent ones took on average (two minutes
// when there are none yet). It is the most that can come first: the workspaces take turns, whoever has the fewest running.
func (s *Store) ScansAhead(ctx context.Context, sc *Scan) (n int, each time.Duration, err error) {
	var ms float64
	err = s.read.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM scans WHERE status=?1 OR (status=?2 AND id<?3 AND coalesce(not_before, 0)<=?4)),
		(SELECT coalesce(avg(d), 120000) FROM (SELECT finished_at-started_at AS d FROM scans WHERE status IN (?5,?6) AND finished_at>started_at ORDER BY id DESC LIMIT 20))`,
		StatusRunning, StatusQueued, sc.ID, unix(time.Now()), StatusPassed, StatusFailed).Scan(&n, &ms)
	return n, time.Duration(ms) * time.Millisecond, err
}

// MaybeOrdered goes with a scan that was allowed to place an order and did not end properly.
const MaybeOrdered = "The test order may have been placed already: look in the shop before you allow another one"

// RecoverInterrupted takes care of the scans that ran when the server stopped. They wait again, once, so that a server that
// is stopped by a site is not stopped by it again and again. A scan that was allowed to place an order is not repeated: it
// ends with an error, and that is told. One with a successor in the queue ends without a word.
func (s *Store) RecoverInterrupted(ctx context.Context) (again, failed int64, err error) {
	const next = `EXISTS (SELECT 1 FROM scans n WHERE n.project_id=scans.project_id AND n.status=?2)`
	res, err := s.db.ExecContext(ctx, `UPDATE scans SET status=?2, started_at=NULL, parts='[]', restarts=restarts+1 WHERE status=?1 AND restarts=0 AND allow_orders=0 AND NOT `+next, StatusRunning, StatusQueued)
	if err != nil {
		return 0, 0, err
	}
	again, _ = res.RowsAffected()
	const stopped = "The server stopped while this scan was running"
	res, err = s.db.ExecContext(ctx, `UPDATE scans SET status=?3, finished_at=?4, message=?5 WHERE status=?1 AND allow_orders=0 AND `+next, StatusRunning, StatusQueued, StatusError, unix(time.Now()), stopped+". The next one is in the queue.")
	if err != nil {
		return again, 0, err
	}
	failed, _ = res.RowsAffected()
	rows, err := s.read.QueryContext(ctx, `SELECT id, allow_orders FROM scans WHERE status=? ORDER BY id`, StatusRunning)
	if err != nil {
		return again, failed, err
	}
	why := map[int64]string{}
	for rows.Next() {
		var id int64
		var orders bool
		if err := rows.Scan(&id, &orders); err != nil {
			rows.Close()
			return again, failed, err
		}
		if why[id] = stopped + ", for the second time. Start it again when the server is not busy."; orders {
			why[id] = stopped + ". " + MaybeOrdered + "."
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return again, failed, err
	}
	for id, msg := range why {
		if err := s.FailScan(ctx, id, msg, ""); err != nil {
			return again, failed, err
		}
		failed++
	}
	return again, failed, nil
}

// ScanSetup records the settings a scan runs with.
func (s *Store) ScanSetup(ctx context.Context, id int64, setup string, version int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE scans SET setup=?, plan_version=? WHERE id=?`, setup, version, id)
	return err
}

// FailScan records that a scan could not run.
func (s *Store) FailScan(ctx context.Context, id int64, msg, reportDir string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := unlessCancelled(tx.ExecContext(ctx, `UPDATE scans SET status=?, finished_at=?, message=?, report_dir=?, told=0 WHERE id=? AND status<>?`,
		StatusError, unix(time.Now()), msg, reportDir, id, StatusCancelled)); err != nil {
		return err
	}
	sc, err := scanScan(tx.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE id=?`, id))
	if err != nil {
		return err
	}
	if err := followFailure(ctx, tx, sc, msg); err != nil {
		return err
	}
	return tx.Commit()
}

// ScanStatus is how a finished report is recorded.
func ScanStatus(rep *report.Report) string {
	switch {
	case rep.Summary.Status == StatusIncomplete: // first: not checked is never passed
		return StatusIncomplete
	case rep.Summary.Passed:
		return StatusPassed
	}
	return StatusFailed
}

// CompleteScan stores a finished report: summary, findings and event volumes, in one transaction.
func (s *Store) CompleteScan(ctx context.Context, id int64, rep *report.Report, reportDir string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status := ScanStatus(rep)
	if err := unlessCancelled(tx.ExecContext(ctx, `UPDATE scans SET status=?, finished_at=?, runs=?, hits=?, errors=?, warnings=?, report_dir=?, message='', told=0 WHERE id=? AND status<>?`,
		status, unix(time.Now()), rep.Summary.Runs, rep.Summary.Hits, rep.Summary.Errors, rep.Summary.Warnings, reportDir, id, StatusCancelled)); err != nil {
		return err
	}
	for _, i := range rep.Issues {
		var step any
		if i.StepIndex != nil {
			step = *i.StepIndex
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO issues (scan_id, fingerprint, rule, severity, journey, device, step_index, plan_event, message) VALUES (?,?,?,?,?,?,?,?,?)`,
			id, i.Key(), i.Rule, i.Severity, i.Journey, i.Device, step, i.PlanEvent, i.Message); err != nil {
			return err
		}
	}
	for _, run := range rep.Runs {
		counts := map[[2]string]int{}
		for _, h := range run.Hits {
			counts[[2]string{h.Destination, h.Event}]++
		}
		for k, n := range counts {
			if _, err := tx.ExecContext(ctx, `INSERT INTO event_counts (scan_id, journey, device, destination, event, count) VALUES (?,?,?,?,?,?)
				ON CONFLICT DO UPDATE SET count = count + excluded.count`,
				id, run.Journey, run.Device, k[0], k[1], n); err != nil {
				return err
			}
		}
	}
	sc, err := scanScan(tx.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE id=?`, id))
	if err != nil {
		return err
	}
	if err := follow(ctx, tx, sc, rep); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetScan(ctx context.Context, id int64) (*Scan, error) {
	return scanScan(s.read.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE id=?`+ofScope(ctx, "project_id"), id))
}

func (s *Store) ListScans(ctx context.Context, projectID int64, limit int) ([]Scan, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.read.QueryContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? ORDER BY id DESC LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Scan
	for rows.Next() {
		sc, err := scanScan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sc)
	}
	return out, rows.Err()
}

// ScansBetween returns the scans asked for between the two times, the oldest first.
func (s *Store) ScansBetween(ctx context.Context, projectID int64, from, to time.Time) ([]Scan, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? AND queued_at BETWEEN ? AND ? ORDER BY queued_at, id LIMIT 500`, projectID, unix(from), unix(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Scan
	for rows.Next() {
		sc, err := scanScan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sc)
	}
	return out, rows.Err()
}

// CountScans says how many scans a project has.
func (s *Store) CountScans(ctx context.Context, projectID int64) (n int, err error) {
	err = s.read.QueryRowContext(ctx, `SELECT count(*) FROM scans WHERE project_id=?`, projectID).Scan(&n)
	return n, err
}

// LatestScan returns the newest scan of a project, or ErrNotFound.
func (s *Store) LatestScan(ctx context.Context, projectID int64) (*Scan, error) {
	return scanScan(s.read.QueryRowContext(ctx, `SELECT `+scanCols+` FROM scans WHERE project_id=? ORDER BY id DESC LIMIT 1`, projectID))
}

// PreviousCompleted returns the newest passed/failed scan of the project older than scanID.
func (s *Store) PreviousCompleted(ctx context.Context, projectID, scanID int64) (*Scan, error) {
	return scanScan(s.read.QueryRowContext(ctx,
		`SELECT `+scanCols+` FROM scans WHERE project_id=? AND id<? AND status IN (?,?) ORDER BY id DESC LIMIT 1`,
		projectID, scanID, StatusPassed, StatusFailed))
}

func (s *Store) Findings(ctx context.Context, scanID int64) ([]diff.Finding, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT fingerprint, rule, severity, message, journey, device, plan_event, coalesce(step_index+1, 0) FROM issues WHERE scan_id=? ORDER BY rowid`, scanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []diff.Finding
	for rows.Next() {
		var f diff.Finding
		if err := rows.Scan(&f.Fingerprint, &f.Rule, &f.Severity, &f.Message, &f.Journey, &f.Device, &f.Event, &f.Step); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// EventVolume is how often one event was captured in one scan.
type EventVolume struct {
	ScanID      int64  `json:"scan_id"`
	Destination string `json:"destination"`
	Event       string `json:"event"`
	Count       int    `json:"count"`
}

// EventVolumes returns per-scan event counts for the last `limit` completed scans of a project, oldest first.
func (s *Store) EventVolumes(ctx context.Context, projectID int64, limit int) ([]EventVolume, error) {
	if limit <= 0 || limit > 500 {
		limit = 30
	}
	rows, err := s.read.QueryContext(ctx, `
		SELECT e.scan_id, e.destination, e.event, SUM(e.count)
		FROM event_counts e
		WHERE e.scan_id IN (SELECT id FROM scans WHERE project_id=? AND status IN (?,?) ORDER BY id DESC LIMIT ?)
		GROUP BY e.scan_id, e.destination, e.event
		ORDER BY e.scan_id, e.destination, e.event`, projectID, StatusPassed, StatusFailed, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventVolume
	for rows.Next() {
		var v EventVolume
		if err := rows.Scan(&v.ScanID, &v.Destination, &v.Event, &v.Count); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
