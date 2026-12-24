package identity

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/platform/mailer"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

const otpPurposeReset = "reset_password"

// ForgotPassword emails a reset code if the account exists. The caller
// always gets the same result.
func (s *Service) ForgotPassword(ctx context.Context, rawEmail string) error {
	email, ok := NormaliseEmail(rawEmail)
	if !ok {
		f := httpx.FieldErrors{}
		f.Add("email", "Enter a valid email address.")
		return f.Err()
	}
	if err := s.allow(ctx, s.policy.ForgotPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return err
	}
	if err := s.allow(ctx, s.policy.ForgotPerEmail, strings.ToLower(email)); err != nil {
		return err
	}
	var (
		userID uuid.UUID
		name   string
		code   string
	)
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id, name FROM users WHERE email = $1 AND status = 'active'`, email).Scan(&userID, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if code, err = auth.GenerateOTP(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM otp_codes WHERE user_id = $1 AND purpose = $2`, userID, otpPurposeReset); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO otp_codes (id, user_id, purpose, code_hash, expires_at) VALUES ($1, $2, $3, $4, $5)`,
			uuid.Must(uuid.NewV7()), userID, otpPurposeReset, s.otp.Hash(otpPurposeReset, userID.String(), code),
			time.Now().Add(s.policy.OTPTTL))
		return err
	})
	if err != nil {
		return err
	}
	if code != "" {
		s.sendEmail(ctx, email, mailer.TplPasswordResetCode, map[string]string{
			"name": name, "code": code, "minutes": strconv.Itoa(int(s.policy.OTPTTL.Minutes()))})
	}
	return nil
}

type ResetInput struct {
	Email       string `json:"email"`
	Code        string `json:"code"`
	NewPassword string `json:"new_password"`
}

var otpShape = regexp.MustCompile(`^[0-9]{6}$`)

// ResetPassword sets a new password with an emailed code and signs out
// every session. Wrong email and wrong code give the same error.
func (s *Service) ResetPassword(ctx context.Context, in ResetInput) error {
	if err := s.allow(ctx, s.policy.ResetPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return err
	}
	email, _ := NormaliseEmail(in.Email)
	code := auth.NormaliseOTP(in.Code)
	if email == "" || !otpShape.MatchString(code) {
		return errOTP("OTP_INVALID", "The code is incorrect.")
	}
	var (
		failure  error
		userID   uuid.UUID
		name     string
		sessions []uuid.UUID
	)
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		var (
			otpID     uuid.UUID
			hash      []byte
			expiresAt time.Time
			attempts  int
		)
		err := tx.QueryRow(ctx, `
			SELECT u.id, u.name, o.id, o.code_hash, o.expires_at, o.attempts
			FROM users u JOIN otp_codes o ON o.user_id = u.id AND o.purpose = $2 AND o.consumed_at IS NULL
			WHERE u.email = $1 AND u.status = 'active' FOR UPDATE OF o`, email, otpPurposeReset).
			Scan(&userID, &name, &otpID, &hash, &expiresAt, &attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			failure = errOTP("OTP_INVALID", "The code is incorrect.")
			return nil
		}
		if err != nil {
			return err
		}
		if attempts >= s.policy.OTPMaxAttempts {
			failure = errOTP("OTP_ATTEMPTS_EXCEEDED", "Too many incorrect codes. Request a new code.")
			return nil
		}
		if time.Now().After(expiresAt) {
			failure = errOTP("OTP_EXPIRED", "This code has expired. Request a new code.")
			return nil
		}
		if !s.otp.Matches(otpPurposeReset, userID.String(), code, hash) {
			_, err := tx.Exec(ctx, `UPDATE otp_codes SET attempts = attempts + 1 WHERE id = $1`, otpID)
			failure = errOTP("OTP_INVALID", "The code is incorrect.").WithDetails(map[string]any{
				"attempts_remaining": max(s.policy.OTPMaxAttempts-attempts-1, 0)})
			return err
		}
		if err := checkNewPassword(in.NewPassword, name, email); err != nil {
			failure = err // code stays valid so the user can pick another password
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE otp_codes SET consumed_at = now() WHERE id = $1`, otpID); err != nil {
			return err
		}
		sessions, err = s.setPassword(ctx, tx, userID, in.NewPassword, uuid.Nil)
		return err
	})
	if err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	s.markRevoked(ctx, sessions...)
	s.sendEmail(ctx, email, mailer.TplPasswordChanged, map[string]string{"name": name})
	return nil
}

