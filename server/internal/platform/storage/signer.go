package storage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Grant is what a signed URL allows: one operation on one key until Exp.
type Grant struct {
	Op          string `json:"op"` // "put" | "get"
	Key         string `json:"k"`
	MaxBytes    int64  `json:"n,omitempty"`  // put: the declared size; the body must match it
	ContentType string `json:"ct,omitempty"` // put: required request type; get: response type
	Filename    string `json:"fn,omitempty"` // get: Content-Disposition filename
	Inline      bool   `json:"in,omitempty"` // get: display (images) instead of download
	Exp         int64  `json:"exp"`
}

// ErrBadToken covers malformed, tampered and expired tokens alike; callers
// must not reveal which.
var ErrBadToken = errors.New("storage: invalid or expired link")

// Signer issues and verifies HMAC-SHA256 tokens for Grants. The token is the
// whole capability: base64url(json) + "." + base64url(mac).
type Signer struct {
	key []byte
	now func() time.Time
}

func NewSigner(key []byte) *Signer { return &Signer{key: key, now: time.Now} }

func (s *Signer) mac(payload string) string {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte("nexusos-file-v1|"))
	h.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Sign returns a token valid for ttl.
func (s *Signer) Sign(g Grant, ttl time.Duration) (token string, expires time.Time) {
	expires = s.now().Add(ttl).UTC().Truncate(time.Second)
	g.Exp = expires.Unix()
	b, _ := json.Marshal(g) // Grant has only plain fields
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + s.mac(payload), expires
}

// Verify checks the MAC, expiry, operation and key shape.
func (s *Signer) Verify(token, op string) (Grant, error) {
	payload, mac, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(s.mac(payload))) {
		return Grant{}, ErrBadToken
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Grant{}, ErrBadToken
	}
	var g Grant
	if err := json.Unmarshal(b, &g); err != nil || g.Op != op || !ValidKey(g.Key) || s.now().Unix() >= g.Exp {
		return Grant{}, ErrBadToken
	}
	return g, nil
}
