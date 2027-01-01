package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// Role is what somebody may do in a workspace. Each one may do what the ones before it may.
type Role string

const (
	Viewer  Role = "viewer"  // reads results
	Analyst Role = "analyst" // runs checks and changes what is checked
	Owner   Role = "owner"   // decides who gets in, holds the keys of connected shops, deletes
	// Operator is whoever runs the server. Nobody is made one in a workspace: it comes with the token of the server.
	Operator Role = "operator"
)

// Roles are the ones a member can have.
var Roles = []Role{Viewer, Analyst, Owner}

func (r Role) rank() int {
	switch r {
	case Viewer:
		return 1
	case Analyst:
		return 2
	case Owner:
		return 3
	case Operator:
		return 4
	}
	return 0
}

// Can says whether this role is enough for something that needs the other.
func (r Role) Can(need Role) bool { return r.rank() > 0 && need.rank() > 0 && r.rank() >= need.rank() }

// Member says that it is a role members have.
func (r Role) Member() bool { return r == Viewer || r == Analyst || r == Owner }

type User struct {
	ID        int64     `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`
	Password  string    `json:"-"` // a hash
	CreatedAt time.Time `json:"created_at"`
}

// Called is how the user is named to others.
func (u User) Called() string {
	if u.Name != "" {
		return u.Name
	}
	return u.Email
}

type Member struct {
	User
	Role    Role      `json:"role"`
	AddedAt time.Time `json:"added_at"`
}

// Membership is a workspace somebody belongs to.
type Membership struct {
	Workspace
	Role Role `json:"role"`
}

type Invite struct {
	ID          int64     `json:"id"`
	WorkspaceID int64     `json:"-"`
	Workspace   string    `json:"-"`
	Email       string    `json:"email"`
	Role        Role      `json:"role"`
	InvitedBy   string    `json:"invited_by"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Over says that the time to accept it has passed.
func (i Invite) Over(now time.Time) bool { return !now.Before(i.ExpiresAt) }

// AccessToken lets a program act in one workspace.
type AccessToken struct {
	ID          int64      `json:"id"`
	WorkspaceID int64      `json:"-"`
	Name        string     `json:"name"`
	Role        Role       `json:"role"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UsedAt      *time.Time `json:"used_at,omitempty"`
}

var (
	// ErrLastOwner is returned when nobody would be left who can let others in.
	ErrLastOwner = errors.New("a workspace needs an owner. Make somebody else one first")
	// ErrKnown is returned when the address has an account or is a member already.
	ErrKnown = errors.New("this address is there already")
)

// Only hashes of links, sessions and tokens are kept: who reads the database or a backup of it cannot use them.
func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

const userCols = `id, email, name, password, created_at`

func scanUser(row interface{ Scan(...any) error }, more ...any) (*User, error) {
	var u User
	var at int64
	err := row.Scan(append([]any{&u.ID, &u.Email, &u.Name, &u.Password, &at}, more...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	u.CreatedAt = time.UnixMilli(at).UTC()
	return &u, err
}

func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.read.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email=?`, email))
}

func (s *Store) GetUser(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.read.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=?`, id))
}

func (s *Store) RenameUser(ctx context.Context, id int64, name string) error {
	return oneRow(s.db.ExecContext(ctx, `UPDATE users SET name=? WHERE id=?`, name, id))
}

// SetPassword changes a password and signs the user out everywhere. Links to reset it stop working.
func (s *Store) SetPassword(ctx context.Context, id int64, hash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setPassword(ctx, tx, id, hash); err != nil {
		return err
	}
	return tx.Commit()
}

func setPassword(ctx context.Context, tx *sql.Tx, id int64, hash string) error {
	if err := oneRow(tx.ExecContext(ctx, `UPDATE users SET password=? WHERE id=?`, hash, id)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM resets WHERE user_id=?`, id)
	return err
}

// ---- sessions ----

func (s *Store) NewSession(ctx context.Context, user int64, until time.Time) (token string, err error) {
	token = NewToken()
	_, err = s.db.ExecContext(ctx, `INSERT INTO sessions (hash, user_id, created_at, expires_at) VALUES (?,?,?,?)`, hashOf(token), user, unix(time.Now()), unix(until))
	return token, err
}

// SessionUser says who holds a session that has not ended. It is asked for every page, so ending one takes effect at once.
func (s *Store) SessionUser(ctx context.Context, token string) (*User, error) {
	return scanUser(s.read.QueryRowContext(ctx, `SELECT u.id, u.email, u.name, u.password, u.created_at FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.hash=? AND s.expires_at>?`, hashOf(token), unix(time.Now())))
}

func (s *Store) EndSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE hash=?`, hashOf(token))
	return err
}

