package identity

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/mailer"
	"github.com/nexusos/nexusos/server/internal/platform/ratelimit"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/validate"
)

const otpPurposeRegistration = "registration"

var sendsPerEmail = ratelimit.Rule{Name: "otp_send_email", Window: time.Hour}

type RegisterInput struct {
	OwnerName    string  `json:"owner_name"`
	Email        string  `json:"email"`
	Phone        *string `json:"phone"`
	Password     string  `json:"password"`
	BusinessName string  `json:"business_name"`
	Country      *string `json:"country"`
	State        *string `json:"state"`
	City         *string `json:"city"`
	AcceptTerms  bool    `json:"accept_terms"`
}

type Registration struct {
	RegistrationID    uuid.UUID `json:"registration_id"`
	Email             string    `json:"email"`
	ResendAvailableAt time.Time `json:"resend_available_at"`
	CodeExpiresAt     time.Time `json:"code_expires_at"`
}

// registrationPayload is stored until verification. AccountExists marks a
// registration for an email that already has an account: it behaves the
// same for the caller, but no code can ever verify it.
type registrationPayload struct {
	OwnerName     string  `json:"owner_name"`
	Phone         *string `json:"phone,omitempty"`
	PasswordHash  string  `json:"password_hash"`
	BusinessName  string  `json:"business_name"`
	Country       string  `json:"country"`
	State         *string `json:"state,omitempty"`
	City          *string `json:"city,omitempty"`
	AccountExists bool    `json:"account_exists,omitempty"`
}

var (
	phonePattern   = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
	countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)
)

// NormaliseEmail trims and validates an email address. Case is preserved
// for display; lookups are case-insensitive (citext).
func NormaliseEmail(raw string) (string, bool) { return validate.Email(raw) }

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func optionalTrim(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func (in *RegisterInput) validate() error {
	f := httpx.FieldErrors{}
	in.OwnerName = strings.TrimSpace(in.OwnerName)
	in.BusinessName = strings.TrimSpace(in.BusinessName)
	in.Phone, in.State, in.City, in.Country = optionalTrim(in.Phone), optionalTrim(in.State), optionalTrim(in.City), optionalTrim(in.Country)

	if n := runeLen(in.OwnerName); n < 1 || n > 120 {
		f.Add("owner_name", "Enter your name (up to 120 characters).")
	}
	if e, ok := NormaliseEmail(in.Email); ok {
		in.Email = e
	} else {
		f.Add("email", "Enter a valid email address.")
	}
	if in.Phone != nil && !phonePattern.MatchString(*in.Phone) {
		f.Add("phone", "Enter 7–15 digits, optionally starting with +.")
	}
	if n := runeLen(in.BusinessName); n < 2 || n > 120 {
		f.Add("business_name", "Enter the business name (2–120 characters).")
	}
	if in.Country != nil && !countryPattern.MatchString(*in.Country) {
		f.Add("country", "Use a two-letter country code, e.g. IN.")
	}
	if in.State != nil && runeLen(*in.State) > 80 {
		f.Add("state", "Use at most 80 characters.")
	}
	if in.City != nil && runeLen(*in.City) > 80 {
		f.Add("city", "Use at most 80 characters.")
	}
	if err := auth.CheckPasswordStrength(in.Password, in.OwnerName, in.Email, in.BusinessName); err != nil {
		var weak auth.ErrWeakPassword
		if errors.As(err, &weak) {
			f.Add("password", weak.Reason)
		} else {
			return err
		}
	}
	if !in.AcceptTerms {
		f.Add("accept_terms", "You must accept the terms to continue.")
	}
	return f.Err()
}

// Register starts a registration and emails a code. The response doesn't
// reveal whether the email already has an account.
func (s *Service) Register(ctx context.Context, in RegisterInput) (Registration, error) {
	if err := in.validate(); err != nil {
		return Registration{}, err
	}
	if err := s.allow(ctx, s.policy.RegisterPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return Registration{}, err
	}
	// Hash before looking anything up so both paths take the same time.
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return Registration{}, apperr.Internal(err)
	}
	country := "IN"
	if in.Country != nil {
		country = *in.Country
	}
	payload := registrationPayload{OwnerName: in.OwnerName, Phone: in.Phone, PasswordHash: hash,
		BusinessName: in.BusinessName, Country: country, State: in.State, City: in.City}
	if err := s.allowSend(ctx, in.Email); err != nil {
		return Registration{}, err
	}

	var (
		reg      Registration
		code     string
		exists   bool
		existing string // name on the existing account
	)
	err = s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT name FROM users WHERE email = $1`, in.Email).Scan(&existing)
		switch {
		case err == nil:
			exists = true
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		payload.AccountExists = exists

		var lastSent time.Time
		var id uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id, last_sent_at FROM pending_registrations
			WHERE email = $1 AND consumed_at IS NULL FOR UPDATE`, in.Email).Scan(&id, &lastSent)
		switch {
		case err == nil:
			if wait := time.Until(lastSent.Add(s.policy.ResendCooldown)); wait > 0 {
				return errRateLimited(wait)
			}
		case errors.Is(err, pgx.ErrNoRows):
			id = uuid.Nil
		default:
			return err
		}
		reg, code, err = s.storeRegistration(ctx, tx, id, in.Email, payload)
		return err
	})
	if err != nil {
		return Registration{}, err
	}
	if exists {
		s.sendEmail(ctx, in.Email, mailer.TplRegistrationExists, map[string]string{"name": existing})
	} else {
		s.sendEmail(ctx, in.Email, mailer.TplRegistrationCode, map[string]string{
			"name": in.OwnerName, "code": code, "minutes": strconv.Itoa(int(s.policy.OTPTTL.Minutes()))})
	}
	return reg, nil
}

