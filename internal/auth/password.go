// Package auth handles passwords and login sessions.
package auth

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
	"unicode/utf8"
)

// PBKDF2 with SHA-256 is in Go's standard library and approved by NIST.
// 600,000 rounds is OWASP's current recommendation: slow enough that guessing
// billions of passwords is impractical, fast enough (a fraction of a second)
// for one real login.
const (
	iterations = 600_000
	saltBytes  = 16
	keyBytes   = 32
	prefix     = "pbkdf2-sha256"
)

var (
	ErrPasswordTooShort = errors.New("password must be at least 8 characters")
	ErrPasswordTooLong  = errors.New("password must be at most 128 characters")
	ErrWrongPassword    = errors.New("wrong email or password")
)

// HashPassword turns a password into a string that is safe to store.
// Result looks like: pbkdf2-sha256$600000$<salt>$<hash>
func HashPassword(password string) (string, error) {
	if n := utf8.RuneCountInString(password); n < 8 {
		return "", ErrPasswordTooShort
	} else if n > 128 {
		return "", ErrPasswordTooLong
	}
	// A random salt makes every hash unique, even for two users with the same
	// password, so attackers can't use precomputed tables of common passwords.
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyBytes)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", prefix, iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// CheckPassword re-hashes the attempt with the stored salt and compares.
func CheckPassword(stored, attempt string) error {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != prefix {
		return errors.New("unrecognised password hash")
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil {
		return err
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return errors.New("corrupt password hash")
	}
	got, err := pbkdf2.Key(sha256.New, attempt, salt, iters, len(want))
	if err != nil {
		return err
	}
	// Constant-time compare: takes the same time whether the first byte or
	// the last byte differs, so timing can't leak how close a guess was.
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return ErrWrongPassword
	}
	return nil
}
