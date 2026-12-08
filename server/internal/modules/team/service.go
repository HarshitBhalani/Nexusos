// Package team manages a tenant's people: members' access, invitations and
// custom roles (doc 07).
//
// Every change follows the same rules:
//   - no privilege escalation: you can only grant permissions you hold, and
//     only within your own branches;
//   - you can only manage someone whose access is within yours (owners are
//     managed only by owners);
//   - you cannot change your own access, and the business always keeps an
//     active owner;
//   - any change to a membership bumps perms_version (outstanding access
//     tokens become TOKEN_STALE) and drops the cached access.
package team

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// Policy holds invitation limits. Tests shorten the cooldown.
type Policy struct {
	InvitationTTL  time.Duration
	ResendCooldown time.Duration
	MaxSends       int // per invitation, including the first email
}

func DefaultPolicy() Policy {
	return Policy{InvitationTTL: 7 * 24 * time.Hour, ResendCooldown: 60 * time.Second, MaxSends: 5}
}

// Invalidator drops cached access; satisfied by *access.Loader.
type Invalidator interface {
	Invalidate(ctx context.Context, tenantID, membershipID uuid.UUID) error
}

type Service struct {
	tx      *database.TxManager
	access  Invalidator
	jobs    jobs.Enqueuer
	log     *slog.Logger
	baseURL string // web app origin for invitation links
	policy  Policy
}

type Deps struct {
	Tx         *database.TxManager
	Access     Invalidator
	Jobs       jobs.Enqueuer
	Log        *slog.Logger
	AppBaseURL string
	Policy     Policy
}

func NewService(d Deps) *Service {
	return &Service{tx: d.Tx, access: d.Access, jobs: d.Jobs, log: d.Log, baseURL: d.AppBaseURL, policy: d.Policy}
}

