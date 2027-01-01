package store

import (
	"context"
	"errors"
	"time"
)

// SelfMade is the setting of a workspace whose owner made the account without an invitation. Nobody on this server knows
// them, so some things that reach other people's sites stay with the operator.
const SelfMade = "self_made"

// What a workspace somebody made without an invitation may have at once. The operator can change it.
const (
	selfRunning = 1
	selfWaiting = 3
	selfDaily   = 5 // audits within 24 hours
)

// SignUp makes an account, a workspace of its own and the membership as owner, all or nothing. ErrKnown: the address has an
// account already.
func (s *Store) SignUp(ctx context.Context, email, hash, workspace string) (*User, *Workspace, error) {
	return s.signUp(ctx, email, hash, "", workspace)
}

// SignUpGoogle is SignUp for somebody who comes with a Google account. They have no password.
func (s *Store) SignUpGoogle(ctx context.Context, email, subject, workspace string) (*User, *Workspace, error) {
	return s.signUp(ctx, email, "", subject, workspace)
}

func (s *Store) signUp(ctx context.Context, email, hash, google, workspace string) (*User, *Workspace, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	now := unix(time.Now())
	u, err := scanUser(tx.QueryRowContext(ctx, `INSERT INTO users (email, name, password, created_at) VALUES (?,'',?,?) ON CONFLICT DO NOTHING RETURNING `+userCols, email, hash, now))
	if errors.Is(err, ErrNotFound) {
		return nil, nil, ErrKnown
	}
	if err != nil {
		return nil, nil, err
	}
	ws, err := scanWorkspace(tx.QueryRowContext(ctx, `INSERT INTO workspaces (name, max_running, max_waiting, max_daily, created_at) VALUES (?,?,?,?,?) RETURNING `+workspaceCols, workspace, selfRunning, selfWaiting, selfDaily, now))
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memberships (workspace_id, user_id, role, added_at) VALUES (?,?,?,?)`, ws.ID, u.ID, Owner, now); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?,'1')`, ofWorkspace(In(ctx, ws.ID), SelfMade)); err != nil {
		return nil, nil, err
	}
	if google != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO google_logins (subject, user_id, added_at) VALUES (?,?,?)`, google, u.ID, now); err != nil {
			return nil, nil, err
		}
	}
	return u, ws, tx.Commit()
}

// StillNeeded is returned when others are in a workspace that would lose its only owner.
type StillNeeded struct{ Workspace string }

func (e *StillNeeded) Error() string {
	return "you are the only owner of " + e.Workspace + ", and others are in it. Make one of them an owner first, or remove them"
}

// Leave deletes an account: the workspaces nobody else is in go with everything in them, the others stay without this
// person. When one of them would have no owner left nothing is deleted. Files are removed by package tidy.
func (s *Store) Leave(ctx context.Context, user int64) error {
	places, err := s.Memberships(ctx, user)
	if err != nil {
		return err
	}
	var alone, shared []int64
	for _, p := range places {
		members, err := s.Members(ctx, p.ID)
		if err != nil {
			return err
		}
		owners := 0
		for _, m := range members {
			if m.Role == Owner && m.ID != user {
				owners++
			}
		}
		switch {
		case len(members) == 1 && p.ID != FirstWorkspace: // the first one is the operator's, and stays
			alone = append(alone, p.ID)
		case len(members) > 1 && owners == 0:
			return &StillNeeded{p.Name}
		default:
			shared = append(shared, p.ID)
		}
	}
	// The account itself goes with the last of them. What can still say no comes first.
	for _, id := range alone {
		if err := s.DeleteWorkspace(ctx, id); err != nil {
			return err
		}
	}
	for _, id := range shared {
		if err := s.SetRole(ctx, id, user, ""); err != nil {
			return err
		}
	}
	return nil
}