// EndSessions signs a user out everywhere, except where the given session is.
func (s *Store) EndSessions(ctx context.Context, user int64, except string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=? AND hash<>?`, user, hashOf(except))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---- resets ----

// NewReset makes a link to set a new password. An earlier one stops working.
func (s *Store) NewReset(ctx context.Context, user int64, until time.Time) (token string, err error) {
	token = NewToken()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM resets WHERE user_id=?`, user); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO resets (hash, user_id, expires_at) VALUES (?,?,?)`, hashOf(token), user, unix(until)); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

func (s *Store) ResetUser(ctx context.Context, token string) (*User, error) {
	return scanUser(s.read.QueryRowContext(ctx, `SELECT u.id, u.email, u.name, u.password, u.created_at FROM resets r JOIN users u ON u.id=r.user_id WHERE r.hash=? AND r.expires_at>?`, hashOf(token), unix(time.Now())))
}

// UseReset sets the new password. A link works once.
func (s *Store) UseReset(ctx context.Context, token, hash string) (*User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `DELETE FROM resets WHERE hash=? AND expires_at>? RETURNING user_id`, hashOf(token), unix(time.Now())).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := setPassword(ctx, tx, id, hash); err != nil {
		return nil, err
	}
	u, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id=?`, id))
	if err != nil {
		return nil, err
	}
	return u, tx.Commit()
}

// ---- members ----

// RoleIn is what a user is in a workspace; ErrNotFound: nothing.
func (s *Store) RoleIn(ctx context.Context, workspace, user int64) (Role, error) {
	var r Role
	err := s.read.QueryRowContext(ctx, `SELECT role FROM memberships WHERE workspace_id=? AND user_id=?`, workspace, user).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return r, err
}

func (s *Store) Memberships(ctx context.Context, user int64) (out []Membership, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT w.id, w.name, w.max_running, w.max_waiting, w.max_daily, w.created_at, m.role FROM memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE m.user_id=? ORDER BY w.name COLLATE NOCASE, w.id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Membership
		var at int64
		if err := rows.Scan(&m.ID, &m.Name, &m.MaxRunning, &m.MaxWaiting, &m.MaxDaily, &at, &m.Role); err != nil {
			return nil, err
		}
		m.CreatedAt = time.UnixMilli(at).UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Members(ctx context.Context, workspace int64) (out []Member, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT u.id, u.email, u.name, u.password, u.created_at, m.role, m.added_at FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? ORDER BY u.email COLLATE NOCASE`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Member
		var at int64
		u, err := scanUser(rows, &m.Role, &at)
		if err != nil {
			return nil, err
		}
		m.User, m.AddedAt = *u, time.UnixMilli(at).UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

// HasUsers says whether anybody has an account of their own on this server.
func (s *Store) HasUsers(ctx context.Context) (yes bool, err error) {
	return yes, s.read.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&yes)
}

// SetRole changes what a member may do, or with "" ends the membership. A user who belongs to nothing any more is deleted,
// with name, address and password. It takes effect with the next page they open.
func (s *Store) SetRole(ctx context.Context, workspace, user int64, role Role) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if role == "" {
		err = oneRow(tx.ExecContext(ctx, `DELETE FROM memberships WHERE workspace_id=? AND user_id=?`, workspace, user))
	} else {
		err = oneRow(tx.ExecContext(ctx, `UPDATE memberships SET role=? WHERE workspace_id=? AND user_id=?`, role, workspace, user))
	}
	if err != nil {
		return err
	}
	if !role.Can(Analyst) { // somebody else has to look after it now
		if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE workspace_id=? AND user_id=?`, workspace, user); err != nil {
			return err
		}
	}
	var owners, left int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE role=?), count(*) FROM memberships WHERE workspace_id=?`, Owner, workspace).Scan(&owners, &left); err != nil {
		return err
	}
	if owners == 0 && left > 0 {
		return ErrLastOwner
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id=? AND NOT EXISTS (SELECT 1 FROM memberships WHERE user_id=users.id)`, user); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if role == "" {
		return s.forget(ctx)
	}
	return nil
}

