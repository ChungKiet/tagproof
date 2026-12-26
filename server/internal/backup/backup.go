// Package backup copies a data directory into one file and back, and checks that everything arrived.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tagproof/server/internal/store"
	"tagproof/server/internal/vault"
)

const (
	database = "tagproof.db"
	manifest = "manifest.json"
	format   = 1
)

// folders of the data directory that belong to the database. The rest is locks, earlier backups and the key.
var folders = []string{"reports", "audits", "recon", "brand"}

// Manifest is the last file of a backup: what must be in it.
type Manifest struct {
	Format   int               `json:"format"`
	Made     time.Time         `json:"made"`
	TagProof string            `json:"tagproof"`
	Database store.Copied      `json:"database"`
	Files    map[string]string `json:"files"` // sha256 of each, by name
	Bytes    int64             `json:"bytes"`
	// Key says that the key for the stored secrets is in it too: whoever has the file can then use them.
	Key bool `json:"key"`
}

// Make writes a backup of a data directory to a new file. The server may go on working: the database is copied as it is at
// one moment, and the files after it, so each result in it has its files.
func Make(ctx context.Context, dataDir, file, version string, withKey bool) (m Manifest, err error) {
	m = Manifest{Format: format, Made: time.Now().UTC(), TagProof: version, Files: map[string]string{}, Key: withKey}
	tmp, err := os.MkdirTemp(filepath.Dir(file), ".tagproof-backup-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)
	copied := filepath.Join(tmp, database)
	if m.Database, err = store.Copy(ctx, filepath.Join(dataDir, database), copied); err != nil {
		return m, fmt.Errorf("copy the database: %w", err)
	}
	// Under another name until it is complete: a backup that broke off must not look like one.
	part := filepath.Join(tmp, "backup")
	out, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return m, err
	}
	err = m.write(ctx, out, dataDir, copied)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return m, err
	}
	if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
		return m, fmt.Errorf("%s exists already", file)
	}
	return m, os.Rename(part, file)
}

func (m *Manifest) write(ctx context.Context, out io.Writer, dataDir, copied string) error {
	zip := gzip.NewWriter(out)
	t := tar.NewWriter(zip)
	add := func(name, from string) error {
		info, err := os.Stat(from)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		m.Files[name] = hex.EncodeToString(sum[:])
		m.Bytes += int64(len(b))
		return entry(t, name, b, info.ModTime())
	}
	if err := add(database, copied); err != nil {
		return err
	}
	if m.Key {
		if err := add(vault.KeyFile, filepath.Join(dataDir, vault.KeyFile)); err != nil {
			return fmt.Errorf("the key for stored secrets: %w (it may be in TAGPROOF_SECRET_KEY; then leave out -with-key)", err)
		}
	}
	for _, dir := range folders {
		err := filepath.WalkDir(filepath.Join(dataDir, dir), func(p string, d fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist): // deleted while this ran, or never there
				return nil
			case err != nil:
				return err
			case ctx.Err() != nil:
				return ctx.Err()
			case !d.Type().IsRegular() || strings.HasPrefix(d.Name(), "."): // uploads nobody has saved yet
				return nil
			}
			rel, err := filepath.Rel(dataDir, p)
			if err != nil {
				return err
			}
			if err = add(filepath.ToSlash(rel), p); errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	return errors.Join(entry(t, manifest, b, m.Made), t.Close(), zip.Close())
}

func entry(t *tar.Writer, name string, b []byte, at time.Time) error {
	if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: at, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := t.Write(b)
	return err
}

// ErrNotEmpty is returned when there is data where a backup should go.
var ErrNotEmpty = errors.New("there is a database already. A backup goes into a new, empty data directory: give another one with -data, and nothing is lost if it is the wrong backup")

// Restore puts a backup into a new data directory. Everything is unpacked and checked beside it first: if anything is
// missing or different, the directory stays empty.
func Restore(ctx context.Context, file, dataDir string) (m Manifest, err error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return m, err
	}
	release, err := store.Lock(dataDir)
	if err != nil {
		return m, err
	}
	defer release()
	for _, name := range append([]string{database, vault.KeyFile}, folders...) {
		if _, err := os.Lstat(filepath.Join(dataDir, name)); !errors.Is(err, fs.ErrNotExist) {
			return m, fmt.Errorf("%s: %w", filepath.Join(dataDir, name), ErrNotEmpty)
		}
	}
	tmp, err := os.MkdirTemp(dataDir, ".restore-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)
	if m, err = unpack(ctx, file, tmp); err != nil {
		return m, fmt.Errorf("%s cannot be used, nothing was restored: %w", file, err)
	}
	// The database comes last: without it, the directory does not count as filled.
	for _, name := range append([]string{vault.KeyFile}, append(slices.Clone(folders), database)...) {
		if err := os.Rename(filepath.Join(tmp, name), filepath.Join(dataDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return m, err
		}
	}
	return m, nil
}

// Check reads a backup and says whether it could be restored, without keeping anything of it.
func Check(ctx context.Context, file string) (m Manifest, err error) {
	tmp, err := os.MkdirTemp(filepath.Dir(file), ".tagproof-check-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)
	return unpack(ctx, file, tmp)
}

func allowed(name string) bool {
	if name == database || name == vault.KeyFile {
		return true
	}
	first, rest, ok := strings.Cut(name, "/")
	return ok && rest != "" && slices.Contains(folders, first) && path.Clean(name) == name && filepath.IsLocal(filepath.FromSlash(name))
}

func unpack(ctx context.Context, file, dir string) (m Manifest, err error) {
	in, err := os.Open(file)
	if err != nil {
		return m, err
	}
	defer in.Close()
	zip, err := gzip.NewReader(in)
	if err != nil {
		return m, fmt.Errorf("this is no backup: %w", err)
	}
	t := tar.NewReader(zip)
	sums := map[string]string{}
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, fmt.Errorf("it is damaged or not complete: %w", err)
		}
		if ctx.Err() != nil {
			return m, ctx.Err()
		}
		if h.Name == manifest {
			if err := json.NewDecoder(t).Decode(&m); err != nil {
				return m, fmt.Errorf("its list of contents: %w", err)
			}
			continue
		}
		if h.Typeflag != tar.TypeReg || !allowed(h.Name) || sums[h.Name] != "" {
			return m, fmt.Errorf("it holds %q, which no backup has", h.Name)
		}
		to := filepath.Join(dir, filepath.FromSlash(h.Name))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return m, err
		}
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return m, err
		}
		sum := sha256.New()
		_, err = io.Copy(io.MultiWriter(out, sum), t)
		if err = errors.Join(err, out.Close()); err != nil {
			return m, fmt.Errorf("%s: %w", h.Name, err)
		}
		// The age of uploaded files decides when they are deleted.
		_ = os.Chtimes(to, h.ModTime, h.ModTime)
		sums[h.Name] = hex.EncodeToString(sum.Sum(nil))
	}
	switch {
	case m.Format == 0:
		return m, errors.New("its list of contents is missing: it is no backup, or it was cut off")
	case m.Format != format:
		return m, fmt.Errorf("a newer TagProof made it (%s)", m.TagProof)
	case !maps.Equal(sums, m.Files):
		return m, fmt.Errorf("its files are not the ones on its list (%d on the list, %d in the file)", len(m.Files), len(sums))
	}
	got, err := store.Look(ctx, filepath.Join(dir, database))
	if err != nil {
		return m, err
	}
	if got.Version != m.Database.Version || !maps.Equal(got.Rows, m.Database.Rows) {
		return m, errors.New("its database does not hold the rows on its list")
	}
	return m, nil
}
