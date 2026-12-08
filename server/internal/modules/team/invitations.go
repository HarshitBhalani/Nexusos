package team

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/platform/mailer"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/validate"
)

type Inviter struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type Invitation struct {
	ID          uuid.UUID   `json:"id"`
	Email       string      `json:"email"`
	Status      string      `json:"status"` // pending, accepted, revoked, expired
	Roles       []RoleRef   `json:"roles"`
	AllBranches bool        `json:"all_branches"`
	BranchIDs   []uuid.UUID `json:"branch_ids"`
	ExpiresAt   time.Time   `json:"expires_at"`
	InvitedBy   Inviter     `json:"invited_by"`
	SendCount   int         `json:"send_count"`
	LastSentAt  time.Time   `json:"last_sent_at"`
	AcceptedAt  *time.Time  `json:"accepted_at"`
	CreatedAt   time.Time   `json:"created_at"`
}

// invitationSelect computes 'expired' for pending invitations past their
// expiry. Roles deleted since are dropped (deletion is blocked while an
// invitation is pending, so only old invitations are affected).
const invitationSelect = `
	SELECT i.id, i.email::text,
	       CASE WHEN i.status = 'pending' AND i.expires_at <= now() THEN 'expired' ELSE i.status END,
	       COALESCE((SELECT json_agg(json_build_object('id', r.id, 'key', r.key, 'name', r.name)
	                                 ORDER BY r.is_owner DESC, r.name)
	                 FROM roles r WHERE r.id = ANY(i.role_ids)), '[]'::json),
	       i.all_branches, i.branch_ids, i.expires_at, u.id, u.name, i.send_count, i.last_sent_at,
	       i.accepted_at, i.created_at
	FROM invitations i JOIN users u ON u.id = i.invited_by`

func scanInvitation(row pgx.Row) (Invitation, error) {
	var v Invitation
	err := row.Scan(&v.ID, &v.Email, &v.Status, &v.Roles, &v.AllBranches, &v.BranchIDs, &v.ExpiresAt,
		&v.InvitedBy.ID, &v.InvitedBy.Name, &v.SendCount, &v.LastSentAt, &v.AcceptedAt, &v.CreatedAt)
	return v, err
}

var invitationStatuses = []string{"pending", "accepted", "revoked", "expired"}

// Invitations lists the most recent invitations, newest first.
func (s *Service) Invitations(ctx context.Context, status string) ([]Invitation, error) {
	if status != "" && !slices.Contains(invitationStatuses, status) {
		fe := httpx.FieldErrors{}
		fe.Add("status", "Use pending, accepted, revoked or expired.")
		return nil, fe.Err()
	}
	out := []Invitation{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT * FROM (`+invitationSelect+`) v (id, email, status, roles, all_branches,
			branch_ids, expires_at, inviter_id, inviter_name, send_count, last_sent_at, accepted_at, created_at)
			WHERE $1 = '' OR status = $1 ORDER BY created_at DESC LIMIT 200`, status)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Invitation, error) { return scanInvitation(row) })
		return err
	})
	return out, err
}

func loadInvitation(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Invitation, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM invitations WHERE id = $1 FOR UPDATE`, id); err != nil {
			return Invitation{}, err
		}
	}
	v, err := scanInvitation(tx.QueryRow(ctx, invitationSelect+` WHERE i.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Invitation{}, apperr.NotFound("Invitation not found.")
	}
	return v, err
}

type InviteInput struct {
	Email string `json:"email"`
	AccessInput
}

// invitationEmail is sent after the transaction commits.
type invitationEmail struct {
	to, token, inviter, business string
}

// Invite creates a pending invitation and emails a single-use link.
func (s *Service) Invite(ctx context.Context, in InviteInput) (Invitation, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Invitation{}, err
	}
	email, ok := validate.Email(in.Email)
	if !ok {
		fe := httpx.FieldErrors{}
		fe.Add("email", "Enter a valid email address.")
		return Invitation{}, fe.Err()
	}
	var out Invitation
	var mail invitationEmail
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		g, err := validateGrant(ctx, tx, a, in.AccessInput)
		if err != nil {
			return err
		}
		var member string
		err = tx.QueryRow(ctx, `SELECT m.status FROM memberships m JOIN users u ON u.id = m.user_id
			WHERE m.tenant_id = app_current_tenant() AND u.email = $1`, email).Scan(&member)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if member == "active" || member == "suspended" {
			return apperr.Conflict("ALREADY_MEMBER", "This person is already on your team.").
				WithDetails(map[string]any{"status": member})
		}
		if _, err := tx.Exec(ctx, `UPDATE invitations SET status = 'expired'
			WHERE email = $1 AND status = 'pending' AND expires_at <= now()`, email); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		_, err = tx.Exec(ctx, `INSERT INTO invitations (id, tenant_id, email, role_ids, all_branches, branch_ids, expires_at, invited_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			id, a.tenantID, email, g.roleIDs(), g.allBranches, g.branchIDs, time.Now().Add(s.policy.InvitationTTL), a.userID)
		if database.IsUniqueViolation(err, "invitations_pending_uq") {
			return apperr.Conflict("INVITATION_EXISTS", "This person already has a pending invitation. Resend it instead.")
		}
		if err != nil {
			return fmt.Errorf("insert invitation: %w", err)
		}
		if mail, err = s.issueToken(ctx, tx, a, id, email); err != nil {
			return err
		}
		if out, err = loadInvitation(ctx, tx, id, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.invitation.created", EntityType: "invitation", EntityID: id,
			After: map[string]any{"email": email, "role_ids": g.roleIDs(), "all_branches": g.allBranches,
				"branch_ids": g.branchIDs}})
	})
	if err != nil {
		return Invitation{}, err
	}
	s.sendInvitation(ctx, mail)
	return out, nil
}

