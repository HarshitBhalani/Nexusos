// Package identity implements registration, sign-in, sessions, password
// management and the /me endpoints (doc 07, doc 08).
package identity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/platform/ratelimit"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// Policy holds the security parameters (doc 07). Tests shorten some of them.
type Policy struct {
	OTPTTL            time.Duration
	OTPMaxAttempts    int
	ResendCooldown    time.Duration
	MaxSendsPerHour   int
	RegistrationTTL   time.Duration
	VerifyReplayGrace time.Duration // verify retried after success still signs in
	RefreshTTL        time.Duration // sliding
	SessionMaxAge     time.Duration // absolute
	RefreshRaceGrace  time.Duration // a just-rotated token is a race, not theft

	LoginPerEmail   ratelimit.Rule
	LoginPerIP      ratelimit.Rule
	RegisterPerIP   ratelimit.Rule
	VerifyPerIP     ratelimit.Rule
	ForgotPerEmail  ratelimit.Rule
	ForgotPerIP     ratelimit.Rule
	ResetPerIP      ratelimit.Rule
	RefreshPerIP    ratelimit.Rule
	InvitationPerIP ratelimit.Rule
}

func DefaultPolicy() Policy {
	return Policy{
		OTPTTL:            10 * time.Minute,
		OTPMaxAttempts:    5,
		ResendCooldown:    60 * time.Second,
		MaxSendsPerHour:   5,
		RegistrationTTL:   24 * time.Hour,
		VerifyReplayGrace: 15 * time.Minute,
		RefreshTTL:        30 * 24 * time.Hour,
		SessionMaxAge:     90 * 24 * time.Hour,
		RefreshRaceGrace:  10 * time.Second,

		LoginPerEmail:   ratelimit.Rule{Name: "login_email", Limit: 5, Window: time.Minute},
		LoginPerIP:      ratelimit.Rule{Name: "login_ip", Limit: 20, Window: time.Minute},
		RegisterPerIP:   ratelimit.Rule{Name: "register_ip", Limit: 3, Window: time.Hour},
		VerifyPerIP:     ratelimit.Rule{Name: "verify_ip", Limit: 30, Window: 10 * time.Minute},
		ForgotPerEmail:  ratelimit.Rule{Name: "forgot_email", Limit: 3, Window: time.Hour},
		ForgotPerIP:     ratelimit.Rule{Name: "forgot_ip", Limit: 10, Window: time.Hour},
		ResetPerIP:      ratelimit.Rule{Name: "reset_ip", Limit: 20, Window: 10 * time.Minute},
		RefreshPerIP:    ratelimit.Rule{Name: "refresh_ip", Limit: 120, Window: time.Minute},
		InvitationPerIP: ratelimit.Rule{Name: "invitation_ip", Limit: 30, Window: 10 * time.Minute},
	}
}

type Service struct {
	tx      *database.TxManager
	rdb     *redis.Client
	tokens  *auth.TokenIssuer
	otp     *auth.OTPHasher
	jobs    jobs.Enqueuer
	limiter *ratelimit.Limiter
	guard   *ratelimit.LoginGuard
	log     *slog.Logger
	policy  Policy
	access  AccessInvalidator
}

type Deps struct {
	Tx     *database.TxManager
	Redis  *redis.Client
	Tokens *auth.TokenIssuer
	OTP    *auth.OTPHasher
	Jobs   jobs.Enqueuer
	Log    *slog.Logger
	Policy Policy
	// Access drops cached tenant access when an invitation reactivates a
	// membership. Optional.
	Access AccessInvalidator
}

// AccessInvalidator is satisfied by *access.Loader.
type AccessInvalidator interface {
	Invalidate(ctx context.Context, tenantID, membershipID uuid.UUID) error
}

func NewService(d Deps) *Service {
	return &Service{tx: d.Tx, rdb: d.Redis, tokens: d.Tokens, otp: d.OTP, jobs: d.Jobs,
		limiter: ratelimit.New(d.Redis), guard: ratelimit.NewLoginGuard(d.Redis), log: d.Log, policy: d.Policy, access: d.Access}
}

// ───────────────────────────── Result types ─────────────────────────────

type User struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	Email           string    `json:"email"`
	Phone           *string   `json:"phone"`
	EmailVerified   bool      `json:"email_verified"`
	IsPlatformAdmin bool      `json:"is_platform_admin"`
}

type TenantSummary struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Slug   string    `json:"slug"`
	Status string    `json:"status"`
}

type RoleRef struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type Membership struct {
	MembershipID uuid.UUID     `json:"membership_id"`
	Tenant       TenantSummary `json:"tenant"`
	Roles        []RoleRef     `json:"roles"`
	IsOwner      bool          `json:"is_owner"`

	permsVersion int
	lastActive   *time.Time
}

