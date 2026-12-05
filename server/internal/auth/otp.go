package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

const OTPLength = 6

// OTPHasher hashes one-time codes with HMAC-SHA256 keyed by a server secret,
// bound to a purpose and subject so a code can't be replayed elsewhere.
type OTPHasher struct{ secret []byte }

func NewOTPHasher(secret []byte) (*OTPHasher, error) {
	if len(secret) < 32 {
		return nil, errors.New("OTP secret must be at least 32 bytes")
	}
	return &OTPHasher{secret: secret}, nil
}

// GenerateOTP returns a uniformly random numeric code.
func GenerateOTP() (string, error) {
	limit := big.NewInt(1_000_000)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (h *OTPHasher) Hash(purpose, subject, code string) []byte {
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(purpose))
	mac.Write([]byte{0})
	mac.Write([]byte(strings.ToLower(subject)))
	mac.Write([]byte{0})
	mac.Write([]byte(code))
	return mac.Sum(nil)
}

// Matches compares a presented code against a stored hash in constant time.
func (h *OTPHasher) Matches(purpose, subject, code string, stored []byte) bool {
	return hmac.Equal(h.Hash(purpose, subject, code), stored)
}

// NormaliseOTP strips spaces/dashes users type; returns "" if not 6 digits.
func NormaliseOTP(s string) string {
	s = strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(s))
	if len(s) != OTPLength {
		return ""
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}
