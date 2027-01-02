package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Audits check a site from its address alone. They belong to no project; one can be turned into a project.

const auditSchema = `
CREATE TABLE IF NOT EXISTS audits (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  url         TEXT NOT NULL,
  status      TEXT NOT NULL,
  public      INTEGER NOT NULL DEFAULT 0,
  progress    INTEGER NOT NULL DEFAULT 0,
  stage       TEXT NOT NULL DEFAULT '',
  message     TEXT NOT NULL DEFAULT '',
  errors      INTEGER NOT NULL DEFAULT 0,
  warnings    INTEGER NOT NULL DEFAULT 0,
  areas       TEXT NOT NULL DEFAULT '[]',
  share_token TEXT NOT NULL DEFAULT '',
  project_id  INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  report_dir  TEXT NOT NULL DEFAULT '',
  queued_at   INTEGER NOT NULL,
  started_at  INTEGER,
  finished_at INTEGER
);
CREATE INDEX IF NOT EXISTS audits_queue ON audits(status, id);
CREATE UNIQUE INDEX IF NOT EXISTS audits_share ON audits(share_token) WHERE share_token != '';
CREATE TABLE IF NOT EXISTS free_audits (
  audit_id INTEGER PRIMARY KEY REFERENCES audits(id) ON DELETE CASCADE,
  visitor TEXT NOT NULL,
  expires INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS free_audits_visitor ON free_audits(visitor,expires);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

const (
	AuditQueued  = "queued"
	AuditRunning = "running"
	AuditDone    = "done"
	AuditError   = "error"
)

// ErrQueueFull is returned when too many public audits are waiting.
var ErrQueueFull = errors.New("too many audits are waiting")

// AuditArea is the result of one part of an audit: consent, shop events, ...
type AuditArea struct {
	Area   string `json:"area"`
	Status string `json:"status"` // pass | warning | fail | skipped
	Note   string `json:"note"`
}

type Audit struct {
	ID       int64       `json:"id"`
	URL      string      `json:"url"`
	Product  string      `json:"product,omitempty"` // address of the product a person picked; empty: the audit looks for one
	Status   string      `json:"status"`
	Public   bool        `json:"public"` // asked for by a visitor without an account
	Progress int         `json:"progress"`
	Stage    string      `json:"stage,omitempty"`
	Message  string      `json:"message,omitempty"`
	Errors   int         `json:"errors"`
	Warnings int         `json:"warnings"`
	Areas    []AuditArea `json:"areas"`
	TestLead bool        `json:"test_lead,omitempty"` // the owner asked to send one enquiry through the contact form
	Seen     []string    `json:"seen,omitempty"`      // facts known while the audit still runs
	// RequestEmail is set when the visitor asked for daily checks: who to answer, and what they wrote.
	RequestEmail string     `json:"request_email,omitempty"`
	RequestNote  string     `json:"request_note,omitempty"`
	RequestedAt  *time.Time `json:"requested_at,omitempty"`

	ShareToken string `json:"-"`
	// ShareUntil is when the share link ends; nil for a standard visitor audit, set for free audits.
	ShareUntil *time.Time `json:"share_until,omitempty"`
	// OwnerKey is known to the browser that started a public audit. The link alone only shows the report.
	OwnerKey   string     `json:"-"`
	ProjectID  int64      `json:"project_id,omitempty"`
	ForProject int64      `json:"for_project,omitempty"` // looks for new checks for this project
	ReportDir  string     `json:"-"`
	QueuedAt   time.Time  `json:"queued_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`

	Parts     []Part `json:"parts,omitempty"`
	RecheckOf int64  `json:"recheck_of,omitempty"` // the earlier audit this one is compared with
	// WorkspaceID is whose it is. What visitors ask for belongs to the first one.
	WorkspaceID int64 `json:"workspace_id"`
	// ApprovedBy read the report and said that it can go out. It is for the team: the report itself does not say it.
	ApprovedBy string     `json:"approved_by,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	Restarts   int        `json:"-"` // the server stopped during it and it began again
}

// Active says the audit is still waiting or running.
func (a Audit) Active() bool { return a.Status == AuditQueued || a.Status == AuditRunning }
func (a Audit) Done() bool   { return a.Status == AuditDone }

// ShareFor is how long a share link works when nothing else is said.
const ShareFor = 30 * 24 * time.Hour

// ErrLinkEnded is returned for a share link whose time is over.
var ErrLinkEnded = errors.New("this link has ended")

// ShareEnded says that the audit had a share link and its time is over.
func (a Audit) ShareEnded(now time.Time) bool {
	return a.ShareToken != "" && a.ShareUntil != nil && !now.Before(*a.ShareUntil)
}

// Asked says a visitor waits for an answer about daily checks.
func (a Audit) Asked() bool { return a.RequestedAt != nil }

const auditCols = `id, url, status, public, progress, stage, message, errors, warnings, areas, share_token, project_id, report_dir, queued_at, started_at, finished_at, test_lead, seen, request_email, request_note, requested_at, for_project, product, parts, restarts, recheck_of, share_until, owner_key, workspace_id, approved_by, approved_at`

func scanAudit(row interface{ Scan(...any) error }) (*Audit, error) {
	var a Audit
	var areas, seen, parts string
	var queued int64
	var project, started, finished, requested, forProject, shareUntil, approved sql.NullInt64
	err := row.Scan(&a.ID, &a.URL, &a.Status, &a.Public, &a.Progress, &a.Stage, &a.Message, &a.Errors, &a.Warnings, &areas,
		&a.ShareToken, &project, &a.ReportDir, &queued, &started, &finished, &a.TestLead, &seen, &a.RequestEmail, &a.RequestNote, &requested, &forProject, &a.Product, &parts, &a.Restarts, &a.RecheckOf, &shareUntil, &a.OwnerKey, &a.WorkspaceID, &a.ApprovedBy, &approved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(areas), &a.Areas); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(seen), &a.Seen); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(parts), &a.Parts); err != nil {
		return nil, err
	}
	a.ProjectID, a.ForProject, a.RequestedAt, a.ShareUntil, a.ApprovedAt = project.Int64, forProject.Int64, fromUnix(requested), fromUnix(shareUntil), fromUnix(approved)
	a.QueuedAt, a.StartedAt, a.FinishedAt = time.UnixMilli(queued).UTC(), fromUnix(started), fromUnix(finished)
	return &a, nil
}

// EnqueueAudit queues an audit. The same address waiting or running already is returned instead of queued twice,
// except for public audits: each visitor gets a private link of their own.
func (s *Store) EnqueueAudit(ctx context.Context, url string) (*Audit, bool, error) {
	return s.EnqueueOwnAudit(ctx, url, "", false)
}

// EnqueueOwnAudit is EnqueueAudit for a signed-in user, who may also pick the product (or "") and ask to send one test enquiry.
func (s *Store) EnqueueOwnAudit(ctx context.Context, url, product string, testLead bool) (*Audit, bool, error) {
	a, err := scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE url=? AND status IN (?,?) AND public=0 AND for_project IS NULL AND test_lead=? AND product=? AND workspace_id=? ORDER BY id LIMIT 1`, url, AuditQueued, AuditRunning, testLead, product, home(ctx)))
	if err == nil {
		return a, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	if err := s.room(ctx, home(ctx)); err != nil {
		return nil, false, err
	}
	a, err = scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, queued_at, test_lead, product, workspace_id) VALUES (?,?,?,?,?,?) RETURNING `+auditCols, url, AuditQueued, unix(time.Now()), testLead, product, home(ctx)))
	if err == nil {
		err = s.noteStart(ctx, a)
	}
	return a, err == nil, err
}

// EnqueueRecheck audits the site of a finished audit once more, to be compared with it. Asked for again while that
// waits or runs, it returns the same one. It never sends a test enquiry.
func (s *Store) EnqueueRecheck(ctx context.Context, base *Audit) (*Audit, bool, error) {
	a, err := scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE recheck_of=? AND public=0 AND status IN (?,?) ORDER BY id LIMIT 1`, base.ID, AuditQueued, AuditRunning))
	if !errors.Is(err, ErrNotFound) {
		return a, false, err
	}
	if err := s.room(ctx, base.WorkspaceID); err != nil {
		return nil, false, err
	}
	a, err = scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, queued_at, product, recheck_of, workspace_id) SELECT ?1,?2,?3,?4,?5,?7
		WHERE NOT EXISTS (SELECT 1 FROM audits WHERE recheck_of=?5 AND public=0 AND status IN (?2,?6)) RETURNING `+auditCols,
		base.URL, AuditQueued, unix(time.Now()), base.Product, base.ID, AuditRunning, base.WorkspaceID))
	if err == nil {
		err = s.noteStart(ctx, a)
	}
	if !errors.Is(err, ErrNotFound) {
		return a, err == nil, err
	}
	a, err = scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE recheck_of=? AND public=0 AND status IN (?,?) ORDER BY id LIMIT 1`, base.ID, AuditQueued, AuditRunning))
	return a, false, err
}

