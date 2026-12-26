package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagproof/server/internal/store"
)

func dataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, database))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() }) // still open while the backup is made, like with a running server
	p := &store.Project{Name: "shop", Journeys: "j", Plan: "p"}
	if err := st.CreateProject(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	sc, _, err := st.Enqueue(context.Background(), p.ID, "manual", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FailScan(context.Background(), sc.ID, "x", filepath.Join(dir, "reports", "1")); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"reports/1/report.html": "<p>report</p>", "recon/1/files/orders.csv": "id\n1\n", "recon/1/files/.new-orders.csv": "not saved yet",
		"secret.key": "the key", "server.lock": "", "backups/version-0.db": "old", "brand/logo.png": "png",
	} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, "recon", "1", "files", "orders.csv"), old, old); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	dir, file := dataDir(t), filepath.Join(t.TempDir(), "b.tar.gz")
	m, err := Make(ctx, dir, file, "1.2.3", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 4 || m.Database.Rows["projects"] != 1 || m.Database.Version != store.Version {
		t.Errorf("manifest: %+v", m)
	}
	if _, err := Make(ctx, dir, file, "1.2.3", false); err == nil {
		t.Error("an existing backup was overwritten")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	if _, err := Check(ctx, file); err != nil {
		t.Error(err)
	}

	to := filepath.Join(t.TempDir(), "new")
	if _, err := Restore(ctx, file, to); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"reports/1/report.html": "<p>report</p>", "recon/1/files/orders.csv": "id\n1\n", "brand/logo.png": "png"} {
		if b, err := os.ReadFile(filepath.Join(to, filepath.FromSlash(name))); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	// Its age counts for how long it is kept.
	if info, err := os.Stat(filepath.Join(to, "recon", "1", "files", "orders.csv")); err != nil || info.ModTime().UTC().Year() != 2026 || info.ModTime().UTC().Month() != 1 {
		t.Errorf("the uploaded file became new: %v %v", info, err)
	}
	for _, name := range []string{"secret.key", "backups", "recon/1/files/.new-orders.csv"} {
		if _, err := os.Stat(filepath.Join(to, filepath.FromSlash(name))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s came along (%v)", name, err)
		}
	}
	st, err := store.Open(filepath.Join(to, database))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if sc, err := st.GetScan(ctx, 1); err != nil || sc.ReportDir != filepath.Join(to, "reports", "1") {
		t.Errorf("the scan looks for its report in %q (%v)", sc.ReportDir, err)
	}
	if _, err := Restore(ctx, file, to); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("over existing data: %v", err)
	}
}

func TestTheKeyOnlyWhenAsked(t *testing.T) {
	file, to := filepath.Join(t.TempDir(), "b.tar.gz"), filepath.Join(t.TempDir(), "new")
	if m, err := Make(context.Background(), dataDir(t), file, "x", true); err != nil || !m.Key {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := Restore(context.Background(), file, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "secret.key")); string(b) != "the key" {
		t.Errorf("key %q", b)
	}
}

// rewrite changes the entries of a backup. change returns the new content and name; name "" leaves it out.
func rewrite(t *testing.T, file string, change func(name string, b []byte) (string, []byte)) string {
	t.Helper()
	in, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(in))
	r := tar.NewReader(zr)
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	w := tar.NewWriter(zw)
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		b, _ := io.ReadAll(r)
		name, b := change(h.Name, b)
		if name == "" {
			continue
		}
		if err := entry(w, name, b, h.ModTime); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	zw.Close()
	to := filepath.Join(t.TempDir(), "changed.tar.gz")
	if err := os.WriteFile(to, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return to
}

func TestADamagedBackupIsNotRestored(t *testing.T) {
	good := filepath.Join(t.TempDir(), "b.tar.gz")
	if _, err := Make(context.Background(), dataDir(t), good, "x", false); err != nil {
		t.Fatal(err)
	}
	whole, _ := os.ReadFile(good)
	cut := filepath.Join(t.TempDir(), "cut.tar.gz")
	_ = os.WriteFile(cut, whole[:len(whole)/2], 0o600)
	text := filepath.Join(t.TempDir(), "text.tar.gz")
	_ = os.WriteFile(text, []byte("hello"), 0o600)
	same := func(name string, b []byte) (string, []byte) { return name, b }
	for what, file := range map[string]string{
		"cut off":    cut,
		"no archive": text,
		"no list": rewrite(t, good, func(n string, b []byte) (string, []byte) {
			if n == manifest {
				return "", nil
			}
			return same(n, b)
		}),
		"a file less": rewrite(t, good, func(n string, b []byte) (string, []byte) {
			if strings.HasSuffix(n, "orders.csv") {
				return "", nil
			}
			return same(n, b)
		}),
		"another content": rewrite(t, good, func(n string, b []byte) (string, []byte) {
			if strings.HasSuffix(n, "orders.csv") {
				return n, []byte("id\n2\n")
			}
			return same(n, b)
		}),
		"a file outside": rewrite(t, good, func(n string, b []byte) (string, []byte) {
			if strings.HasSuffix(n, "orders.csv") {
				return "recon/../../outside.csv", b
			}
			return same(n, b)
		}),
		"another folder": rewrite(t, good, func(n string, b []byte) (string, []byte) {
			if strings.HasSuffix(n, "orders.csv") {
				return "etc/passwd", b
			}
			return same(n, b)
		}),
	} {
		to := filepath.Join(t.TempDir(), "new")
		if _, err := Restore(context.Background(), file, to); err == nil {
			t.Errorf("%s: restored", what)
		}
		if _, err := os.Stat(filepath.Join(to, database)); err == nil {
			t.Errorf("%s: something was left in the directory", what)
		}
		if left, _ := filepath.Glob(filepath.Join(to, ".restore-*")); len(left) > 0 {
			t.Errorf("%s: left %v", what, left)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(to), "outside.csv")); err == nil {
			t.Errorf("%s: wrote outside", what)
		}
	}
}