func (s *Service) allowSend(ctx context.Context, email string) error {
	rule := sendsPerEmail
	rule.Limit = int64(s.policy.MaxSendsPerHour)
	return s.allow(ctx, rule, strings.ToLower(email))
}

// storeRegistration inserts (id == uuid.Nil) or refreshes an open
// registration with a new code.
func (s *Service) storeRegistration(ctx context.Context, tx pgx.Tx, id uuid.UUID, email string, p registrationPayload) (Registration, string, error) {
	code, err := auth.GenerateOTP()
	if err != nil {
		return Registration{}, "", err
	}
	if id == uuid.Nil {
		id = uuid.Must(uuid.NewV7())
	}
	codeHash := s.otp.Hash(otpPurposeRegistration, id.String(), code)
	if p.AccountExists {
		// Store a hash of a code nobody knows: verification can never succeed.
		decoy, err := auth.GenerateOTP()
		if err != nil {
			return Registration{}, "", err
		}
		codeHash = s.otp.Hash(otpPurposeRegistration+":decoy", id.String(), decoy)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return Registration{}, "", err
	}
	now := time.Now()
	codeExp := now.Add(s.policy.OTPTTL)
	_, err = tx.Exec(ctx, `
		INSERT INTO pending_registrations (id, email, payload, otp_hash, otp_expires_at, last_sent_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, otp_hash = EXCLUDED.otp_hash,
		  otp_expires_at = EXCLUDED.otp_expires_at, attempts = 0,
		  send_count = pending_registrations.send_count + 1, last_sent_at = EXCLUDED.last_sent_at,
		  expires_at = EXCLUDED.expires_at`,
		id, email, raw, codeHash, codeExp, now, now.Add(s.policy.RegistrationTTL))
	if err != nil {
		return Registration{}, "", fmt.Errorf("store registration: %w", err)
	}
	return Registration{RegistrationID: id, Email: email,
		ResendAvailableAt: now.Add(s.policy.ResendCooldown), CodeExpiresAt: codeExp}, code, nil
}

func errRegistrationNotFound() error {
	return apperr.New(apperr.KindNotFound, "REGISTRATION_NOT_FOUND",
		"This registration has expired or doesn't exist. Please start again.")
}