// EnqueuePublicAudit queues an audit for a visitor, reachable only by its random link.
// maxWaiting limits how many public audits may wait at once. once names the form it was sent from ("" when unknown):
// the same form sent twice makes one audit. recheckOf is the audit to compare it with, or 0.
func (s *Store) EnqueuePublicAudit(ctx context.Context, url, product string, maxWaiting int, once string, recheckOf int64) (*Audit, error) {
	a, err := scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, public, share_token, queued_at, product, once, recheck_of, owner_key)
		SELECT ?1,?2,1,?3,?4,?5,?6,?8,?9 WHERE (SELECT count(*) FROM audits WHERE public=1 AND status=?2) < ?7
			AND (?6='' OR NOT EXISTS (SELECT 1 FROM audits WHERE public=1 AND once=?6 AND url=?1 AND product=?5)) RETURNING `+auditCols,
		url, AuditQueued, NewToken(), unix(time.Now()), product, once, maxWaiting, recheckOf, NewToken()))
	if errors.Is(err, ErrNotFound) {
		if a, err := s.PublicAuditOnce(ctx, url, product, once); err == nil {
			return a, nil
		}
	}
	if errors.Is(err, ErrNotFound) {
		return nil, ErrQueueFull
	}
	return a, err
}

var ErrFreeAuditLimit = errors.New("free audit quota reached")

// EnqueueFreeAudit charges only successfully queued jobs. The same transaction
// checks the rolling quota, reserves a queue position and sets link expiry.
func (s *Store) EnqueueFreeAudit(ctx context.Context, url, product string, maxWaiting int, once string, recheckOf int64, visitor string, now time.Time) (*Audit, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if once != "" {
		a, err := scanAudit(tx.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE public=1 AND share_token!='' AND once=? AND url=? AND product=? AND share_until>?`, once, url, product, unix(now)))
		if !errors.Is(err, ErrNotFound) {
			return a, err
		}
	}
	var taken, waiting int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM free_audits WHERE visitor=? AND expires>?`, visitor, unix(now)).Scan(&taken); err != nil {
		return nil, err
	}
	if taken >= 2 {
		return nil, ErrFreeAuditLimit
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM audits WHERE public=1 AND status=?`, AuditQueued).Scan(&waiting); err != nil {
		return nil, err
	}
	if waiting >= maxWaiting {
		return nil, ErrQueueFull
	}
	expiry := unix(now.Add(24 * time.Hour))
	a, err := scanAudit(tx.QueryRowContext(ctx, `INSERT INTO audits (url,status,public,share_token,queued_at,product,once,recheck_of,owner_key,share_until)
 VALUES(?,?,1,?,?,?,?,?,?,?) RETURNING `+auditCols, url, AuditQueued, NewToken(), unix(now), product, once, recheckOf, NewToken(), expiry))
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO free_audits(audit_id,visitor,expires) VALUES(?,?,?)`, a.ID, visitor, expiry); err != nil {
		return nil, err
	}
	return a, tx.Commit()
}

// PublicAuditOnce finds the audit that this very form already started.
func (s *Store) PublicAuditOnce(ctx context.Context, url, product, once string) (*Audit, error) {
	if once == "" {
		return nil, ErrNotFound
	}
	return scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE public=1 AND once=? AND url=? AND product=? ORDER BY id LIMIT 1`, once, url, product))
}

