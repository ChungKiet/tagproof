package store

import "context"

// googleSchema says which Google account opens which account here.
const googleSchema = `
CREATE TABLE IF NOT EXISTS google_logins (
  subject  TEXT PRIMARY KEY, -- Google's own number: an address can pass to somebody else, this cannot
  user_id  INTEGER NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  added_at INTEGER NOT NULL
);
`

func (s *Store) UserByGoogle(ctx context.Context, subject string) (*User, error) {
	return scanUser(s.read.QueryRowContext(ctx, `SELECT u.id, u.email, u.name, u.password, u.created_at FROM google_logins g JOIN users u ON u.id=g.user_id WHERE g.subject=?`, subject))
}

// LinkGoogle lets a Google account open an account that is there. Whoever calls it has made sure that both belong to one
// person. One that was linked before no longer does.
func (s *Store) LinkGoogle(ctx context.Context, user int64, subject string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO google_logins (subject, user_id, added_at) SELECT ?, id, unixepoch()*1000 FROM users WHERE id=?`, subject, user)
	return err
}
