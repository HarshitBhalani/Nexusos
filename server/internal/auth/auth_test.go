package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected format %q", h)
	}
	ok, rehash, err := VerifyPassword("correct horse battery", h)
	if err != nil || !ok || rehash {
		t.Fatalf("verify = %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := VerifyPassword("wrong horse battery", h); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("salt not random")
	}
}

func TestVerifyFlagsWeakParams(t *testing.T) {
	// Same password hashed with m=19456,t=2,p=1.
	weak := "$argon2id$v=19$m=19456,t=2,p=1$c29tZXNhbHRzb21lc2FsdA$" +
		"placeholderplaceholderplaceholderpla"
	_, rehash, err := VerifyPassword("x", weak)
	if err != nil || !rehash {
		t.Fatalf("expected needsRehash for weak params, got rehash=%v err=%v", rehash, err)
	}
}

func TestPasswordStrength(t *testing.T) {
	cases := []struct {
		pw   string
		ok   bool
		want string
	}{
		{"short", false, "at least"},
		{"password123", false, "too common"},
		{"aaaaaaaaaaaa", false, "repetitive"},
		{"ravi.sharma#2026", false, "must not contain"},
		{"ShreeSweets2026!", false, "must not contain"},
		{"Kite-Lantern-Moss-42", true, ""},
	}
	for _, c := range cases {
		err := CheckPasswordStrength(c.pw, "ravi.sharma@example.com", "Ravi", "Shree Sweets", "shreesweets")
		if (err == nil) != c.ok {
			t.Errorf("%q: err = %v, want ok=%v", c.pw, err, c.ok)
			continue
		}
		if err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: error %q does not mention %q", c.pw, err, c.want)
		}
	}
}

func newIssuer(t *testing.T) *TokenIssuer {
	t.Helper()
	seed, _ := GenerateSeed()
	ti, err := NewTokenIssuer(seed, "k1", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return ti
}

func TestAccessTokenRoundTrip(t *testing.T) {
	ti := newIssuer(t)
	user, sess, tenant, mem := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	raw, exp, err := ti.Issue(user, sess, &tenant, &mem, 3)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) > 15*time.Minute || time.Until(exp) < 14*time.Minute {
		t.Errorf("unexpected expiry %v", exp)
	}
	c, err := ti.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := c.UserID()
	if uid != user || c.SessionID != sess || *c.TenantID != tenant || *c.MembershipID != mem || c.PermsVersion != 3 {
		t.Errorf("claims mismatch: %+v", c)
	}
}

func TestAccessTokenRejections(t *testing.T) {
	ti := newIssuer(t)
	raw, _, _ := ti.Issue(uuid.New(), uuid.New(), nil, nil, 0)

	t.Run("expired", func(t *testing.T) {
		ti.now = func() time.Time { return time.Now().Add(time.Hour) }
		defer func() { ti.now = time.Now }()
		if _, err := ti.Parse(raw); err != ErrTokenExpired {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("other key", func(t *testing.T) {
		if _, err := newIssuer(t).Parse(raw); err == nil {
			t.Fatal("token from another key accepted")
		}
	})
	t.Run("tampered payload", func(t *testing.T) {
		parts := strings.Split(raw, ".")
		parts[1] = parts[1][:len(parts[1])-2] + "AA"
		if _, err := ti.Parse(strings.Join(parts, ".")); err == nil {
			t.Fatal("tampered token accepted")
		}
	})
	t.Run("alg none", func(t *testing.T) {
		// {"alg":"none","kid":"k1"} . payload . (empty signature)
		parts := strings.Split(raw, ".")
		none := "eyJhbGciOiJub25lIiwia2lkIjoiazEifQ." + parts[1] + "."
		if _, err := ti.Parse(none); err == nil {
			t.Fatal("alg=none accepted")
		}
	})
}

func TestRefreshTokens(t *testing.T) {
	raw, hash, err := NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 43 || string(HashRefreshToken(raw)) != string(hash) {
		t.Fatal("refresh token hash mismatch")
	}
	raw2, _, _ := NewRefreshToken()
	if raw == raw2 {
		t.Fatal("refresh tokens not random")
	}
}

func TestOTP(t *testing.T) {
	h, err := NewOTPHasher([]byte(strings.Repeat("s", 32)))
	if err != nil {
		t.Fatal(err)
	}
	code, err := GenerateOTP()
	if err != nil || len(code) != 6 {
		t.Fatalf("code %q err %v", code, err)
	}
	stored := h.Hash("verify_email", "A@B.com", code)
	if !h.Matches("verify_email", "a@b.com", code, stored) {
		t.Fatal("same purpose/subject must match (email case-insensitive)")
	}
	if h.Matches("reset_password", "a@b.com", code, stored) {
		t.Fatal("code must be bound to purpose")
	}
	if h.Matches("verify_email", "c@d.com", code, stored) {
		t.Fatal("code must be bound to subject")
	}
	if _, err := NewOTPHasher([]byte("short")); err == nil {
		t.Fatal("short secret accepted")
	}
	if NormaliseOTP(" 123-456 ") != "123456" || NormaliseOTP("12345a") != "" || NormaliseOTP("1234567") != "" {
		t.Fatal("NormaliseOTP wrong")
	}
}

func TestTokenKeyRotation(t *testing.T) {
	oldSeed, _ := GenerateSeed()
	newSeed, _ := GenerateSeed()
	oldIssuer, err := NewTokenIssuer(oldSeed, "k1", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := oldIssuer.Issue(uuid.New(), uuid.New(), nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := NewTokenIssuer(newSeed, "k2", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotated.Parse(tok); err == nil {
		t.Fatal("token of an unknown key accepted")
	}
	if err := rotated.AcceptPrevious(newSeed, "k2"); err == nil {
		t.Fatal("previous key id equal to the current one accepted")
	}
	if err := rotated.AcceptPrevious(oldSeed, "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := rotated.Parse(tok); err != nil {
		t.Fatalf("token of the previous key rejected during rotation: %v", err)
	}
	// A token claiming the previous kid but signed with another key fails.
	impostor, _ := NewTokenIssuer(newSeed, "k1", 15*time.Minute)
	forged, _, _ := impostor.Issue(uuid.New(), uuid.New(), nil, nil, 0)
	if _, err := rotated.Parse(forged); err == nil {
		t.Fatal("forged token accepted")
	}
	fresh, _, _ := rotated.Issue(uuid.New(), uuid.New(), nil, nil, 0)
	if _, err := rotated.Parse(fresh); err != nil {
		t.Fatal(err)
	}
}
