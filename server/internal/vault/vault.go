// Package vault keeps the keys of a client's shop and Google account unreadable in the database and its backups.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Vault seals and opens secrets with one key.
type Vault struct {
	gcm  cipher.AEAD
	mark [32]byte
}

// KeyFile holds the key in the data directory if none is given. Whoever has the database and this file can read the
// secrets, so a backup that leaves the house should hold only one of them.
const KeyFile = "secret.key"

// ErrKey is returned when a secret was sealed with another key.
var ErrKey = errors.New("the stored key cannot be read: secret.key (or TAGPROOF_SECRET_KEY) is not the one it was saved with. Connect again")

// Open uses the given key, or the one in the data directory, which it makes the first time.
func Open(dataDir, key string) (*Vault, error) {
	if key == "" {
		file := filepath.Join(dataDir, KeyFile)
		b, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			b = make([]byte, 32)
			rand.Read(b)
			b = []byte(hex.EncodeToString(b))
			var f *os.File
			if f, err = os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
				_, err = f.Write(b)
				err = errors.Join(err, f.Sync(), f.Close())
			}
		}
		if err != nil {
			return nil, err
		}
		key = strings.TrimSpace(string(b))
	}
	if len(key) < 32 {
		return nil, fmt.Errorf("the key for stored secrets is too short: use at least 32 random characters (TAGPROOF_SECRET_KEY, or %s)", KeyFile)
	}
	sum := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	return &Vault{gcm, sha256.Sum256([]byte("mark\x00" + key))}, err
}

// Seal hides a secret. It opens only for the same owner, so a secret copied to another row is worthless.
func (v *Vault) Seal(secret []byte, owner string) []byte {
	nonce := make([]byte, v.gcm.NonceSize())
	rand.Read(nonce)
	return v.gcm.Seal(nonce, nonce, secret, []byte(owner))
}

func (v *Vault) Open(sealed []byte, owner string) ([]byte, error) {
	n := v.gcm.NonceSize()
	if len(sealed) < n {
		return nil, ErrKey
	}
	out, err := v.gcm.Open(nil, sealed[:n], sealed[n:], []byte(owner))
	if err != nil {
		return nil, ErrKey
	}
	return out, nil
}

// Mark is the same for the same text and says nothing about it to whoever lacks the key.
func (v *Vault) Mark(text string) string {
	m := hmac.New(sha256.New, v.mark[:])
	m.Write([]byte(text))
	return hex.EncodeToString(m.Sum(nil)[:16])
}