// ClaimAudit takes the next audit. Those of people who signed in go before public ones, and of these the workspace with
// the least running goes first.
func (s *Store) ClaimAudit(ctx context.Context) (*Audit, error) {
	return scanAudit(s.db.QueryRowContext(ctx,
		`UPDATE audits SET status=?, started_at=?, progress=0, stage='Starting the browser' WHERE id = (SELECT q.id FROM audits q WHERE q.status=? AND NOT EXISTS (SELECT 1 FROM free_audits WHERE audit_id=q.id AND expires<=?2) AND `+mayRun("q.workspace_id")+` ORDER BY q.public, `+busy("q.workspace_id")+`, q.id LIMIT 1) RETURNING `+auditCols,
		AuditRunning, unix(time.Now()), AuditQueued))
}

func (s *Store) AuditProgress(ctx context.Context, id int64, progress int, stage string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET progress=?, stage=? WHERE id=? AND status=?`, progress, stage, id, AuditRunning)
	return err
}

// AuditSeen adds a fact to a running audit, for the person who waits.
func (s *Store) AuditSeen(ctx context.Context, id int64, fact string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET seen=json_insert(seen, '$[#]', ?) WHERE id=? AND status=?`, fact, id, AuditRunning)
	return err
}

// AuditDuration is how long recent audits took on average; 90 seconds when there are none yet.
func (s *Store) AuditDuration(ctx context.Context) (time.Duration, error) {
	var ms float64
	err := s.read.QueryRowContext(ctx, `SELECT coalesce(avg(d), 90000) FROM (SELECT finished_at - started_at AS d FROM audits
		WHERE status=? AND started_at IS NOT NULL AND finished_at > started_at ORDER BY id DESC LIMIT 20)`, AuditDone).Scan(&ms)
	return time.Duration(ms) * time.Millisecond, err
}

