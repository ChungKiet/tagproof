package store

import "context"

// ReplaceSetting prevents a pending DNS lookup from overwriting a newer challenge.
// An empty previous value also matches a missing row.
func (s *Store) ReplaceSetting(ctx context.Context, key, previous, next string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO settings (key,value)
 SELECT ?1,?2 WHERE COALESCE((SELECT value FROM settings WHERE key=?1),'')=?3
 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, ofWorkspace(ctx, key), next, previous)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