// ---- invitations ----

const inviteCols = `i.id, i.workspace_id, w.name, i.email, i.role, i.invited_by, i.created_at, i.expires_at`

func scanInvite(row interface{ Scan(...any) error }) (*Invite, error) {
	var i Invite
	var at, until int64
	err := row.Scan(&i.ID, &i.WorkspaceID, &i.Workspace, &i.Email, &i.Role, &i.InvitedBy, &at, &until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	i.CreatedAt, i.ExpiresAt = time.UnixMilli(at).UTC(), time.UnixMilli(until).UTC()
	return &i, err
}

// NewInvite asks somebody into a workspace. Another invitation for the same address stops working.
func (s *Store) NewInvite(ctx context.Context, workspace int64, email string, role Role, by string, until time.Time) (token string, err error) {
	var member bool
	if err := s.read.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND u.email=?)`, workspace, email).Scan(&member); err != nil {
		return "", err
	}
	if member {
		return "", ErrKnown
	}
	token = NewToken()
	_, err = s.db.ExecContext(ctx, `INSERT INTO invites (hash, workspace_id, email, role, invited_by, created_at, expires_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(workspace_id, email) DO UPDATE SET hash=excluded.hash, role=excluded.role, invited_by=excluded.invited_by, created_at=excluded.created_at, expires_at=excluded.expires_at`,
		hashOf(token), workspace, email, role, by, unix(time.Now()), unix(until))
	return token, err
}

func (s *Store) Invites(ctx context.Context, workspace int64) (out []Invite, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+inviteCols+` FROM invites i JOIN workspaces w ON w.id=i.workspace_id WHERE i.workspace_id=? ORDER BY i.id`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		i, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, rows.Err()
}

func (s *Store) DropInvite(ctx context.Context, workspace, id int64) (email string, err error) {
	err = s.db.QueryRowContext(ctx, `DELETE FROM invites WHERE id=? AND workspace_id=? RETURNING email`, id, workspace).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return email, err
}

func (s *Store) InviteOf(ctx context.Context, token string) (*Invite, error) {
	return scanInvite(s.read.QueryRowContext(ctx, `SELECT `+inviteCols+` FROM invites i JOIN workspaces w ON w.id=i.workspace_id WHERE i.hash=? AND i.expires_at>?`, hashOf(token), unix(time.Now())))
}

// AcceptInvite uses an invitation, once. Without a user, one is made for its address with the name and password given; when
// the address has an account by now, that is ErrKnown: the owner of the account has to sign in.
func (s *Store) AcceptInvite(ctx context.Context, token string, user *User, name, hash string) (*User, *Invite, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	now := unix(time.Now())
	i, err := scanInvite(tx.QueryRowContext(ctx, `SELECT `+inviteCols+` FROM invites i JOIN workspaces w ON w.id=i.workspace_id WHERE i.hash=? AND i.expires_at>?`, hashOf(token), now))
	if err != nil {
		return nil, nil, err
	}
	if user == nil {
		if user, err = scanUser(tx.QueryRowContext(ctx, `INSERT INTO users (email, name, password, created_at) VALUES (?,?,?,?) ON CONFLICT DO NOTHING RETURNING `+userCols, i.Email, name, hash, now)); err != nil {
			if errors.Is(err, ErrNotFound) {
				err = ErrKnown
			}
			return nil, nil, err
		}
	} else if !strings.EqualFold(user.Email, i.Email) {
		return nil, nil, ErrNotFound // it is for somebody else
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memberships (workspace_id, user_id, role, added_at) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`, i.WorkspaceID, user.ID, i.Role, now); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM invites WHERE id=?`, i.ID); err != nil {
		return nil, nil, err
	}
	return user, i, tx.Commit()
}

// ---- tokens for programs ----

// TokenPrefix starts the tokens of a workspace, so that a person and a secret scanner can tell what one is.
const TokenPrefix = "tpk_"

func (s *Store) NewAccessToken(ctx context.Context, workspace int64, name string, role Role, by string) (token string, err error) {
	token = TokenPrefix + NewToken()
	_, err = s.db.ExecContext(ctx, `INSERT INTO access_tokens (workspace_id, name, role, hash, created_by, created_at) VALUES (?,?,?,?,?,?)`, workspace, name, role, hashOf(token), by, unix(time.Now()))
	return token, err
}

const tokenCols = `id, workspace_id, name, role, created_by, created_at, used_at`

func scanToken(row interface{ Scan(...any) error }) (*AccessToken, error) {
	var a AccessToken
	var at int64
	var used sql.NullInt64
	err := row.Scan(&a.ID, &a.WorkspaceID, &a.Name, &a.Role, &a.CreatedBy, &at, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	a.CreatedAt, a.UsedAt = time.UnixMilli(at).UTC(), fromUnix(used)
	return &a, err
}

// TokenOf finds the token a program sent, and notes that it was used, at most once a minute.
func (s *Store) TokenOf(ctx context.Context, token string) (*AccessToken, error) {
	if !strings.HasPrefix(token, TokenPrefix) {
		return nil, ErrNotFound
	}
	a, err := scanToken(s.read.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM access_tokens WHERE hash=?`, hashOf(token)))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if a.UsedAt == nil || now.Sub(*a.UsedAt) > time.Minute {
		_, err = s.db.ExecContext(ctx, `UPDATE access_tokens SET used_at=? WHERE id=?`, unix(now), a.ID)
	}
	return a, err
}