// RecentPublicAudit finds a finished public audit of the same address and product that is younger than since. Not one
// that is compared with an earlier audit: that is between its visitor and the site.
func (s *Store) RecentPublicAudit(ctx context.Context, url, product string, since time.Time) (*Audit, error) {
	return scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE public=1 AND status=? AND rtrim(url, '/')=rtrim(?, '/') AND product=? AND recheck_of=0 AND id NOT IN (SELECT audit_id FROM free_audits) AND finished_at > ?
		ORDER BY finished_at DESC LIMIT 1`, AuditDone, url, product, unix(since)))
}

// AddPublicCopy records a finished audit for another visitor, with a private link of its own. copyFiles gets the new
// id and returns the report folder; when it fails nothing is kept.
func (s *Store) AddPublicCopy(ctx context.Context, from *Audit, once string, copyFiles func(id int64) (string, error)) (*Audit, error) {
	areas, err := json.Marshal(from.Areas)
	if err != nil {
		return nil, err
	}
	var started, finished any
	if from.StartedAt != nil {
		started = unix(*from.StartedAt)
	}
	if from.FinishedAt != nil {
		finished = unix(*from.FinishedAt)
	}
	a, err := scanAudit(s.db.QueryRowContext(ctx, `INSERT INTO audits (url, status, public, progress, errors, warnings, areas, share_token, queued_at, started_at, finished_at, product, once, owner_key)
		VALUES (?,?,1,100,?,?,?,?,?,?,?,?,?,?) RETURNING `+auditCols, from.URL, AuditDone, from.Errors, from.Warnings, string(areas), NewToken(), unix(time.Now()), started, finished, from.Product, once, NewToken()))
	if err != nil {
		return nil, err
	}
	dir, err := copyFiles(a.ID)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `UPDATE audits SET report_dir=? WHERE id=?`, dir, a.ID)
	}
	if err != nil {
		_, _ = s.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM audits WHERE id=?`, a.ID)
		return nil, err
	}
	a.ReportDir = dir
	return a, nil
}

