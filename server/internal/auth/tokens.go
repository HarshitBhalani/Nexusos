package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	tokenIssuer   = "nexusos"
	tokenAudience = "nexusos-api"
)

// AccessClaims are the claims inside an access token (doc 07).
type AccessClaims struct {
	SessionID    uuid.UUID  `json:"sid"`
	TenantID     *uuid.UUID `json:"tid,omitempty"`
	MembershipID *uuid.UUID `json:"mid,omitempty"`
	PermsVersion int        `json:"pv,omitempty"`
	jwt.RegisteredClaims
}

// UserID returns the subject as a UUID.
func (c AccessClaims) UserID() (uuid.UUID, error) { return uuid.Parse(c.Subject) }

// TokenIssuer signs and verifies access tokens with Ed25519.
type TokenIssuer struct {
	keyID string
	priv  ed25519.PrivateKey
	pub   ed25519.PublicKey
	// verify holds the keys tokens are accepted under, by key id: the
	// signing key and, during a rotation, the previous one.
	verify map[string]ed25519.PublicKey
	ttl    time.Duration
	now    func() time.Time
}

// NewTokenIssuer builds an issuer from a 32-byte Ed25519 seed.
func NewTokenIssuer(seed []byte, keyID string, ttl time.Duration) (*TokenIssuer, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("signing key seed must be %d bytes, got %d", ed25519.SeedSize, len(seed))
	}
	if keyID == "" {
		return nil, errors.New("key id is required")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return &TokenIssuer{keyID: keyID, priv: priv, pub: pub, verify: map[string]ed25519.PublicKey{keyID: pub}, ttl: ttl, now: time.Now}, nil
}

// AcceptPrevious keeps verifying tokens signed with the key being rotated out,
// so a rotation does not sign everyone out. New tokens are signed only with
// the current key; drop the previous one after one access-token TTL.
func (t *TokenIssuer) AcceptPrevious(seed []byte, keyID string) error {
	if len(seed) != ed25519.SeedSize {
		return fmt.Errorf("previous signing key seed must be %d bytes, got %d", ed25519.SeedSize, len(seed))
	}
	if keyID == "" || keyID == t.keyID {
		return errors.New("previous key id must be set and differ from the current key id")
	}
	t.verify[keyID] = ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	return nil
}

// GenerateSeed returns a random Ed25519 seed (for local development keys).
func GenerateSeed() ([]byte, error) {
	seed := make([]byte, ed25519.SeedSize)
	_, err := rand.Read(seed)
	return seed, err
}

func (t *TokenIssuer) TTL() time.Duration { return t.ttl }

// Issue signs an access token.
func (t *TokenIssuer) Issue(userID, sessionID uuid.UUID, tenantID, membershipID *uuid.UUID, permsVersion int) (string, time.Time, error) {
	now := t.now()
	exp := now.Add(t.ttl)
	jti, err := uuid.NewV7()
	if err != nil {
		return "", time.Time{}, err
	}
	claims := AccessClaims{
		SessionID:    sessionID,
		TenantID:     tenantID,
		MembershipID: membershipID,
		PermsVersion: permsVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Audience:  jwt.ClaimStrings{tokenAudience},
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
			ID:        jti.String(),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	tok.Header["kid"] = t.keyID
	signed, err := tok.SignedString(t.priv)
	return signed, exp, err
}

// ErrTokenExpired distinguishes expiry (client should refresh) from invalid tokens.
var ErrTokenExpired = errors.New("access token expired")

// Parse verifies signature, algorithm, issuer, audience and expiry.
func (t *TokenIssuer) Parse(raw string) (AccessClaims, error) {
	var claims AccessClaims
	_, err := jwt.ParseWithClaims(raw, &claims, func(tok *jwt.Token) (any, error) {
		kid, _ := tok.Header["kid"].(string)
		pub, ok := t.verify[kid]
		if !ok {
			return nil, fmt.Errorf("unknown key id %q", kid)
		}
		return pub, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(tokenAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(5*time.Second),
		jwt.WithTimeFunc(t.now),
	)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return AccessClaims{}, ErrTokenExpired
	}
	if err != nil {
		return AccessClaims{}, err
	}
	if _, err := claims.UserID(); err != nil {
		return AccessClaims{}, errors.New("invalid subject")
	}
	return claims, nil
}

// NewRefreshToken returns an opaque 256-bit token and its SHA-256 hash.
// Only the hash is stored.
func NewRefreshToken() (raw string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, HashRefreshToken(raw), nil
}

// HashRefreshToken hashes a presented refresh token for lookup.
func HashRefreshToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// NewOpaqueToken returns a random 256-bit URL-safe token and its SHA-256
// hash, for links sent by email (invitations). Only the hash is stored.
func NewOpaqueToken() (raw string, hash []byte, err error) { return NewRefreshToken() }

// HashOpaqueToken hashes a presented opaque token for lookup.
func HashOpaqueToken(raw string) []byte { return HashRefreshToken(raw) }
