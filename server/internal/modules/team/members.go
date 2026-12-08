package team

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

type MemberUser struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

type Member struct {
	MembershipID   uuid.UUID   `json:"membership_id"`
	User           MemberUser  `json:"user"`
	Status         string      `json:"status"` // active, suspended, removed
	IsOwner        bool        `json:"is_owner"`
	IsAccountOwner bool        `json:"is_account_owner"` // tenants.owner_user_id; can't be changed here
	IsYou          bool        `json:"is_you"`
	Roles          []RoleRef   `json:"roles"`
	AllBranches    bool        `json:"all_branches"`
	BranchIDs      []uuid.UUID `json:"branch_ids"`
	JoinedAt       time.Time   `json:"joined_at"`
	LastActiveAt   *time.Time  `json:"last_active_at"`
	Version        int         `json:"version"` // perms_version
}

// memberSelect reads members of the current tenant only: the memberships
// policy also exposes the caller's own rows in other tenants.
const memberSelect = `
	SELECT m.id, u.id, u.name, u.email::text, m.status,
	       EXISTS (SELECT 1 FROM membership_roles mr JOIN roles r ON r.tenant_id = mr.tenant_id AND r.id = mr.role_id
	               WHERE mr.membership_id = m.id AND r.is_owner),
	       t.owner_user_id = u.id,
	       COALESCE((SELECT json_agg(json_build_object('id', r.id, 'key', r.key, 'name', r.name)
	                                 ORDER BY r.is_owner DESC, r.name)
	                 FROM membership_roles mr JOIN roles r ON r.tenant_id = mr.tenant_id AND r.id = mr.role_id
	                 WHERE mr.membership_id = m.id), '[]'::json),
	       m.all_branches,
	       COALESCE((SELECT array_agg(mb.branch_id ORDER BY mb.branch_id) FROM membership_branches mb
	                 WHERE mb.membership_id = m.id), '{}'),
	       m.joined_at, m.last_active_at, m.perms_version
	FROM memberships m
	JOIN users u ON u.id = m.user_id
	JOIN tenants t ON t.id = m.tenant_id
	WHERE m.tenant_id = app_current_tenant()`

func scanMember(row pgx.Row, me uuid.UUID) (Member, error) {
	var m Member
	err := row.Scan(&m.MembershipID, &m.User.ID, &m.User.Name, &m.User.Email, &m.Status, &m.IsOwner,
		&m.IsAccountOwner, &m.Roles, &m.AllBranches, &m.BranchIDs, &m.JoinedAt, &m.LastActiveAt, &m.Version)
	m.IsYou = m.User.ID == me
	if m.IsOwner {
		m.AllBranches = true
	}
	return m, err
}

var memberStatuses = []string{"active", "suspended", "removed"}

// Members lists the team. status "" means active and suspended members.
func (s *Service) Members(ctx context.Context, status string) ([]Member, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if status != "" && !slices.Contains(memberStatuses, status) {
		fe := httpx.FieldErrors{}
		fe.Add("status", "Use active, suspended or removed.")
		return nil, fe.Err()
	}
	out := []Member{}
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, memberSelect+`
			AND (($1 = '' AND m.status <> 'removed') OR m.status = $1)
			ORDER BY m.status, lower(u.name), u.id`, status)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Member, error) { return scanMember(row, a.userID) })
		return err
	})
	return out, err
}

// Member returns one member of the current tenant.
func (s *Service) Member(ctx context.Context, id uuid.UUID) (Member, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Member{}, err
	}
	var m Member
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		m, err = loadMember(ctx, tx, id, a.userID, false)
		return err
	})
	return m, err
}

func errMemberNotFound() error { return apperr.NotFound("Member not found.") }

