package identity

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/mailer"
	"github.com/nexusos/nexusos/server/internal/platform/metrics"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

type LoginInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func errLocked(wait time.Duration) error {
	return apperr.New(apperr.KindRateLimit, "ACCOUNT_LOCKED",
		"Too many failed sign-in attempts. Try again later or reset your password.").
		WithDetails(map[string]any{"retry_after_seconds": seconds(wait)})
}

// Login verifies credentials and starts a session. Unknown emails, wrong
// passwords and lockouts behave identically whether or not the account exists.
func (s *Service) Login(ctx context.Context, in LoginInput) (Issued, error) {
	email := strings.TrimSpace(in.Email)
	if email == "" || len(email) > 254 || in.Password == "" || len(in.Password) > 128 {
		return Issued{}, errInvalidCredentials()
	}
	key := strings.ToLower(email)
	if err := s.allow(ctx, s.policy.LoginPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return Issued{}, err
	}
	if err := s.allow(ctx, s.policy.LoginPerEmail, key); err != nil {
		return Issued{}, err
	}
	if wait, err := s.guard.Locked(ctx, key); err != nil {
		s.log.WarnContext(ctx, "login guard unavailable", "error", err)
	} else if wait > 0 {
		return Issued{}, errLocked(wait)
	}

	var (
		userID uuid.UUID
		hash   string
		status string
	)
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, password_hash, status FROM users WHERE email = $1`, email).
			Scan(&userID, &hash, &status)
	})
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Issued{}, err
	}

	ok, needsRehash := false, false
	if found {
		ok, needsRehash, err = auth.VerifyPassword(in.Password, hash)
		if err != nil {
			return Issued{}, apperr.Internal(err)
		}
	} else {
		auth.BurnPasswordCheck(in.Password)
	}
	if !ok {
		lock, err := s.guard.Failure(ctx, key)
		if err != nil {
			s.log.WarnContext(ctx, "login guard unavailable", "error", err)
		}
		if lock > 0 {
			return Issued{}, errLocked(lock)
		}
		return Issued{}, errInvalidCredentials()
	}
	if status != "active" {
		return Issued{}, apperr.New(apperr.KindAuthorization, "ACCOUNT_DISABLED", "This account has been disabled.")
	}
	if err := s.guard.Success(ctx, key); err != nil {
		s.log.WarnContext(ctx, "login guard unavailable", "error", err)
	}

	var out Issued
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		if needsRehash {
			if newHash, err := auth.HashPassword(in.Password); err == nil {
				if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, userID, newHash); err != nil {
					return err
				}
			}
		}
		var err error
		out, err = s.signIn(ctx, tx, userID, uuid.Nil)
		return err
	})
	return out, err
}

func errSession(code string) error {
	msg := "Your session has ended. Please sign in again."
	return apperr.New(apperr.KindAuthentication, code, msg)
}

// Refresh rotates the refresh token. Presenting a token that was already
// rotated (outside a short race window) is treated as theft: the session is
// revoked and the user is told by email.
func (s *Service) Refresh(ctx context.Context, rawToken string) (Issued, error) {
	if rawToken == "" {
		return Issued{}, errSession("SESSION_EXPIRED")
	}
	if err := s.allow(ctx, s.policy.RefreshPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return Issued{}, err
	}
	hash := auth.HashRefreshToken(rawToken)
	var (
		out         Issued
		failure     error
		reusedUser  uuid.UUID
		reusedEmail string
		reusedName  string
		revokedSess uuid.UUID
	)
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		var (
			tokenID, sessionID, userID uuid.UUID
			expiresAt, absolute        time.Time
			usedAt, revokedAt          *time.Time
			currentTenant              *uuid.UUID
			userStatus                 string
		)
		err := tx.QueryRow(ctx, `
			SELECT rt.id, rt.session_id, rt.expires_at, rt.used_at, s.user_id, s.absolute_expires_at,
			       s.revoked_at, s.current_tenant_id, u.status
			FROM refresh_tokens rt JOIN sessions s ON s.id = rt.session_id JOIN users u ON u.id = s.user_id
			WHERE rt.token_hash = $1 FOR UPDATE OF rt, s`, hash).
			Scan(&tokenID, &sessionID, &expiresAt, &usedAt, &userID, &absolute, &revokedAt, &currentTenant, &userStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			failure = errSession("SESSION_EXPIRED")
			return nil
		}
		if err != nil {
			return err
		}
		if revokedAt != nil {
			failure = errSession("SESSION_REVOKED")
			return nil
		}
		if usedAt != nil {
			if time.Since(*usedAt) <= s.policy.RefreshRaceGrace {
				// Another tab rotated this token a moment ago; the browser
				// already has the new cookie, so the client just retries.
				failure = apperr.Conflict("REFRESH_RACE", "The session was just refreshed. Retry the request.")
				return nil
			}
			if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now(), revoked_reason = 'refresh_reuse' WHERE id = $1`, sessionID); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1`, userID).Scan(&reusedEmail, &reusedName); err != nil {
				return err
			}
			if err := audit.Record(ctx, tx, audit.Entry{ActorType: "system", Action: "session.revoked_reuse",
				EntityType: "session", EntityID: sessionID, After: map[string]any{"user_id": userID}}); err != nil {
				return err
			}
			reusedUser, revokedSess = userID, sessionID
			failure = errSession("SESSION_REVOKED")
			return nil
		}
		now := time.Now()
		if now.After(expiresAt) || now.After(absolute) {
			failure = errSession("SESSION_EXPIRED")
			return nil
		}
		if userStatus != "active" {
			failure = errSession("SESSION_REVOKED")
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET used_at = now() WHERE id = $1`, tokenID); err != nil {
			return err
		}
		if err := database.SetScope(ctx, tx, uuid.Nil, userID); err != nil {
			return err
		}
		raw, rexp, err := s.newRefreshToken(ctx, tx, sessionID, absolute)
		if err != nil {
			return err
		}
		sess, err := s.buildSession(ctx, tx, userID, sessionID, deref(currentTenant))
		if err != nil {
			return err
		}
		out = Issued{Session: sess, RefreshToken: raw, RefreshExpires: rexp}
		return nil
	})
	if err != nil {
		return Issued{}, err
	}
	if reusedUser != uuid.Nil {
		s.markRevoked(ctx, revokedSess)
		metrics.RefreshReuse()
		s.log.WarnContext(ctx, "refresh token reuse: session revoked", "user_id", reusedUser, "session_id", revokedSess)
		s.sendEmail(ctx, reusedEmail, mailer.TplSessionRevoked, map[string]string{"name": reusedName})
	}
	if failure != nil {
		return Issued{}, failure
	}
	return out, nil
}

