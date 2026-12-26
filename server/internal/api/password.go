package api

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	passwordRounds = 600_000 // PBKDF2 with SHA-256, as OWASP recommends
	passwordMin    = 10
	passwordMax    = 200
)

// hashing limits how many passwords are worked on at once: each takes a processor for some tenths of a second, and
// somebody who sends hundreds must not stop everything else.
var hashing = make(chan struct{}, 2)

func derive(password string, salt []byte, rounds int) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	key, err := pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	if err != nil {
		panic(err) // only for a key length nobody asks for
	}
	return key
}

var enc = base64.RawStdEncoding

func hashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", passwordRounds, enc.EncodeToString(salt), enc.EncodeToString(derive(password, salt, passwordRounds)))
}

// nobody is what a password is compared with when there is no such user, so that the answer takes as long.
var nobody = sync.OnceValue(func() string { return hashPassword(rand.Text()) })

func passwordOK(password, hash string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" || len(password) > passwordMax*4 {
		return false
	}
	rounds, err1 := strconv.Atoi(parts[1])
	salt, err2 := enc.DecodeString(parts[2])
	want, err3 := enc.DecodeString(parts[3])
	if errors.Join(err1, err2, err3) != nil || rounds < 1 {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, rounds), want) == 1
}

// checkPassword says what is wrong with a new password. Length is what counts: rules about digits and signs make people
// choose worse ones.
func checkPassword(password, email string) error {
	switch n := utf8.RuneCountInString(password); {
	case !utf8.ValidString(password):
		return errors.New("The password holds characters that cannot be read.")
	case n < passwordMin:
		return fmt.Errorf("Use at least %d characters. A few words in a row are fine.", passwordMin)
	case n > passwordMax:
		return fmt.Errorf("Use %d characters at most.", passwordMax)
	case strings.EqualFold(password, email), strings.Count(password, password[:1]) == len(password):
		return errors.New("That password is too easy to guess.")
	}
	return nil
}
