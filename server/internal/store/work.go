package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Who in a workspace looks after a problem, and what they note about it. Both are for the people who do the work: nothing
// here goes into a report, a shared link, an alert or an answer to a viewer.

const workSchema = `
CREATE TABLE IF NOT EXISTS tasks (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  project_id   INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  audit_id     INTEGER REFERENCES audits(id) ON DELETE CASCADE,
  topic        TEXT NOT NULL,    -- the fingerprint of a problem of the project; '' for an audit as a whole
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  given_by     TEXT NOT NULL,
  at           INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS tasks_one ON tasks(coalesce(project_id, 0), coalesce(audit_id, 0), topic);
CREATE TABLE IF NOT EXISTS notes (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  project_id   INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  audit_id     INTEGER REFERENCES audits(id) ON DELETE CASCADE,
  topic        TEXT NOT NULL,
  user_id      INTEGER REFERENCES users(id) ON DELETE SET NULL, -- NULL: a program, the server token, or somebody who left
  who          TEXT NOT NULL,
  at           INTEGER NOT NULL,
  text         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS notes_of ON notes(project_id, audit_id, topic, id);
`

// Subject is what somebody looks after: a problem of a project, by its fingerprint, or an audit. A problem that comes back
// is the same subject, so what was found out the last time is still there.
type Subject struct {
	Project, Audit int64
	Topic          string
}

// Task says who looks after something.
type Task struct {
	UserID  int64     `json:"user_id"`
	Name    string    `json:"name"`
	GivenBy string    `json:"given_by"`
	At      time.Time `json:"at"`
}