// issueToken replaces the invitation's token and returns the email to send.
func (s *Service) issueToken(ctx context.Context, tx pgx.Tx, a actor, id uuid.UUID, email string) (invitationEmail, error) {
	raw, hash, err := auth.NewOpaqueToken()
	if err != nil {
		return invitationEmail{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM invitation_tokens WHERE tenant_id = $1 AND invitation_id = $2`, a.tenantID, id); err != nil {
		return invitationEmail{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO invitation_tokens (token_hash, tenant_id, invitation_id) VALUES ($1, $2, $3)`,
		hash, a.tenantID, id); err != nil {
		return invitationEmail{}, fmt.Errorf("insert invitation token: %w", err)
	}
	m := invitationEmail{to: email, token: raw}
	err = tx.QueryRow(ctx, `SELECT (SELECT name FROM users WHERE id = $1), (SELECT name FROM tenants WHERE id = $2)`,
		a.userID, a.tenantID).Scan(&m.inviter, &m.business)
	return m, err
}

func (s *Service) sendInvitation(ctx context.Context, m invitationEmail) {
	days := int(math.Ceil(s.policy.InvitationTTL.Hours() / 24))
	err := s.jobs.EnqueueEmail(ctx, jobs.Email{To: m.to, Template: mailer.TplTeamInvitation, Data: map[string]string{
		"inviter": m.inviter, "business": m.business, "link": s.baseURL + "/invite/" + m.token,
		"days": strconv.Itoa(days),
	}})
	if err != nil {
		// The invitation exists; the inviter can resend it.
		s.log.ErrorContext(ctx, "enqueue invitation email", "error", err)
	}
}

// checkInvitationManageable stops someone from resending or revoking an
// invitation that grants more than they hold.
func checkInvitationManageable(ctx context.Context, tx pgx.Tx, a actor, v Invitation) error {
	ids := make([]uuid.UUID, len(v.Roles))
	for i, r := range v.Roles {
		ids[i] = r.ID
	}
	roles, err := loadRoles(ctx, tx, ids, "role_ids")
	if err != nil {
		return err
	}
	if hasOwnerRole(roles) && !a.perms.IsOwner() {
		return errOwnerOnly()
	}
	if m := a.missing(unionPerms(roles)); len(m) > 0 {
		return errEscalation(m)
	}
	if !a.coversBranches(v.AllBranches, v.BranchIDs) {
		return errBranchScope()
	}
	return nil
}

func errNotPending(status string) error {
	return apperr.Conflict("INVITATION_NOT_PENDING", "This invitation is "+status+".").
		WithDetails(map[string]any{"status": status})
}

// Resend emails a fresh link (the old one stops working) and restarts the
// expiry. Limited by a cooldown and a total number of sends.
func (s *Service) Resend(ctx context.Context, id uuid.UUID) (Invitation, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Invitation{}, err
	}
	var out Invitation
	var mail invitationEmail
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		v, err := loadInvitation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		// An expired pending invitation can be renewed by resending.
		if v.Status != "pending" && v.Status != "expired" {
			return errNotPending(v.Status)
		}
		var stored string
		if err := tx.QueryRow(ctx, `SELECT status FROM invitations WHERE id = $1`, id).Scan(&stored); err != nil {
			return err
		}
		if stored != "pending" {
			return errNotPending(stored) // replaced by a newer invitation
		}
		if err := checkInvitationManageable(ctx, tx, a, v); err != nil {
			return err
		}
		if wait := time.Until(v.LastSentAt.Add(s.policy.ResendCooldown)); wait > 0 {
			return apperr.New(apperr.KindRateLimit, "RESEND_COOLDOWN", "Please wait before sending again.").
				WithDetails(map[string]any{"retry_after_seconds": int(math.Ceil(wait.Seconds()))})
		}
		if v.SendCount >= s.policy.MaxSends {
			return apperr.New(apperr.KindRateLimit, "INVITATION_SEND_LIMIT",
				"This invitation was sent too many times. Revoke it and invite again.")
		}
		if _, err := tx.Exec(ctx, `UPDATE invitations SET send_count = send_count + 1, last_sent_at = now(),
			expires_at = $2 WHERE id = $1`, id, time.Now().Add(s.policy.InvitationTTL)); err != nil {
			return err
		}
		if mail, err = s.issueToken(ctx, tx, a, id, v.Email); err != nil {
			return err
		}
		if out, err = loadInvitation(ctx, tx, id, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.invitation.resent", EntityType: "invitation", EntityID: id,
			After: map[string]any{"send_count": out.SendCount}})
	})
	if err != nil {
		return Invitation{}, err
	}
	s.sendInvitation(ctx, mail)
	return out, nil
}

// Revoke cancels a pending invitation; its link stops working.
func (s *Service) Revoke(ctx context.Context, id uuid.UUID) (Invitation, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Invitation{}, err
	}
	var out Invitation
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		v, err := loadInvitation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if v.Status != "pending" && v.Status != "expired" {
			return errNotPending(v.Status)
		}
		if err := checkInvitationManageable(ctx, tx, a, v); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE invitations SET status = 'revoked', revoked_by = $2, revoked_at = now()
			WHERE id = $1 AND status = 'pending'`, id, a.userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM invitation_tokens WHERE tenant_id = $1 AND invitation_id = $2`, a.tenantID, id); err != nil {
			return err
		}
		if out, err = loadInvitation(ctx, tx, id, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.invitation.revoked", EntityType: "invitation", EntityID: id,
			Before: map[string]any{"email": v.Email, "status": v.Status}})
	})
	return out, err
}
