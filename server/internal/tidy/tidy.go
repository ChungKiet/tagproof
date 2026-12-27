// Package tidy removes the files of what is no longer in the database, and results that are older than agreed.
package tidy

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"tagproof/server/internal/store"
)

type Keeper struct {
	Store   *store.Store
	DataDir string
	// Keep is how long results are kept. 0: until somebody deletes them.
	Keep time.Duration
	Log  *slog.Logger
}

// folders of the data directory whose entries are named after the number of a row.
var folders = []struct{ dir, table string }{
	{"reports", "scans"},
	{"audits", "audits"},
	{filepath.Join("recon", "runs"), "recon_runs"},
	{"recon", "projects"},   // uploaded files; "runs" is no number and stays
	{"brand", "workspaces"}, // the logo of the first one lies beside these
}

// Files removes the files that belong to nothing any more: of deleted projects and audits, and of a scan that was still
// writing when its project was deleted. A file that is in use stays and is named in the error; the next call tries again.
func Files(ctx context.Context, st *store.Store, dataDir string) (removed int, err error) {
	for _, f := range folders {
		dir := filepath.Join(dataDir, f.dir)
		// Read the folder first: whatever is in it by now had its row before, so a new one is never taken for a leftover.
		entries, e := os.ReadDir(dir)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		has, e := st.Has(ctx, f.table)
		if e != nil {
			return removed, errors.Join(err, e)
		}
		for _, entry := range entries {
			id, e := strconv.ParseInt(entry.Name(), 10, 64)
			if e != nil || has[id] {
				continue
			}
			if e := os.RemoveAll(filepath.Join(dir, entry.Name())); e != nil {
				err = errors.Join(err, e)
				continue
			}
			removed++
		}
	}
	return removed, err
}

// Run removes what is too old, then the files that belong to nothing.
func (k *Keeper) Run(ctx context.Context, now time.Time) error {
	var err error
	if k.Keep > 0 {
		before := now.Add(-k.Keep)
		n, e := k.Store.DeleteBefore(ctx, before)
		if n > 0 {
			k.Log.Info("old results deleted", "count", n, "older_than", before.UTC().Format(time.DateOnly))
		}
		err = errors.Join(e, k.uploads(before))
	}
	err = errors.Join(err, k.copies(now), k.waiting(now.Add(-Waiting)), k.Store.DropDrafts(ctx, now.Add(-Waiting)), k.Store.DropExpired(ctx, now))
	n, e := Files(ctx, k.Store, k.DataDir)
	if n > 0 {
		k.Log.Info("files of deleted projects, scans and audits removed", "count", n)
	}
	// Once more, for what was deleted while somebody was reading.
	return errors.Join(err, e, k.Store.Emptied(ctx))
}

// uploads removes order files that were uploaded before the given time. The project says that they are missing.
func (k *Keeper) uploads(before time.Time) error {
	files, err := filepath.Glob(filepath.Join(k.DataDir, "recon", "*", "files", "*"))
	for _, f := range files {
		if info, e := os.Stat(f); e == nil && !info.IsDir() && info.ModTime().Before(before) {
			err = errors.Join(err, os.Remove(f))
		}
	}
	return err
}

// CopyKept is how long the copy from before an upgrade is kept. It still holds what was deleted since, so not for ever, and
// not longer than results are.
const CopyKept = 30 * 24 * time.Hour

func (k *Keeper) copies(now time.Time) error {
	kept := CopyKept
	if k.Keep > 0 {
		kept = min(kept, k.Keep)
	}
	files, err := filepath.Glob(filepath.Join(k.DataDir, store.BackupDir, "version-*.db"))
	for _, f := range files {
		if info, e := os.Stat(f); e == nil && info.ModTime().Before(now.Add(-kept)) {
			err = errors.Join(err, os.Remove(f))
		}
	}
	return err
}

// Waiting is how long an uploaded file may wait to be looked at and saved. It still holds all the shop exported.
const Waiting = time.Hour

func (k *Keeper) waiting(before time.Time) error {
	files, err := filepath.Glob(filepath.Join(k.DataDir, "recon", "*", "files", ".*"))
	for _, f := range files {
		if info, e := os.Stat(f); e == nil && info.ModTime().Before(before) {
			err = errors.Join(err, os.Remove(f))
		}
	}
	return err
}

// Loop runs at once and then every hour.
func (k *Keeper) Loop(ctx context.Context) {
	for ctx.Err() == nil {
		if err := k.Run(ctx, time.Now()); err != nil && ctx.Err() == nil {
			k.Log.Error("removing old files", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Hour):
		}
	}
}
