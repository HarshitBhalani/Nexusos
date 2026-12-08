package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

// Team invitations, invitee side (doc 07). The team module creates them;
// identity accepts them because accepting signs the person in.

// InvitationPreview is what the invite page shows before accepting.
type InvitationPreview struct {
	Business      string    `json:"business"`
	InvitedBy     string    `json:"invited_by"`
	EmailHint     string    `json:"email_hint"` // masked; the full address is in the invitee's inbox
	Roles         []string  `json:"roles"`
	ExpiresAt     time.Time `json:"expires_at"`
	AccountExists bool      `json:"account_exists"` // sign in and join instead of creating an account
}

type pendingInvitation struct {
	id          uuid.UUID
	tenantID    uuid.UUID
	email       string
	roleIDs     []uuid.UUID
	allBranches bool
	branchIDs   []uuid.UUID
}

func errInvitationInvalid() error {
	return apperr.New(apperr.KindNotFound, "INVITATION_INVALID",
		"This invitation link is invalid, expired or already used. Ask for a new invitation.")
}

// MaskEmail keeps the first character of the local part and the domain.
func MaskEmail(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at < 1 {
		return "***"
	}
	return email[:1] + strings.Repeat("*", max(at-1, 1)) + email[at:]
}

// findInvitation resolves a token to a pending, unexpired invitation and
// scopes tx to its tenant (and userID, which may be uuid.Nil).
func findInvitation(ctx context.Context, tx pgx.Tx, token string, userID uuid.UUID, lock bool) (pendingInvitation, error) {
	if token == "" || len(token) > 100 {
		return pendingInvitation{}, errInvitationInvalid()
	}
	var inv pendingInvitation
	err := tx.QueryRow(ctx, `SELECT tenant_id, invitation_id FROM invitation_tokens WHERE token_hash = $1`,
		auth.HashOpaqueToken(token)).Scan(&inv.tenantID, &inv.id)
	if errors.Is(err, pgx.ErrNoRows) {
		return pendingInvitation{}, errInvitationInvalid()
	}
	if err != nil {
		return pendingInvitation{}, err
	}
	if err := database.SetScope(ctx, tx, inv.tenantID, userID); err != nil {
		return pendingInvitation{}, err
	}
	q := `SELECT i.email::text, i.role_ids, i.all_branches, i.branch_ids
		FROM invitations i JOIN tenants t ON t.id = i.tenant_id
		WHERE i.id = $1 AND i.status = 'pending' AND i.expires_at > now() AND t.status IN ('onboarding', 'active')`
	if lock {
		q += ` FOR UPDATE OF i`
	}
	err = tx.QueryRow(ctx, q, inv.id).Scan(&inv.email, &inv.roleIDs, &inv.allBranches, &inv.branchIDs)
	if errors.Is(err, pgx.ErrNoRows) {
		return pendingInvitation{}, errInvitationInvalid()
	}
	return inv, err
}

// PreviewInvitation describes a valid invitation.
func (s *Service) PreviewInvitation(ctx context.Context, token string) (InvitationPreview, error) {
	if err := s.allow(ctx, s.policy.InvitationPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return InvitationPreview{}, err
	}
	var out InvitationPreview
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		inv, err := findInvitation(ctx, tx, token, uuid.Nil, false)
		if err != nil {
			return err
		}
		out.EmailHint = MaskEmail(inv.email)
		return tx.QueryRow(ctx, `
			SELECT t.name, u.name, i.expires_at,
			       COALESCE((SELECT array_agg(r.name ORDER BY r.is_owner DESC, r.name) FROM roles r WHERE r.id = ANY(i.role_ids)), '{}'),
			       EXISTS (SELECT 1 FROM users WHERE email = i.email)
			FROM invitations i JOIN tenants t ON t.id = i.tenant_id JOIN users u ON u.id = i.invited_by
			WHERE i.id = $1`, inv.id).Scan(&out.Business, &out.InvitedBy, &out.ExpiresAt, &out.Roles, &out.AccountExists)
	})
	return out, err
}