// RoleRef names a role on a member or invitation.
type RoleRef struct {
	ID   uuid.UUID `json:"id"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
}

// ───────────────────────────── Actor ─────────────────────────────

// actor is the caller: who they are and what they may grant.
type actor struct {
	tenantID     uuid.UUID
	userID       uuid.UUID
	membershipID uuid.UUID
	perms        permissions.Set
}

func actorFrom(ctx context.Context) (actor, error) {
	a, okA := access.From(ctx)
	t, okT := tenancy.From(ctx)
	if !okA || !okT {
		return actor{}, apperr.Internal(errors.New("team: missing access context"))
	}
	return actor{tenantID: t.TenantID, userID: t.UserID, membershipID: a.MembershipID, perms: a.Perms}, nil
}

// missing returns the keys the actor does not hold.
func (a actor) missing(keys []string) []string {
	var out []string
	for _, k := range keys {
		if !a.perms.Has(k) {
			out = append(out, k)
		}
	}
	return out
}

// coversBranches reports whether access limited to (all, ids) is within the
// actor's own branches.
func (a actor) coversBranches(all bool, ids []uuid.UUID) bool {
	if a.perms.AllBranches() {
		return true
	}
	if all {
		return false
	}
	for _, id := range ids {
		if !a.perms.CanAccessBranch(id.String()) {
			return false
		}
	}
	return true
}

func errEscalation(missing []string) error {
	return apperr.New(apperr.KindAuthorization, "PERMISSION_ESCALATION",
		"You can't give access you don't have yourself.").WithDetails(map[string]any{"missing": missing})
}

func errBranchScope() error {
	return apperr.New(apperr.KindAuthorization, "BRANCH_SCOPE",
		"You can only give access to branches you have access to.")
}

func errOwnerOnly() error {
	return apperr.New(apperr.KindAuthorization, "OWNER_ONLY", "Only an owner can do this.")
}

func errVersionConflict() error {
	return apperr.Conflict("VERSION_CONFLICT", "This record was changed by someone else. Reload and try again.")
}

// ───────────────────────────── Roles & branches ─────────────────────────────

type roleInfo struct {
	RoleRef
	IsOwner bool
	Perms   []string // every catalogue key for the owner role
}

func allKeys() []string {
	all := permissions.All()
	out := make([]string, len(all))
	for i, p := range all {
		out[i] = p.Key
	}
	return out
}

// loadRoles returns the roles with ids. Unknown ids are reported as a field
// error on field.
func loadRoles(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, field string) ([]roleInfo, error) {
	rows, err := tx.Query(ctx, `
		SELECT r.id, r.key, r.name, r.is_owner,
		       COALESCE(array_agg(rp.permission_key) FILTER (WHERE rp.permission_key IS NOT NULL), '{}')
		FROM roles r LEFT JOIN role_permissions rp ON rp.tenant_id = r.tenant_id AND rp.role_id = r.id
		WHERE r.id = ANY($1)
		GROUP BY r.id ORDER BY r.is_owner DESC, r.name`, ids)
	if err != nil {
		return nil, err
	}
	roles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (roleInfo, error) {
		var r roleInfo
		err := row.Scan(&r.ID, &r.Key, &r.Name, &r.IsOwner, &r.Perms)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	if len(roles) != len(ids) {
		fe := httpx.FieldErrors{}
		fe.Add(field, "One or more roles no longer exist.")
		return nil, fe.Err()
	}
	for i := range roles {
		if roles[i].IsOwner {
			roles[i].Perms = allKeys()
		}
	}
	return roles, nil
}

func unionPerms(roles []roleInfo) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range roles {
		for _, k := range r.Perms {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	slices.Sort(out)
	return out
}

func hasOwnerRole(roles []roleInfo) bool {
	return slices.ContainsFunc(roles, func(r roleInfo) bool { return r.IsOwner })
}

func dedupe(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// AccessInput is the access given to a member or invitee.
type AccessInput struct {
	RoleIDs     []uuid.UUID `json:"role_ids"`
	AllBranches bool        `json:"all_branches"`
	BranchIDs   []uuid.UUID `json:"branch_ids"`
}

// grant is validated access.
type grant struct {
	roles       []roleInfo
	allBranches bool
	branchIDs   []uuid.UUID
}

func (g grant) roleIDs() []uuid.UUID {
	out := make([]uuid.UUID, len(g.roles))
	for i, r := range g.roles {
		out[i] = r.ID
	}
	return out
}

func (g grant) refs() []RoleRef {
	out := make([]RoleRef, len(g.roles))
	for i, r := range g.roles {
		out[i] = r.RoleRef
	}
	return out
}

// validateGrant checks the requested access exists and is within the
// actor's own access. The owner role always covers all branches.
func validateGrant(ctx context.Context, tx pgx.Tx, a actor, in AccessInput) (grant, error) {
	fe := httpx.FieldErrors{}
	roleIDs := dedupe(in.RoleIDs)
	branchIDs := dedupe(in.BranchIDs)
	switch {
	case len(roleIDs) == 0:
		fe.Add("role_ids", "Choose at least one role.")
	case len(roleIDs) > 20:
		fe.Add("role_ids", "Choose at most 20 roles.")
	}
	if len(branchIDs) > 500 {
		fe.Add("branch_ids", "Choose at most 500 branches.")
	}
	if err := fe.Err(); err != nil {
		return grant{}, err
	}
	roles, err := loadRoles(ctx, tx, roleIDs, "role_ids")
	if err != nil {
		return grant{}, err
	}
	g := grant{roles: roles, allBranches: in.AllBranches, branchIDs: branchIDs}
	if hasOwnerRole(roles) {
		if !a.perms.IsOwner() {
			return grant{}, errOwnerOnly()
		}
		g.allBranches = true
	}
	if g.allBranches {
		g.branchIDs = []uuid.UUID{}
	} else {
		if len(branchIDs) == 0 {
			fe.Add("branch_ids", "Choose at least one branch, or give access to all branches.")
			return grant{}, fe.Err()
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM branches WHERE id = ANY($1) AND archived_at IS NULL`,
			branchIDs).Scan(&n); err != nil {
			return grant{}, err
		}
		if n != len(branchIDs) {
			fe.Add("branch_ids", "One or more branches don't exist or are archived.")
			return grant{}, fe.Err()
		}
	}
	if m := a.missing(unionPerms(roles)); len(m) > 0 {
		return grant{}, errEscalation(m)
	}
	if !a.coversBranches(g.allBranches, g.branchIDs) {
		return grant{}, errBranchScope()
	}
	return g, nil
}

// writeAccess replaces a membership's roles and branches.
func writeAccess(ctx context.Context, tx pgx.Tx, tenantID, membershipID uuid.UUID, g grant) error {
	if _, err := tx.Exec(ctx, `DELETE FROM membership_roles WHERE membership_id = $1`, membershipID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM membership_branches WHERE membership_id = $1`, membershipID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO membership_roles (tenant_id, membership_id, role_id)
		SELECT $1, $2, unnest($3::uuid[])`, tenantID, membershipID, g.roleIDs()); err != nil {
		return fmt.Errorf("insert membership roles: %w", err)
	}
	if !g.allBranches {
		if _, err := tx.Exec(ctx, `INSERT INTO membership_branches (tenant_id, membership_id, branch_id)
			SELECT $1, $2, unnest($3::uuid[])`, tenantID, membershipID, g.branchIDs); err != nil {
			return fmt.Errorf("insert membership branches: %w", err)
		}
	}
	return nil
}

// invalidate drops cached access after commit. Best effort: the cache
// expires on its own, and perms_version already makes old tokens stale.
func (s *Service) invalidate(ctx context.Context, tenantID uuid.UUID, membershipIDs ...uuid.UUID) {
	for _, id := range membershipIDs {
		if err := s.access.Invalidate(ctx, tenantID, id); err != nil {
			s.log.WarnContext(ctx, "invalidate access cache", "membership_id", id, "error", err)
		}
	}
}