// Remark is a note on something.
type Remark struct {
	ID     int64     `json:"id"`
	UserID int64     `json:"-"`
	Who    string    `json:"who"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
}

// Work is what the team keeps about one subject.
type Work struct {
	Task  *Task    `json:"assignee"`
	Notes []Remark `json:"notes"`
}

// MaxNotes is how many notes one subject can have.
const MaxNotes = 200

var (
	// ErrNoWorker is returned for somebody who is no member, or may only read.
	ErrNoWorker = errors.New("only a member who may run and change checks can look after it")
	// ErrManyNotes is returned when a subject has MaxNotes notes.
	ErrManyNotes = errors.New("there are 200 notes on this already. Delete some first")
)

const ofSubject = `coalesce(project_id, 0)=? AND coalesce(audit_id, 0)=? AND topic=?`

// Assign gives something to a member of the workspace, or with 0 to nobody. The caller has checked that the subject is one
// of this workspace.
func (s *Store) Assign(ctx context.Context, workspace int64, sub Subject, user int64, by string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE `+ofSubject, sub.Project, sub.Audit, sub.Topic); err != nil {
		return err
	}
	if user != 0 {
		var role Role
		err := tx.QueryRowContext(ctx, `SELECT role FROM memberships WHERE workspace_id=? AND user_id=?`, workspace, user).Scan(&role)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !role.Can(Analyst) {
			return ErrNoWorker
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tasks (workspace_id, project_id, audit_id, topic, user_id, given_by, at) VALUES (?,?,?,?,?,?,?)`,
			workspace, some(sub.Project), some(sub.Audit), sub.Topic, user, by, unix(time.Now())); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AddNote writes a note. user is 0 for a program or the server token.
func (s *Store) AddNote(ctx context.Context, workspace int64, sub Subject, user int64, who, text string) (*Remark, error) {
	n := &Remark{UserID: user, Who: who, At: time.UnixMilli(unix(time.Now())).UTC(), Text: text}
	err := s.db.QueryRowContext(ctx, `INSERT INTO notes (workspace_id, project_id, audit_id, topic, user_id, who, at, text)
		SELECT ?4,?5,?6,?3,?7,?8,?9,?10 WHERE (SELECT count(*) FROM notes WHERE coalesce(project_id, 0)=?1 AND coalesce(audit_id, 0)=?2 AND topic=?3) < ?11 RETURNING id`,
		sub.Project, sub.Audit, sub.Topic, workspace, some(sub.Project), some(sub.Audit), some(user), who, unix(n.At), text, MaxNotes).Scan(&n.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrManyNotes
	}
	return n, err
}

// DropNote deletes a note: of this user, or with 0 anybody's.
func (s *Store) DropNote(ctx context.Context, sub Subject, id, user int64) error {
	return oneRow(s.db.ExecContext(ctx, `DELETE FROM notes WHERE `+ofSubject+` AND id=? AND (?=0 OR user_id=?)`+inScope(ctx, "workspace_id"), sub.Project, sub.Audit, sub.Topic, id, user, user))
}

// WorkOf lists what the team keeps about the problems of a project, about an audit, or with both 0 about everything in the
// workspace.
func (s *Store) WorkOf(ctx context.Context, project, audit int64) (map[Subject]*Work, error) {
	out := map[Subject]*Work{}
	of := func(sub Subject) *Work {
		if out[sub] == nil {
			out[sub] = &Work{Notes: []Remark{}}
		}
		return out[sub]
	}
	where := ` WHERE (?1=0 OR project_id=?1) AND (?2=0 OR audit_id=?2)` + inScope(ctx, "workspace_id")
	rows, err := s.read.QueryContext(ctx, `SELECT coalesce(project_id, 0), coalesce(audit_id, 0), topic, user_id, CASE WHEN u.name<>'' THEN u.name ELSE u.email END, given_by, at FROM tasks JOIN users u ON u.id=user_id`+where, project, audit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sub Subject
		var t Task
		var at int64
		if err := rows.Scan(&sub.Project, &sub.Audit, &sub.Topic, &t.UserID, &t.Name, &t.GivenBy, &at); err != nil {
			rows.Close()
			return nil, err
		}
		t.At = time.UnixMilli(at).UTC()
		of(sub).Task = &t
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	rows, err = s.read.QueryContext(ctx, `SELECT coalesce(project_id, 0), coalesce(audit_id, 0), topic, id, coalesce(user_id, 0), who, at, text FROM notes`+where+` ORDER BY id`, project, audit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sub Subject
		var n Remark
		var at int64
		if err := rows.Scan(&sub.Project, &sub.Audit, &sub.Topic, &n.ID, &n.UserID, &n.Who, &at, &n.Text); err != nil {
			return nil, err
		}
		n.At = time.UnixMilli(at).UTC()
		w := of(sub)
		w.Notes = append(w.Notes, n)
	}
	return out, rows.Err()
}

// OpenEverywhere lists the open problems of all projects of the workspace, the ones that are open longest first.
func (s *Store) OpenEverywhere(ctx context.Context, limit int) ([]Incident, error) {
	return scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE state='open'`+ofScope(ctx, "project_id")+` ORDER BY first_at, project_id, id LIMIT ?`, limit))
}

// FixedEverywhere lists what was repaired in the projects of the workspace since a moment and has not come back.
func (s *Store) FixedEverywhere(ctx context.Context, since time.Time, limit int) ([]Incident, error) {
	return scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE state='fixed' AND end_at>=?`+ofScope(ctx, "project_id")+`
		AND NOT EXISTS (SELECT 1 FROM incidents o WHERE o.project_id=incidents.project_id AND o.key=incidents.key AND o.state='open') ORDER BY end_at DESC, id LIMIT ?`, unix(since), limit))
}

// GetIncident finds a problem of a project.
func (s *Store) GetIncident(ctx context.Context, project, id int64) (*Incident, error) {
	list, err := scanIncidents(s.read.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE project_id=? AND id=?`+ofScope(ctx, "project_id"), project, id))
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// ApproveAudit writes down who read a finished report and found that it can go out, or with "" that nobody did.
func (s *Store) ApproveAudit(ctx context.Context, id int64, by string) (*Audit, error) {
	var at any
	if by != "" {
		at = unix(time.Now())
	}
	return scanAudit(s.db.QueryRowContext(ctx, `UPDATE audits SET approved_by=?, approved_at=? WHERE id=? AND status=?`+inScope(ctx, "workspace_id")+` RETURNING `+auditCols, by, at, id, AuditDone))
}