func (s *Store) FailAudit(ctx context.Context, id int64, msg, dir string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET status=?, finished_at=?, message=?, report_dir=? WHERE id=?`, AuditError, unix(time.Now()), msg, dir, id)
	return err
}

func (s *Store) CompleteAudit(ctx context.Context, id int64, errs, warnings int, areas []AuditArea, dir string) error {
	if areas == nil {
		areas = []AuditArea{}
	}
	b, err := json.Marshal(areas)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE audits SET status=?, finished_at=?, progress=100, stage='', message='', errors=?, warnings=?, areas=?, report_dir=? WHERE id=?`,
		AuditDone, unix(time.Now()), errs, warnings, string(b), dir, id)
	return err
}

func (s *Store) GetAudit(ctx context.Context, id int64) (*Audit, error) {
	return scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE id=?`+inScope(ctx, "workspace_id"), id))
}

// AuditByShareToken finds the audit of a share link. ErrLinkEnded: there was one, and its time is over.
func (s *Store) AuditByShareToken(ctx context.Context, token string) (*Audit, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	a, err := scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE share_token=?`, token))
	if err == nil && a.ShareEnded(time.Now()) {
		return nil, ErrLinkEnded
	}
	return a, err
}

func (s *Store) audits(ctx context.Context, query string, args ...any) ([]Audit, error) {
	rows, err := s.read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Audit{}
	for rows.Next() {
		a, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ListAudits returns the newest audits first.
func (s *Store) ListAudits(ctx context.Context, limit int) ([]Audit, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.audits(ctx, `SELECT `+auditCols+` FROM audits WHERE 1=1`+inScope(ctx, "workspace_id")+` ORDER BY id DESC LIMIT ?`, limit)
}

// LatestPrivateAudit selects one workspace report even after a burst of public submissions.
func (s *Store) LatestPrivateAudit(ctx context.Context) (*Audit, error) {
	return scanAudit(s.read.QueryRowContext(ctx, `SELECT `+auditCols+` FROM audits WHERE public=0`+inScope(ctx, "workspace_id")+` ORDER BY id DESC LIMIT 1`))
}

// AuditHistory limits the comparison to the same workspace, requested URL,
// product selection and lead test. A public visit never becomes workspace history.
func (s *Store) AuditHistory(ctx context.Context, a *Audit) ([]Audit, error) {
	if a.Public || !a.Done() {
		return nil, nil
	}
	return s.audits(ctx, `SELECT `+auditCols+` FROM audits
 WHERE workspace_id=? AND public=0 AND status=? AND url=? AND product=? AND test_lead=? AND id<=?`+inScope(ctx, "workspace_id")+`
 ORDER BY id DESC LIMIT 6`, a.WorkspaceID, AuditDone, a.URL, a.Product, a.TestLead, a.ID)
}

// Rechecked says whether a later audit was compared with this one.
func (s *Store) Rechecked(ctx context.Context, id int64) (bool, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT count(*) FROM audits WHERE recheck_of=? AND status=?`+inScope(ctx, "workspace_id"), id, AuditDone).Scan(&n)
	return n > 0, err
}

// AuditsAhead counts the audits that will run before this queued one.
func (s *Store) AuditsAhead(ctx context.Context, a *Audit) (int, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT count(*) FROM audits WHERE status=? OR (status=? AND (public < ? OR (public = ? AND id < ?)))`,
		AuditRunning, AuditQueued, a.Public, a.Public, a.ID).Scan(&n)
	return n, err
}

// ShareAudit gives an audit a public link that works until the given time, or with nil turns its link off.
// A link that still works is kept and only gets the new end; one that is over or was turned off never works again.
func (s *Store) ShareAudit(ctx context.Context, id int64, until *time.Time) (*Audit, error) {
	if until == nil {
		return scanAudit(s.db.QueryRowContext(ctx, `UPDATE audits SET share_token='', share_until=CASE WHEN id IN (SELECT audit_id FROM free_audits) THEN share_until END WHERE id=?`+inScope(ctx, "workspace_id")+` RETURNING `+auditCols, id))
	}
	return scanAudit(s.db.QueryRowContext(ctx, `UPDATE audits SET share_until=?1,
		share_token=CASE WHEN share_token != '' AND coalesce(share_until, ?2) >= ?2 THEN share_token ELSE ?3 END WHERE id=?4 AND id NOT IN (SELECT audit_id FROM free_audits)`+inScope(ctx, "workspace_id")+` RETURNING `+auditCols,
		unix(*until), unix(time.Now()), NewToken(), id))
}

// RequestMonitoring notes that the visitor of a public audit wants daily checks. Asking again replaces the first request.
func (s *Store) RequestMonitoring(ctx context.Context, id int64, email, note string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET request_email=?, request_note=?, requested_at=? WHERE id=? AND public=1`, email, note, unix(time.Now()), id)
	return err
}

// DropRequest forgets such a request and the address in it.
func (s *Store) DropRequest(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET request_email='', request_note='', requested_at=NULL WHERE id=?`+inScope(ctx, "workspace_id"), id)
	if err != nil {
		return err
	}
	return s.forget(ctx)
}