func loadMember(ctx context.Context, tx pgx.Tx, id, me uuid.UUID, lock bool) (Member, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM memberships WHERE id = $1 AND tenant_id = app_current_tenant() FOR UPDATE`, id); err != nil {
			return Member{}, err
		}
	}
	m, err := scanMember(tx.QueryRow(ctx, memberSelect+` AND m.id = $1`, id), me)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, errMemberNotFound()
	}
	return m, err
}

// memberPerms returns the effective permission keys of a member.
func memberPerms(ctx context.Context, tx pgx.Tx, m Member) ([]string, error) {
	if m.IsOwner {
		return allKeys(), nil
	}
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT rp.permission_key FROM membership_roles mr
		JOIN role_permissions rp ON rp.tenant_id = mr.tenant_id AND rp.role_id = mr.role_id
		WHERE mr.membership_id = $1 ORDER BY 1`, m.MembershipID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// checkManageable enforces that the actor may manage target at all.
func checkManageable(ctx context.Context, tx pgx.Tx, a actor, target Member) error {
	if target.IsYou {
		return apperr.Conflict("CANNOT_CHANGE_OWN_ACCESS", "You can't change your own access. Ask another admin.")
	}
	if target.IsAccountOwner {
		return apperr.Conflict("ACCOUNT_OWNER", "This person owns the business account, so their access can't be changed.")
	}
	if target.IsOwner && !a.perms.IsOwner() {
		return errOwnerOnly()
	}
	perms, err := memberPerms(ctx, tx, target)
	if err != nil {
		return err
	}
	if m := a.missing(perms); len(m) > 0 {
		return apperr.New(apperr.KindAuthorization, "MEMBER_OUTRANKS_YOU",
			"This person has access you don't have, so you can't manage them.").WithDetails(map[string]any{"missing": m})
	}
	if !a.coversBranches(target.AllBranches, target.BranchIDs) {
		return errBranchScope()
	}
	return nil
}

// ensureOtherOwner fails when target is the only active owner.
func ensureOtherOwner(ctx context.Context, tx pgx.Tx, target Member) error {
	if !target.IsOwner || target.Status != "active" {
		return nil
	}
	var others int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM memberships m
		WHERE m.tenant_id = app_current_tenant() AND m.status = 'active' AND m.id <> $1
		  AND EXISTS (SELECT 1 FROM membership_roles mr JOIN roles r ON r.tenant_id = mr.tenant_id AND r.id = mr.role_id
		              WHERE mr.membership_id = m.id AND r.is_owner)`, target.MembershipID).Scan(&others)
	if err != nil {
		return err
	}
	if others == 0 {
		return apperr.Conflict("LAST_OWNER", "The business needs at least one active owner.")
	}
	return nil
}

type MemberAccessInput struct {
	AccessInput
	Version int `json:"version"`
}

func accessSnapshot(m Member) map[string]any {
	ids := make([]uuid.UUID, len(m.Roles))
	for i, r := range m.Roles {
		ids[i] = r.ID
	}
	return map[string]any{"role_ids": ids, "all_branches": m.AllBranches, "branch_ids": m.BranchIDs}
}

// UpdateMemberAccess replaces a member's roles and branches.
func (s *Service) UpdateMemberAccess(ctx context.Context, id uuid.UUID, in MemberAccessInput) (Member, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Member{}, err
	}
	var out Member
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		target, err := loadMember(ctx, tx, id, a.userID, true)
		if err != nil {
			return err
		}
		if target.Status == "removed" {
			return apperr.Conflict("MEMBER_REMOVED", "This person was removed from the team. Invite them again instead.")
		}
		if err := checkManageable(ctx, tx, a, target); err != nil {
			return err
		}
		if in.Version != target.Version {
			return errVersionConflict()
		}
		g, err := validateGrant(ctx, tx, a, in.AccessInput)
		if err != nil {
			return err
		}
		if !hasOwnerRole(g.roles) {
			if err := ensureOtherOwner(ctx, tx, target); err != nil {
				return err
			}
		}
		if err := writeAccess(ctx, tx, a.tenantID, id, g); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE memberships SET all_branches = $2, perms_version = perms_version + 1 WHERE id = $1`,
			id, g.allBranches); err != nil {
			return err
		}
		if out, err = loadMember(ctx, tx, id, a.userID, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.member.access_changed", EntityType: "membership", EntityID: id,
			Before: accessSnapshot(target), After: accessSnapshot(out)})
	})
	if err != nil {
		return Member{}, err
	}
	s.invalidate(ctx, a.tenantID, id)
	return out, nil
}

type statusChange struct {
	from   []string
	to     string
	action string
}

var (
	suspendMember  = statusChange{from: []string{"active"}, to: "suspended", action: "team.member.suspended"}
	activateMember = statusChange{from: []string{"suspended"}, to: "active", action: "team.member.activated"}
	removeMember   = statusChange{from: []string{"active", "suspended"}, to: "removed", action: "team.member.removed"}
)

func (s *Service) Suspend(ctx context.Context, id uuid.UUID) (Member, error) {
	return s.changeStatus(ctx, id, suspendMember)
}

func (s *Service) Activate(ctx context.Context, id uuid.UUID) (Member, error) {
	return s.changeStatus(ctx, id, activateMember)
}

func (s *Service) Remove(ctx context.Context, id uuid.UUID) error {
	_, err := s.changeStatus(ctx, id, removeMember)
	return err
}

func (s *Service) changeStatus(ctx context.Context, id uuid.UUID, c statusChange) (Member, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Member{}, err
	}
	var out Member
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		target, err := loadMember(ctx, tx, id, a.userID, true)
		if err != nil {
			return err
		}
		if err := checkManageable(ctx, tx, a, target); err != nil {
			return err
		}
		if !slices.Contains(c.from, target.Status) {
			return apperr.Conflict("INVALID_STATUS", "This member is "+target.Status+".").
				WithDetails(map[string]any{"status": target.Status})
		}
		if c.to != "active" {
			if err := ensureOtherOwner(ctx, tx, target); err != nil {
				return err
			}
		}
		if c.to == "removed" {
			// Access is dropped; re-inviting grants fresh access.
			if err := writeAccessNone(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE memberships SET status = $2, perms_version = perms_version + 1 WHERE id = $1`,
			id, c.to); err != nil {
			return err
		}
		if out, err = loadMember(ctx, tx, id, a.userID, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: c.action, EntityType: "membership", EntityID: id,
			Before: map[string]any{"status": target.Status, "access": accessSnapshot(target)},
			After:  map[string]any{"status": c.to}})
	})
	if err != nil {
		return Member{}, err
	}
	s.invalidate(ctx, a.tenantID, id)
	return out, nil
}

func writeAccessNone(ctx context.Context, tx pgx.Tx, membershipID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM membership_roles WHERE membership_id = $1`, membershipID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM membership_branches WHERE membership_id = $1`, membershipID)
	return err
}
