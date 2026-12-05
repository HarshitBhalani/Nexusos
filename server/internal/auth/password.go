// Package auth contains credential primitives: password hashing, access
// tokens, refresh tokens and one-time codes. It has no database access.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters (doc 07): 64 MiB, 3 iterations, 2 lanes.
const (
	argonMemory  = 64 * 1024
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16

	MinPasswordLength = 10
	MaxPasswordLength = 128
)

// HashPassword returns a PHC-formatted argon2id hash.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword checks password against an encoded hash in constant time.
// needsRehash is true when the hash used weaker parameters than current.
func VerifyPassword(password, encoded string) (ok, needsRehash bool, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, false, errors.New("unsupported password hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, false, errors.New("unsupported argon2 version")
	}
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return false, false, fmt.Errorf("parse argon2 params: %w", err)
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, false, err
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false, false, err
	}
	got := argon2.IDKey([]byte(password), salt, iterations, memory, threads, uint32(len(want))) //nolint:gosec // len(want) is 32
	ok = subtle.ConstantTimeCompare(got, want) == 1
	needsRehash = memory < argonMemory || iterations < argonTime || threads < argonThreads
	return ok, needsRehash, nil
}

// dummyHash is verified when an account doesn't exist, so login takes the
// same time whether or not the email is registered (no user enumeration).
var dummyHash = func() string {
	h, err := HashPassword("nexusos-timing-equaliser")
	if err != nil {
		panic(err)
	}
	return h
}()

// BurnPasswordCheck spends the same time as a real verification.
func BurnPasswordCheck(password string) { _, _, _ = VerifyPassword(password, dummyHash) }

//go:embed common_passwords.txt
var commonPasswordsRaw string

var commonPasswords = func() map[string]bool {
	m := map[string]bool{}
	for _, line := range strings.Split(commonPasswordsRaw, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			m[strings.ToLower(line)] = true
		}
	}
	return m
}()

// ErrWeakPassword carries a user-facing reason.
type ErrWeakPassword struct{ Reason string }

func (e ErrWeakPassword) Error() string { return e.Reason }

// CheckPasswordStrength enforces the password policy. personal holds values
// (email, name, business name) the password must not contain.
func CheckPasswordStrength(password string, personal ...string) error {
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLength {
		return ErrWeakPassword{fmt.Sprintf("Password must be at least %d characters.", MinPasswordLength)}
	}
	if n > MaxPasswordLength {
		return ErrWeakPassword{fmt.Sprintf("Password must be at most %d characters.", MaxPasswordLength)}
	}
	lower := strings.ToLower(password)
	if commonPasswords[lower] {
		return ErrWeakPassword{"This password is too common. Choose a less predictable one."}
	}
	for _, p := range personal {
		p = strings.ToLower(strings.TrimSpace(p))
		if at := strings.IndexByte(p, '@'); at > 0 {
			p = p[:at]
		}
		if len(p) >= 4 && strings.Contains(lower, p) {
			return ErrWeakPassword{"Password must not contain your email, name or business name."}
		}
	}
	if distinctRunes(password) < 4 {
		return ErrWeakPassword{"Password is too repetitive."}
	}
	return nil
}

func distinctRunes(s string) int {
	seen := map[rune]bool{}
	for _, r := range s {
		seen[r] = true
	}
	return len(seen)
}