// OpenRequests counts the visitors who wait for an answer.
func (s *Store) OpenRequests(ctx context.Context) (int, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT count(*) FROM audits WHERE requested_at IS NOT NULL`+inScope(ctx, "workspace_id")).Scan(&n)
	return n, err
}

func (s *Store) LinkAudit(ctx context.Context, id, projectID int64) error {
	// A request for these checks is answered now. The address stays, so that the owner can still write to it.
	_, err := s.db.ExecContext(ctx, `UPDATE audits SET project_id=?, requested_at=NULL WHERE id=?`+inScope(ctx, "workspace_id"), projectID, id)
	return err
}

// DeleteAudit removes a finished or waiting audit and returns its report folder. A running one is refused.
func (s *Store) DeleteAudit(ctx context.Context, id int64) (string, error) {
	var dir string
	err := s.db.QueryRowContext(ctx, `DELETE FROM audits WHERE id=? AND status != ?`+inScope(ctx, "workspace_id")+` RETURNING report_dir`, id, AuditRunning).Scan(&dir)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return dir, s.forget(ctx)
}

// OldPublicAudits includes expired free reports and abandoned requests, but never an active worker.
func (s *Store) OldPublicAudits(ctx context.Context, before, now time.Time) ([]Audit, error) {
	return s.audits(ctx, `SELECT `+auditCols+` FROM audits WHERE public=1 AND ((status IN (?,?) AND finished_at < ?) OR (status!=? AND id IN (SELECT audit_id FROM free_audits WHERE expires<=?))) LIMIT 100`, AuditDone, AuditError, unix(before), AuditRunning, unix(now))
}

// RecoverInterruptedAudits puts audits left running by a stopped server back in the queue: somebody is waiting for
// the result. Once only, so that a site that brings the server down does not do it again and again.
// A test enquiry may have been sent already, so the second run sends none.
func (s *Store) RecoverInterruptedAudits(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE audits SET restarts=restarts+1, progress=0, stage='', seen='[]', test_lead=0, parts=CASE WHEN restarts=0 THEN '[]' ELSE parts END,
		status=CASE WHEN restarts=0 THEN ? ELSE ? END, started_at=CASE WHEN restarts=0 THEN NULL ELSE started_at END,
		finished_at=CASE WHEN restarts=0 THEN NULL ELSE ? END,
		message=CASE WHEN restarts=0 THEN '' ELSE 'The server stopped twice during this audit. Run it again later.' END
		WHERE status=?`, AuditQueued, AuditError, unix(time.Now()), AuditRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ofWorkspace is the name a setting is kept under. The first workspace has the names there were before there were others.
func ofWorkspace(ctx context.Context, key string) string {
	if id := home(ctx); id != FirstWorkspace {
		return fmt.Sprintf("%d/%s", id, key)
	}
	return key
}

// Setting returns a setting of the workspace, "" when it was never set.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.read.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, ofWorkspace(ctx, key)).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, ofWorkspace(ctx, key), value)
	return err
}