func checkNewPassword(pw, name, email string) error {
	if err := auth.CheckPasswordStrength(pw, name, email); err != nil {
		var weak auth.ErrWeakPassword
		if errors.As(err, &weak) {
			f := httpx.FieldErrors{}
			f.Add("new_password", weak.Reason)
			return f.Err()
		}
		return err
	}
	return nil
}

// setPassword stores a new hash and revokes every session except keep.
// Returns the revoked session ids.
func (s *Service) setPassword(ctx context.Context, tx pgx.Tx, userID uuid.UUID, pw string, keep uuid.UUID) ([]uuid.UUID, error) {
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, password_changed_at = now() WHERE id = $1`, userID, hash); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `UPDATE sessions SET revoked_at = now(), revoked_reason = 'password_changed'
		WHERE user_id = $1 AND revoked_at IS NULL AND id <> $2 RETURNING id`, userID, keep)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM refresh_tokens WHERE session_id = ANY($1)`, ids); err != nil {
		return nil, err
	}
	// Signed-out devices must stop receiving pushes: revoke every push token
	// of the user except those registered by the session that stays signed in.
	if err := revokeUserDevices(ctx, tx, userID, keep, false); err != nil {
		return nil, err
	}
	err = audit.Record(ctx, tx, audit.Entry{ActorID: userID, Action: "user.password_changed",
		EntityType: "user", EntityID: userID, After: map[string]any{"sessions_revoked": len(ids)}})
	return ids, err
}

type ChangePasswordInput struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// ChangePassword changes the password and signs out all other sessions.
func (s *Service) ChangePassword(ctx context.Context, userID, sessionID uuid.UUID, in ChangePasswordInput) error {
	var (
		failure  error
		email    string
		name     string
		sessions []uuid.UUID
	)
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		if err := requireLiveSession(ctx, tx, sessionID, userID); err != nil {
			return err
		}
		var hash string
		if err := tx.QueryRow(ctx, `SELECT email, name, password_hash FROM users WHERE id = $1 FOR UPDATE`, userID).
			Scan(&email, &name, &hash); err != nil {
			return err
		}
		ok, _, err := auth.VerifyPassword(in.CurrentPassword, hash)
		if err != nil {
			return apperr.Internal(err)
		}
		if !ok {
			failure = apperr.New(apperr.KindAuthentication, "INVALID_CREDENTIALS", "The current password is incorrect.")
			return nil
		}
		if in.NewPassword == in.CurrentPassword {
			f := httpx.FieldErrors{}
			f.Add("new_password", "Choose a password different from the current one.")
			failure = f.Err()
			return nil
		}
		if err := checkNewPassword(in.NewPassword, name, email); err != nil {
			failure = err
			return nil
		}
		sessions, err = s.setPassword(ctx, tx, userID, in.NewPassword, sessionID)
		return err
	})
	if err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	s.markRevoked(ctx, sessions...)
	s.sendEmail(ctx, email, mailer.TplPasswordChanged, map[string]string{"name": name})
	return nil
}

// ───────────────────────────── /me ─────────────────────────────

type Preferences struct {
	Theme    string `json:"theme"`
	Language string `json:"language"`
}