type AuthSession struct {
	AccessToken string         `json:"access_token"`
	TokenType   string         `json:"token_type"`
	ExpiresAt   time.Time      `json:"expires_at"`
	SessionID   uuid.UUID      `json:"session_id"`
	User        User           `json:"user"`
	Tenant      *TenantSummary `json:"tenant"`
	Memberships []Membership   `json:"memberships"`
}

// Issued is an AuthSession plus the refresh token to set as a cookie
// (empty when the cookie is unchanged, e.g. switch-tenant).
type Issued struct {
	Session        AuthSession
	RefreshToken   string
	RefreshExpires time.Time
}

// ───────────────────────────── Errors ─────────────────────────────

func errInvalidCredentials() error {
	return apperr.New(apperr.KindAuthentication, "INVALID_CREDENTIALS", "Email or password is incorrect.")
}

func errRateLimited(wait time.Duration) error {
	return apperr.New(apperr.KindRateLimit, "RATE_LIMITED", "Too many attempts. Please wait and try again.").
		WithDetails(map[string]any{"retry_after_seconds": seconds(wait)})
}

func seconds(d time.Duration) int {
	s := int((d + time.Second - 1) / time.Second)
	return max(s, 1)
}

// allow applies a rate-limit rule; a Redis failure fails open (logged) so an
// outage doesn't lock everyone out.
func (s *Service) allow(ctx context.Context, r ratelimit.Rule, subject string) error {
	ok, wait, err := s.limiter.Allow(ctx, r, subject)
	if err != nil {
		s.log.WarnContext(ctx, "rate limiter unavailable", "rule", r.Name, "error", err)
		return nil
	}
	if !ok {
		return errRateLimited(wait)
	}
	return nil
}