type AcceptInvitationInput struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// AcceptInvitation creates an account for the invited email, joins the
// business and signs in. The emailed link proves the address, so the
// account starts verified.
func (s *Service) AcceptInvitation(ctx context.Context, token string, in AcceptInvitationInput) (Issued, error) {
	if err := s.allow(ctx, s.policy.InvitationPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return Issued{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	f := httpx.FieldErrors{}
	if n := runeLen(in.Name); n < 1 || n > 120 {
		f.Add("name", "Enter your name (up to 120 characters).")
	}
	if err := f.Err(); err != nil {
		return Issued{}, err
	}
	var out Issued
	var membershipID uuid.UUID
	var tenantID uuid.UUID
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		inv, err := findInvitation(ctx, tx, token, uuid.Nil, true)
		if err != nil {
			return err
		}
		if err := auth.CheckPasswordStrength(in.Password, in.Name, inv.email); err != nil {
			var weak auth.ErrWeakPassword
			if errors.As(err, &weak) {
				f.Add("password", weak.Reason)
				return f.Err()
			}
			return err
		}
		hash, err := auth.HashPassword(in.Password)
		if err != nil {
			return err
		}
		userID := uuid.Must(uuid.NewV7())
		_, err = tx.Exec(ctx, `INSERT INTO users (id, email, name, password_hash, email_verified_at)
			VALUES ($1, $2, $3, $4, now())`, userID, inv.email, in.Name, hash)
		if database.IsUniqueViolation(err, "") {
			return apperr.Conflict("ACCOUNT_EXISTS", "You already have a NexusOS account. Sign in to accept the invitation.")
		}
		if err != nil {
			return fmt.Errorf("insert user: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_preferences (user_id) VALUES ($1)`, userID); err != nil {
			return err
		}
		if err := database.SetScope(ctx, tx, inv.tenantID, userID); err != nil {
			return err
		}
		if membershipID, err = joinFromInvitation(ctx, tx, inv, userID); err != nil {
			return err
		}
		tenantID = inv.tenantID
		out, err = s.signIn(ctx, tx, userID, inv.tenantID)
		return err
	})
	if err != nil {
		return Issued{}, err
	}
	s.invalidateAccess(ctx, tenantID, membershipID)
	return out, nil
}

// JoinInvitation adds a signed-in user to the inviting business and switches
// the session to it. The invitation must be for the user's own email.
func (s *Service) JoinInvitation(ctx context.Context, userID, sessionID uuid.UUID, token string) (AuthSession, error) {
	if err := s.allow(ctx, s.policy.InvitationPerIP, ipKey(audit.ClientFrom(ctx).IP)); err != nil {
		return AuthSession{}, err
	}
	var tenantID, membershipID uuid.UUID
	err := s.tx.WithTx(ctx, func(tx pgx.Tx) error {
		inv, err := findInvitation(ctx, tx, token, userID, true)
		if err != nil {
			return err
		}
		var sameEmail bool
		if err := tx.QueryRow(ctx, `SELECT email = $2::citext FROM users WHERE id = $1`, userID, inv.email).Scan(&sameEmail); err != nil {
			return err
		}
		if !sameEmail {
			return apperr.New(apperr.KindAuthorization, "INVITATION_EMAIL_MISMATCH",
				"This invitation was sent to a different email address. Sign in with that account.").
				WithDetails(map[string]any{"email_hint": MaskEmail(inv.email)})
		}
		tenantID = inv.tenantID
		membershipID, err = joinFromInvitation(ctx, tx, inv, userID)
		return err
	})
	if err != nil {
		return AuthSession{}, err
	}
	s.invalidateAccess(ctx, tenantID, membershipID)
	return s.SwitchTenant(ctx, userID, sessionID, tenantID)
}

// joinFromInvitation creates (or reactivates a removed) membership with the
// invitation's access and marks the invitation accepted. tx is scoped to the
// tenant and the user.
func joinFromInvitation(ctx context.Context, tx pgx.Tx, inv pendingInvitation, userID uuid.UUID) (uuid.UUID, error) {
	var membershipID uuid.UUID
	var status string
	err := tx.QueryRow(ctx, `SELECT id, status FROM memberships WHERE tenant_id = $1 AND user_id = $2 FOR UPDATE`,
		inv.tenantID, userID).Scan(&membershipID, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		membershipID = uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (id, tenant_id, user_id, all_branches, last_active_at)
			VALUES ($1, $2, $3, $4, now())`, membershipID, inv.tenantID, userID, inv.allBranches); err != nil {
			return uuid.Nil, fmt.Errorf("insert membership: %w", err)
		}
	case err != nil:
		return uuid.Nil, err
	case status == "removed":
		if _, err := tx.Exec(ctx, `UPDATE memberships SET status = 'active', all_branches = $2, joined_at = now(),
			perms_version = perms_version + 1 WHERE id = $1`, membershipID, inv.allBranches); err != nil {
			return uuid.Nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM membership_roles WHERE membership_id = $1`, membershipID); err != nil {
			return uuid.Nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM membership_branches WHERE membership_id = $1`, membershipID); err != nil {
			return uuid.Nil, err
		}
	default:
		return uuid.Nil, apperr.Conflict("ALREADY_MEMBER", "You're already on this team.")
	}
	// Roles in a pending invitation can't be deleted; branches archived since
	// the invitation are skipped.
	if _, err := tx.Exec(ctx, `INSERT INTO membership_roles (tenant_id, membership_id, role_id)
		SELECT $1, $2, r.id FROM roles r WHERE r.id = ANY($3)`, inv.tenantID, membershipID, inv.roleIDs); err != nil {
		return uuid.Nil, err
	}
	if !inv.allBranches {
		if _, err := tx.Exec(ctx, `INSERT INTO membership_branches (tenant_id, membership_id, branch_id)
			SELECT $1, $2, b.id FROM branches b WHERE b.id = ANY($3) AND b.archived_at IS NULL`,
			inv.tenantID, membershipID, inv.branchIDs); err != nil {
			return uuid.Nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE invitations SET status = 'accepted', accepted_by = $2, accepted_at = now() WHERE id = $1`,
		inv.id, userID); err != nil {
		return uuid.Nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM invitation_tokens WHERE tenant_id = $1 AND invitation_id = $2`, inv.tenantID, inv.id); err != nil {
		return uuid.Nil, err
	}
	err = audit.Record(ctx, tx, audit.Entry{TenantID: inv.tenantID, ActorID: userID,
		Action: "team.invitation.accepted", EntityType: "invitation", EntityID: inv.id,
		After: map[string]any{"membership_id": membershipID, "role_ids": inv.roleIDs,
			"all_branches": inv.allBranches, "branch_ids": inv.branchIDs}})
	return membershipID, err
}

func (s *Service) invalidateAccess(ctx context.Context, tenantID, membershipID uuid.UUID) {
	if s.access == nil {
		return
	}
	if err := s.access.Invalidate(ctx, tenantID, membershipID); err != nil {
		s.log.WarnContext(ctx, "invalidate access cache", "membership_id", membershipID, "error", err)
	}
}
