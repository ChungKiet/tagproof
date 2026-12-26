package vault_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"tagproof/server/internal/vault"
)

func TestVault(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	sealed := v.Seal([]byte("the client secret"), "1/orders")
	if bytes.Contains(sealed, []byte("secret")) || bytes.Equal(sealed, v.Seal([]byte("the client secret"), "1/orders")) {
		t.Fatal("not hidden")
	}
	again, err := vault.Open(dir, "") // after a restart
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Open(sealed, "1/orders"); err != nil || string(got) != "the client secret" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := again.Open(sealed, "2/orders"); err == nil {
		t.Error("opened for another project")
	}
	if _, err := again.Open(sealed[:5], "1/orders"); err == nil {
		t.Error("opened a piece")
	}
	other, err := vault.Open(dir, "another key that is long enough to be used")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(sealed, "1/orders"); err != vault.ErrKey {
		t.Errorf("another key: %v", err)
	}
	if _, err := vault.Open(dir, "short"); err == nil {
		t.Error("a short key is accepted")
	}
	os.WriteFile(filepath.Join(dir, vault.KeyFile), nil, 0o600) // a disk that was full
	if _, err := vault.Open(dir, ""); err == nil {
		t.Error("an empty key file is accepted")
	}
}