func ipKey(ip netip.Addr) string {
	if !ip.IsValid() {
		return "unknown"
	}
	if ip.Is6() && !ip.Is4In6() {
		// Rate-limit IPv6 by /64: one host usually owns the whole prefix.
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.Unmap().String()
}

// ───────────────────────────── Sessions ─────────────────────────────

func revokedKey(sessionID uuid.UUID) string { return "rs:" + sessionID.String() }

// IsSessionRevoked is checked by the auth middleware for every request, so
// access tokens of revoked sessions stop working immediately rather than at
// expiry.
func (s *Service) IsSessionRevoked(ctx context.Context, sessionID uuid.UUID) (bool, error) {
	n, err := s.rdb.Exists(ctx, revokedKey(sessionID)).Result()
	return n > 0, err
}

func (s *Service) markRevoked(ctx context.Context, ids ...uuid.UUID) {
	for _, id := range ids {
		if err := s.rdb.Set(ctx, revokedKey(id), "1", s.tokens.TTL()+time.Minute).Err(); err != nil {
			s.log.ErrorContext(ctx, "mark session revoked", "session_id", id, "error", err)
		}
	}
}

// startSession creates a session and its first refresh token. tx must be
// scoped to the user.
func (s *Service) startSession(ctx context.Context, tx pgx.Tx, userID uuid.UUID, tenantID *uuid.UUID) (uuid.UUID, string, time.Time, error) {
	c := audit.ClientFrom(ctx)
	sessionID := uuid.Must(uuid.NewV7())
	var ip *string
	if c.IP.IsValid() {
		v := c.IP.String()
		ip = &v
	}
	now := time.Now()
	if _, err := tx.Exec(ctx, `
		INSERT INTO sessions (id, user_id, current_tenant_id, user_agent, ip, absolute_expires_at)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5::inet, $6)`,
		sessionID, userID, tenantID, truncate(c.UserAgent, 400), ip, now.Add(s.policy.SessionMaxAge)); err != nil {
		return uuid.Nil, "", time.Time{}, fmt.Errorf("insert session: %w", err)
	}
	raw, exp, err := s.newRefreshToken(ctx, tx, sessionID, now.Add(s.policy.SessionMaxAge))
	return sessionID, raw, exp, err
}

func (s *Service) newRefreshToken(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, absolute time.Time) (string, time.Time, error) {
	raw, hash, err := auth.NewRefreshToken()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(s.policy.RefreshTTL)
	if exp.After(absolute) {
		exp = absolute
	}
	if _, err := tx.Exec(ctx, `INSERT INTO refresh_tokens (id, session_id, token_hash, expires_at) VALUES ($1, $2, $3, $4)`,
		uuid.Must(uuid.NewV7()), sessionID, hash, exp); err != nil {
		return "", time.Time{}, fmt.Errorf("insert refresh token: %w", err)
	}
	return raw, exp, nil
}

// buildSession loads the user and memberships and issues an access token for
// the chosen tenant. preferred may be uuid.Nil (pick the most recently used).
// tx must be scoped to the user; this function changes the tenant scope while
// reading roles.
func (s *Service) buildSession(ctx context.Context, tx pgx.Tx, userID, sessionID, preferred uuid.UUID) (AuthSession, error) {
	u, err := loadUser(ctx, tx, userID)
	if err != nil {
		return AuthSession{}, err
	}
	ms, err := loadMemberships(ctx, tx, userID)
	if err != nil {
		return AuthSession{}, err
	}
	active := pickTenant(ms, preferred)

	var tenantID, membershipID *uuid.UUID
	pv := 0
	var tenant *TenantSummary
	if active != nil {
		t := active.Tenant
		tenant = &t
		tenantID, membershipID, pv = &t.ID, &active.MembershipID, active.permsVersion
		if _, err := tx.Exec(ctx, `UPDATE sessions SET current_tenant_id = $2, last_seen_at = now() WHERE id = $1`,
			sessionID, t.ID); err != nil {
			return AuthSession{}, err
		}
		if err := database.SetScope(ctx, tx, t.ID, userID); err != nil {
			return AuthSession{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE memberships SET last_active_at = now() WHERE id = $1`, active.MembershipID); err != nil {
			return AuthSession{}, err
		}
	} else if _, err := tx.Exec(ctx, `UPDATE sessions SET current_tenant_id = NULL, last_seen_at = now() WHERE id = $1`, sessionID); err != nil {
		return AuthSession{}, err
	}

	token, exp, err := s.tokens.Issue(userID, sessionID, tenantID, membershipID, pv)
	if err != nil {
		return AuthSession{}, err
	}
	return AuthSession{AccessToken: token, TokenType: "Bearer", ExpiresAt: exp, SessionID: sessionID,
		User: u, Tenant: tenant, Memberships: ms}, nil
}

// pickTenant returns the preferred membership if usable, else the most
// recently used usable one. Suspended/closed tenants are never active.
func pickTenant(ms []Membership, preferred uuid.UUID) *Membership {
	var best *Membership
	for i := range ms {
		m := &ms[i]
		if m.Tenant.Status != "active" && m.Tenant.Status != "onboarding" {
			continue
		}
		if m.Tenant.ID == preferred {
			return m
		}
		if best == nil || newer(m.lastActive, best.lastActive) {
			best = m
		}
	}
	return best
}

func newer(a, b *time.Time) bool {
	if a == nil {
		return false
	}
	return b == nil || a.After(*b)
}

func loadUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (User, error) {
	var u User
	var verified *time.Time
	err := tx.QueryRow(ctx, `SELECT id, name, email, phone, email_verified_at, is_platform_admin FROM users WHERE id = $1`, userID).
		Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &verified, &u.IsPlatformAdmin)
	if err != nil {
		return u, fmt.Errorf("load user: %w", err)
	}
	u.EmailVerified = verified != nil
	return u, nil
}

// loadMemberships lists the user's active memberships with roles. RLS lets a
// user read their own memberships across tenants; roles are tenant-isolated,
// so the scope is switched per tenant.
func loadMemberships(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]Membership, error) {
	if err := database.SetScope(ctx, tx, uuid.Nil, userID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT m.id, m.perms_version, m.last_active_at, t.id, t.name, t.slug, t.status
		FROM memberships m JOIN tenants t ON t.id = m.tenant_id
		WHERE m.user_id = $1 AND m.status = 'active'
		ORDER BY t.name`, userID)
	if err != nil {
		return nil, err
	}
	ms, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Membership, error) {
		var m Membership
		err := r.Scan(&m.MembershipID, &m.permsVersion, &m.lastActive, &m.Tenant.ID, &m.Tenant.Name, &m.Tenant.Slug, &m.Tenant.Status)
		return m, err
	})
	if err != nil {
		return nil, err
	}
	for i := range ms {
		if err := database.SetScope(ctx, tx, ms[i].Tenant.ID, userID); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `
			SELECT r.key, r.name, r.is_owner FROM membership_roles mr
			JOIN roles r ON r.tenant_id = mr.tenant_id AND r.id = mr.role_id
			WHERE mr.membership_id = $1 ORDER BY r.is_owner DESC, r.name`, ms[i].MembershipID)
		if err != nil {
			return nil, err
		}
		ms[i].Roles = []RoleRef{}
		for rows.Next() {
			var rr RoleRef
			var owner bool
			if err := rows.Scan(&rr.Key, &rr.Name, &owner); err != nil {
				rows.Close()
				return nil, err
			}
			ms[i].Roles = append(ms[i].Roles, rr)
			ms[i].IsOwner = ms[i].IsOwner || owner
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if err := database.SetScope(ctx, tx, uuid.Nil, userID); err != nil {
		return nil, err
	}
	if ms == nil {
		ms = []Membership{}
	}
	return ms, nil
}

func (s *Service) sendEmail(ctx context.Context, to, template string, data map[string]string) {
	if err := s.jobs.EnqueueEmail(ctx, jobs.Email{To: to, Template: template, Data: data}); err != nil {
		// The caller's operation already committed; the user can request a resend.
		s.log.ErrorContext(ctx, "enqueue email failed", "template", template, "error", err)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

var errNotFound = errors.New("not found")