type Me struct {
	User        User           `json:"user"`
	Tenant      *TenantSummary `json:"tenant"`
	Memberships []Membership   `json:"memberships"`
	Preferences Preferences    `json:"preferences"`
}

func (s *Service) Me(ctx context.Context, userID, tenantID uuid.UUID) (Me, error) {
	var me Me
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var err error
		if me.User, err = loadUser(ctx, tx, userID); err != nil {
			return err
		}
		if me.Memberships, err = loadMemberships(ctx, tx, userID); err != nil {
			return err
		}
		for i := range me.Memberships {
			if me.Memberships[i].Tenant.ID == tenantID {
				t := me.Memberships[i].Tenant
				me.Tenant = &t
			}
		}
		me.Preferences, err = loadPreferences(ctx, tx, userID)
		return err
	})
	return me, err
}

func loadPreferences(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (Preferences, error) {
	p := Preferences{Theme: "system", Language: "en"}
	err := tx.QueryRow(ctx, `SELECT theme, language FROM user_preferences WHERE user_id = $1`, userID).Scan(&p.Theme, &p.Language)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	return p, err
}

func (s *Service) Preferences(ctx context.Context, userID uuid.UUID) (Preferences, error) {
	var p Preferences
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var err error
		p, err = loadPreferences(ctx, tx, userID)
		return err
	})
	return p, err
}

type PreferencesUpdate struct {
	Theme    *string `json:"theme"`
	Language *string `json:"language"`
}

var languagePattern = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)

func (s *Service) UpdatePreferences(ctx context.Context, userID uuid.UUID, in PreferencesUpdate) (Preferences, error) {
	f := httpx.FieldErrors{}
	if in.Theme != nil && *in.Theme != "light" && *in.Theme != "dark" && *in.Theme != "system" {
		f.Add("theme", "Use light, dark or system.")
	}
	if in.Language != nil && !languagePattern.MatchString(*in.Language) {
		f.Add("language", "Use a language code such as en or hi-IN.")
	}
	if err := f.Err(); err != nil {
		return Preferences{}, err
	}
	var p Preferences
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO user_preferences (user_id, theme, language) VALUES ($1, COALESCE($2, 'system'), COALESCE($3, 'en'))
			ON CONFLICT (user_id) DO UPDATE SET theme = COALESCE($2, user_preferences.theme),
			                                    language = COALESCE($3, user_preferences.language)
			RETURNING theme, language`, userID, in.Theme, in.Language).Scan(&p.Theme, &p.Language)
	})
	return p, err
}

type Session struct {
	ID         uuid.UUID `json:"id"`
	UserAgent  *string   `json:"user_agent"`
	IP         *string   `json:"ip"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Current    bool      `json:"current"`
}

func (s *Service) Sessions(ctx context.Context, userID, currentID uuid.UUID) ([]Session, error) {
	var out []Session
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, user_agent, host(ip), created_at, last_seen_at, id = $2
			FROM sessions WHERE user_id = $1 AND revoked_at IS NULL AND absolute_expires_at > now()
			  AND EXISTS (SELECT 1 FROM refresh_tokens rt WHERE rt.session_id = sessions.id AND rt.used_at IS NULL AND rt.expires_at > now())
			ORDER BY id = $2 DESC, last_seen_at DESC`, userID, currentID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Session, error) {
			var x Session
			err := r.Scan(&x.ID, &x.UserAgent, &x.IP, &x.CreatedAt, &x.LastSeenAt, &x.Current)
			return x, err
		})
		return err
	})
	if out == nil {
		out = []Session{}
	}
	return out, err
}

// RevokeSession signs out one of the user's own sessions.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now(), revoked_reason = 'user_revoked'
			WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, sessionID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("Session not found.")
		}
		_, err = tx.Exec(ctx, `DELETE FROM refresh_tokens WHERE session_id = $1`, sessionID)
		return err
	})
	if err == nil {
		s.markRevoked(ctx, sessionID)
	}
	return err
}