// ResendRegistration issues a new code; the previous one stops working.
func (s *Service) ResendRegistration(ctx context.Context, id uuid.UUID) (Registration, error) {
	if err := s.allow(ctx, s.policy.VerifyPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return Registration{}, err
	}
	var (
		reg   Registration
		code  string
		email string
		p     registrationPayload
		name  string
	)
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		var lastSent time.Time
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT email, payload, last_sent_at FROM pending_registrations
			WHERE id = $1 AND consumed_at IS NULL AND expires_at > now() FOR UPDATE`, id).Scan(&email, &raw, &lastSent)
		if errors.Is(err, pgx.ErrNoRows) {
			return errRegistrationNotFound()
		}
		if err != nil {
			return err
		}
		if wait := time.Until(lastSent.Add(s.policy.ResendCooldown)); wait > 0 {
			return errRateLimited(wait)
		}
		if err := s.allowSend(ctx, email); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if p.AccountExists {
			if err := tx.QueryRow(ctx, `SELECT name FROM users WHERE email = $1`, email).Scan(&name); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		reg, code, err = s.storeRegistration(ctx, tx, id, email, p)
		return err
	})
	if err != nil {
		return Registration{}, err
	}
	if p.AccountExists {
		s.sendEmail(ctx, email, mailer.TplRegistrationExists, map[string]string{"name": name})
	} else {
		s.sendEmail(ctx, email, mailer.TplRegistrationCode, map[string]string{
			"name": p.OwnerName, "code": code, "minutes": strconv.Itoa(int(s.policy.OTPTTL.Minutes()))})
	}
	return reg, nil
}

func errOTP(code, msg string) *apperr.Error {
	kind := apperr.KindValidation
	if code == "OTP_ATTEMPTS_EXCEEDED" {
		kind = apperr.KindRateLimit
	}
	return apperr.New(kind, code, msg)
}

// VerifyRegistration checks the code and creates the user, tenant, system
// roles and owner membership in one transaction, then signs the user in.
func (s *Service) VerifyRegistration(ctx context.Context, id uuid.UUID, rawCode string) (Issued, error) {
	if err := s.allow(ctx, s.policy.VerifyPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return Issued{}, err
	}
	code := auth.NormaliseOTP(rawCode)
	var (
		out     Issued
		failure error // returned after commit so the attempt counter persists
	)
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		var (
			email                string
			raw, codeHash        []byte
			codeExp, expiresAt   time.Time
			attempts             int
			consumedAt           *time.Time
			resultUser, resultTn *uuid.UUID
		)
		err := tx.QueryRow(ctx, `
			SELECT email, payload, otp_hash, otp_expires_at, attempts, consumed_at, result_user_id, result_tenant_id, expires_at
			FROM pending_registrations WHERE id = $1 FOR UPDATE`, id).
			Scan(&email, &raw, &codeHash, &codeExp, &attempts, &consumedAt, &resultUser, &resultTn, &expiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return errRegistrationNotFound()
		}
		if err != nil {
			return err
		}
		matches := s.otp.Matches(otpPurposeRegistration, id.String(), code, codeHash)

		// Already verified: a retry with the same code signs in again.
		if consumedAt != nil {
			if resultUser == nil || time.Since(*consumedAt) > s.policy.VerifyReplayGrace || !matches {
				return errRegistrationNotFound()
			}
			out, err = s.signIn(ctx, tx, *resultUser, deref(resultTn))
			return err
		}
		if time.Now().After(expiresAt) {
			return errRegistrationNotFound()
		}
		if attempts >= s.policy.OTPMaxAttempts {
			return errOTP("OTP_ATTEMPTS_EXCEEDED", "Too many incorrect codes. Request a new code.")
		}
		if time.Now().After(codeExp) {
			return errOTP("OTP_EXPIRED", "This code has expired. Request a new code.")
		}
		if !matches {
			if _, err := tx.Exec(ctx, `UPDATE pending_registrations SET attempts = attempts + 1 WHERE id = $1`, id); err != nil {
				return err
			}
			failure = errOTP("OTP_INVALID", "The code is incorrect.").WithDetails(map[string]any{
				"attempts_remaining": max(s.policy.OTPMaxAttempts-attempts-1, 0)})
			return nil
		}

		var p registrationPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if p.AccountExists { // unreachable: a decoy hash never matches
			return errRegistrationNotFound()
		}
		userID, tenantID, err := s.createAccount(ctx, tx, email, p)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pending_registrations
			SET consumed_at = now(), result_user_id = $2, result_tenant_id = $3, payload = '{}'::jsonb
			WHERE id = $1`, id, userID, tenantID); err != nil {
			return err
		}
		out, err = s.signIn(ctx, tx, userID, tenantID)
		return err
	})
	if err != nil {
		return Issued{}, err
	}
	if failure != nil {
		return Issued{}, failure
	}
	return out, nil
}

func deref(p *uuid.UUID) uuid.UUID {
	if p == nil {
		return uuid.Nil
	}
	return *p
}

// signIn starts a session inside tx and builds the response.
func (s *Service) signIn(ctx context.Context, tx pgx.Tx, userID, preferredTenant uuid.UUID) (Issued, error) {
	if err := database.SetScope(ctx, tx, uuid.Nil, userID); err != nil {
		return Issued{}, err
	}
	sessionID, refresh, refreshExp, err := s.startSession(ctx, tx, userID, nil)
	if err != nil {
		return Issued{}, err
	}
	sess, err := s.buildSession(ctx, tx, userID, sessionID, preferredTenant)
	if err != nil {
		return Issued{}, err
	}
	return Issued{Session: sess, RefreshToken: refresh, RefreshExpires: refreshExp}, nil
}