func (s *Store) AccessTokens(ctx context.Context, workspace int64) (out []AccessToken, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+tokenCols+` FROM access_tokens WHERE workspace_id=? ORDER BY id`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) DropAccessToken(ctx context.Context, workspace, id int64) (name string, err error) {
	err = s.db.QueryRowContext(ctx, `DELETE FROM access_tokens WHERE id=? AND workspace_id=? RETURNING name`, id, workspace).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// ---- history ----

// Activity is something a person or program did in a workspace.
type Activity struct {
	ID        int64     `json:"id"`
	ProjectID int64     `json:"project_id,omitempty"`
	AuditID   int64     `json:"audit_id,omitempty"`
	At        time.Time `json:"at"`
	Who       string    `json:"who"`
	What      string    `json:"what"`
}

// activityKept is how much of the history of a workspace is kept.
const activityKept = 5000

func some(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// Note writes down who did what. project and audit may be 0.
func (s *Store) Note(ctx context.Context, workspace, project, audit int64, who, what string) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO activity (workspace_id, project_id, audit_id, at, who, what) VALUES (?,?,?,?,?,?)`, workspace, some(project), some(audit), unix(time.Now()), who, what); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM activity WHERE workspace_id=?1 AND id<=(SELECT id FROM activity WHERE workspace_id=?1 ORDER BY id DESC LIMIT 1 OFFSET ?2)`, workspace, activityKept)
	return err
}

// History lists what was done, newest first: in a project, about an audit, or with both 0 in the whole workspace.
func (s *Store) History(ctx context.Context, workspace, project, audit int64, limit int) (out []Activity, err error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id, coalesce(project_id, 0), coalesce(audit_id, 0), at, who, what FROM activity WHERE workspace_id=?1 AND (?2=0 OR project_id=?2) AND (?3=0 OR audit_id=?3) ORDER BY id DESC LIMIT ?4`, workspace, project, audit, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Activity
		var at int64
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.AuditID, &at, &a.Who, &a.What); err != nil {
			return nil, err
		}
		a.At = time.UnixMilli(at).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// DropExpired deletes sessions and links whose time is over. Invitations stay a week longer, so that the owner sees that
// one was not accepted.
func (s *Store) DropExpired(ctx context.Context, now time.Time) error {
	for q, before := range map[string]time.Time{
		`DELETE FROM sessions WHERE expires_at<=?`: now,
		`DELETE FROM resets WHERE expires_at<=?`:   now,
		`DELETE FROM invites WHERE expires_at<=?`:  now.Add(-7 * 24 * time.Hour),
		`DELETE FROM audit_starts WHERE at<=?`:     now.Add(-2 * allowanceTime),
	} {
		if _, err := s.db.ExecContext(ctx, q, unix(before)); err != nil {
			return err
		}
	}
	return nil
}