// Logout revokes the session behind a refresh token. Unknown tokens are
// ignored: logging out is always "successful".
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	var sessionID, userID uuid.UUID
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE sessions s SET revoked_at = now(), revoked_reason = 'logout'
			FROM refresh_tokens rt
			WHERE rt.token_hash = $1 AND rt.session_id = s.id AND s.revoked_at IS NULL
			RETURNING s.id, s.user_id`, auth.HashRefreshToken(rawToken)).Scan(&sessionID, &userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM refresh_tokens WHERE session_id = $1`, sessionID); err != nil {
			return err
		}
		return revokeUserDevices(ctx, tx, userID, sessionID, true)
	})
	if err == nil && sessionID != uuid.Nil {
		s.markRevoked(ctx, sessionID)
	}
	return err
}

// SwitchTenant makes another of the user's tenants active for the session.
func (s *Service) SwitchTenant(ctx context.Context, userID, sessionID, tenantID uuid.UUID) (AuthSession, error) {
	var out AuthSession
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		if err := requireLiveSession(ctx, tx, sessionID, userID); err != nil {
			return err
		}
		var status string
		err := tx.QueryRow(ctx, `
			SELECT t.status FROM memberships m JOIN tenants t ON t.id = m.tenant_id
			WHERE m.user_id = $1 AND m.tenant_id = $2 AND m.status = 'active'`, userID, tenantID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(apperr.KindAuthorization, "TENANT_ACCESS_DENIED", "You don't have access to this business.")
		}
		if err != nil {
			return err
		}
		if status != "active" && status != "onboarding" {
			return apperr.New(apperr.KindAuthorization, "TENANT_SUSPENDED", "This business is not active.")
		}
		out, err = s.buildSession(ctx, tx, userID, sessionID, tenantID)
		return err
	})
	return out, err
}

// requireLiveSession fails if the session is revoked or expired; used by
// operations that act on the session row itself.
func requireLiveSession(ctx context.Context, tx pgx.Tx, sessionID, userID uuid.UUID) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT revoked_at IS NULL AND absolute_expires_at > now() FROM sessions
		WHERE id = $1 AND user_id = $2`, sessionID, userID).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !ok) {
		return errSession("SESSION_REVOKED")
	}
	return err
}