// createAccount creates the user and their first tenant.
func (s *Service) createAccount(ctx context.Context, tx pgx.Tx, email string, p registrationPayload) (uuid.UUID, uuid.UUID, error) {
	userID := uuid.Must(uuid.NewV7())
	tenantID := uuid.Must(uuid.NewV7())

	_, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, phone, password_hash, email_verified_at)
		VALUES ($1, $2, $3, $4, $5, now())`, userID, email, p.OwnerName, p.Phone, p.PasswordHash)
	if database.IsUniqueViolation(err, "") {
		return uuid.Nil, uuid.Nil, apperr.Conflict("EMAIL_ALREADY_REGISTERED", "An account with this email already exists. Sign in instead.")
	}
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("insert user: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_preferences (user_id) VALUES ($1)`, userID); err != nil {
		return uuid.Nil, uuid.Nil, err
	}

	// Everything below is tenant-owned and checked by RLS.
	if err := database.SetScope(ctx, tx, tenantID, userID); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	slug, err := insertTenant(ctx, tx, tenantID, userID, p)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, tenantID); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT seed_payment_modes($1)`, tenantID); err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("seed payment modes: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT seed_order_types($1)`, tenantID); err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("seed order types: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT seed_print_templates($1)`, tenantID); err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("seed print templates: %w", err)
	}
	ownerRole, err := cloneRoleTemplates(ctx, tx, tenantID)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	membershipID := uuid.Must(uuid.NewV7())
	if _, err := tx.Exec(ctx, `INSERT INTO memberships (id, tenant_id, user_id, all_branches, last_active_at)
		VALUES ($1, $2, $3, true, now())`, membershipID, tenantID, userID); err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("insert membership: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO membership_roles (tenant_id, membership_id, role_id) VALUES ($1, $2, $3)`,
		tenantID, membershipID, ownerRole); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if err := audit.Record(ctx, tx, audit.Entry{TenantID: tenantID, ActorID: userID, Action: "tenant.created",
		EntityType: "tenant", EntityID: tenantID,
		After: map[string]any{"name": p.BusinessName, "slug": slug, "country": p.Country, "owner_user_id": userID}}); err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return userID, tenantID, nil
}

// insertTenant inserts the tenant, retrying with a random suffix when the
// slug is taken. Other tenants are invisible under RLS, so collisions are
// detected by the unique constraint inside a savepoint.
func insertTenant(ctx context.Context, tx pgx.Tx, tenantID, ownerID uuid.UUID, p registrationPayload) (string, error) {
	base := Slugify(p.BusinessName)
	for attempt := 0; attempt < 6; attempt++ {
		slug := base
		if attempt > 0 {
			slug = withSuffix(base, randomSuffix(4+attempt/2))
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			return "", err
		}
		_, err = sp.Exec(ctx, `INSERT INTO tenants (id, name, slug, country, state, city, owner_user_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, tenantID, p.BusinessName, slug, p.Country, p.State, p.City, ownerID)
		if err == nil {
			return slug, sp.Commit(ctx)
		}
		_ = sp.Rollback(ctx)
		if !database.IsUniqueViolation(err, "tenants_slug_key") {
			return "", fmt.Errorf("insert tenant: %w", err)
		}
	}
	return "", apperr.Conflict("CONFLICT", "Couldn't reserve a unique workspace address. Please retry.")
}

// cloneRoleTemplates creates the system roles and returns the owner role id.
func cloneRoleTemplates(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (uuid.UUID, error) {
	var owner uuid.UUID
	for _, t := range permissions.Templates {
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO roles (id, tenant_id, key, name, description, is_system, is_owner)
			VALUES ($1, $2, $3, $4, $5, true, $6)`, id, tenantID, t.Key, t.Name, t.Description, t.IsOwner); err != nil {
			return uuid.Nil, fmt.Errorf("insert role %s: %w", t.Key, err)
		}
		if t.IsOwner {
			owner = id
			continue
		}
		if len(t.Permissions) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO role_permissions (tenant_id, role_id, permission_key)
				SELECT $1, $2, unnest($3::text[])`, tenantID, id, t.Permissions); err != nil {
				return uuid.Nil, fmt.Errorf("grant role %s: %w", t.Key, err)
			}
		}
	}
	if owner == uuid.Nil {
		return uuid.Nil, errors.New("no owner role template")
	}
	return owner, nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns a business name into a tenant slug (max 40 characters).
func Slugify(name string) string {
	s := nonSlug.ReplaceAllString(strings.ToLower(name), "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		s = "business"
	}
	return s
}

func withSuffix(base, suffix string) string {
	max := 48 - len(suffix) - 1
	if len(base) > max {
		base = strings.TrimRight(base[:max], "-")
	}
	return base + "-" + suffix
}

func randomSuffix(n int) string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
