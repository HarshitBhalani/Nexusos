// Package access resolves who is calling (Principal, from the access token)
// and what they may do in the active tenant (Access, from the database,
// cached briefly in Redis).
package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
)

// Principal is the verified identity behind a request.
type Principal struct {
	UserID       uuid.UUID
	SessionID    uuid.UUID
	TenantID     uuid.UUID // uuid.Nil when the token has no active tenant
	MembershipID uuid.UUID
	PermsVersion int
}

// Access is the caller's effective access in the active tenant.
type Access struct {
	TenantID       uuid.UUID
	TenantStatus   string
	MembershipID   uuid.UUID
	Status         string // membership status
	PermsVersion   int
	Perms          permissions.Set
	IsSupport      bool
	SupportGrantID uuid.UUID
	SupportScope   string
}

type principalKey struct{}
type accessKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

func WithAccess(ctx context.Context, a Access) context.Context {
	return context.WithValue(ctx, accessKey{}, a)
}

func From(ctx context.Context) (Access, bool) {
	a, ok := ctx.Value(accessKey{}).(Access)
	return a, ok
}

// ErrNoMembership means the membership doesn't exist in that tenant.
var ErrNoMembership = errors.New("membership not found")

// Support access errors.
var (
	ErrSupportDenied       = errors.New("support access denied")
	ErrSupportReadOnly     = errors.New("support access is read-only")
	ErrSupportTenantClosed = errors.New("tenant is closed")
)

// Loader loads Access with a short Redis cache. Anything that changes a
// membership's roles, branches or status must bump perms_version and call
// Invalidate.
type Loader struct {
	tx  *database.TxManager
	rdb *redis.Client
	ttl time.Duration
}

func NewLoader(tx *database.TxManager, rdb *redis.Client) *Loader {
	return &Loader{tx: tx, rdb: rdb, ttl: 60 * time.Second}
}

type cached struct {
	TenantStatus string   `json:"ts"`
	Status       string   `json:"st"`
	PermsVersion int      `json:"pv"`
	IsOwner      bool     `json:"own"`
	AllBranches  bool     `json:"all"`
	Keys         []string `json:"k"`
	BranchIDs    []string `json:"b"`
}

func cacheKey(tenantID, membershipID uuid.UUID) string {
	return "acc:" + tenantID.String() + ":" + membershipID.String()
}

// Load returns the access of membershipID (owned by userID) in tenantID.
func (l *Loader) Load(ctx context.Context, tenantID, userID, membershipID uuid.UUID) (Access, error) {
	key := cacheKey(tenantID, membershipID)
	var c cached
	if raw, err := l.rdb.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(raw, &c) == nil {
		return c.toAccess(tenantID, membershipID), nil
	}
	err := l.tx.WithScopeTx(ctx, tenantID, userID, func(tx pgx.Tx) error {
		var err error
		c, err = loadFromDB(ctx, tx, membershipID, userID)
		return err
	})
	if err != nil {
		return Access{}, err
	}
	if raw, err := json.Marshal(c); err == nil {
		l.rdb.Set(ctx, key, raw, l.ttl) // best effort
	}
	return c.toAccess(tenantID, membershipID), nil
}

// Invalidate drops the cached access of a membership.
func (l *Loader) Invalidate(ctx context.Context, tenantID, membershipID uuid.UUID) error {
	return l.rdb.Del(ctx, cacheKey(tenantID, membershipID)).Err()
}

// loadFromDB must run in a transaction scoped to the tenant.
func loadFromDB(ctx context.Context, tx pgx.Tx, membershipID, userID uuid.UUID) (cached, error) {
	var c cached
	err := tx.QueryRow(ctx, `
		SELECT t.status, m.status, m.perms_version, m.all_branches,
		       EXISTS (SELECT 1 FROM membership_roles mr JOIN roles r ON r.tenant_id = mr.tenant_id AND r.id = mr.role_id
		               WHERE mr.tenant_id = m.tenant_id AND mr.membership_id = m.id AND r.is_owner)
		FROM memberships m JOIN tenants t ON t.id = m.tenant_id
		WHERE m.id = $1 AND m.user_id = $2 AND m.tenant_id = app_current_tenant()`,
		membershipID, userID).Scan(&c.TenantStatus, &c.Status, &c.PermsVersion, &c.AllBranches, &c.IsOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNoMembership
	}
	if err != nil {
		return c, fmt.Errorf("load membership: %w", err)
	}
	if c.IsOwner {
		c.AllBranches = true
	} else {
		rows, err := tx.Query(ctx, `
			SELECT DISTINCT rp.permission_key FROM membership_roles mr
			JOIN role_permissions rp ON rp.tenant_id = mr.tenant_id AND rp.role_id = mr.role_id
			WHERE mr.membership_id = $1`, membershipID)
		if err != nil {
			return c, err
		}
		if c.Keys, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return c, err
		}
	}
	if !c.AllBranches {
		rows, err := tx.Query(ctx, `SELECT branch_id::text FROM membership_branches WHERE membership_id = $1`, membershipID)
		if err != nil {
			return c, err
		}
		if c.BranchIDs, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (c cached) toAccess(tenantID, membershipID uuid.UUID) Access {
	keys := c.Keys
	if c.IsOwner {
		keys = nil
		for _, p := range permissions.All() {
			keys = append(keys, p.Key)
		}
	}
	return Access{
		TenantID:     tenantID,
		TenantStatus: c.TenantStatus,
		MembershipID: membershipID,
		Status:       c.Status,
		PermsVersion: c.PermsVersion,
		Perms:        permissions.NewSet(keys, c.IsOwner, c.AllBranches, c.BranchIDs),
	}
}

// LoadSupportGrant validates a live time-boxed support grant for a platform
// admin, enforces read-only HTTP semantics when scope='read', and synchronously
// appends a platform_support audit row to the target tenant before data access.
func (l *Loader) LoadSupportGrant(ctx context.Context, grantID, userID uuid.UUID, method, path string) (Access, error) {
	var out Access
	err := l.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var (
			tenantID        uuid.UUID
			scope           string
			status          string
			expiresAt       *time.Time
			revokedAt       *time.Time
			isPlatformAdmin bool
			userStatus      string
			tenantStatus    string
		)
		err := tx.QueryRow(ctx, `
			SELECT g.tenant_id, g.scope, g.status, g.expires_at, g.revoked_at,
			       u.is_platform_admin, u.status, t.status
			FROM support_access_grants g
			JOIN users u ON u.id = $2
			JOIN tenants t ON t.id = g.tenant_id
			WHERE g.id = $1 AND g.platform_user_id = $2`,
			grantID, userID).Scan(&tenantID, &scope, &status, &expiresAt, &revokedAt, &isPlatformAdmin, &userStatus, &tenantStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSupportDenied
		}
		if err != nil {
			return fmt.Errorf("load support grant: %w", err)
		}
		if !isPlatformAdmin || userStatus != "active" {
			return ErrSupportDenied
		}
		if status != "approved" || revokedAt != nil || expiresAt == nil || !expiresAt.After(time.Now().UTC()) {
			return ErrSupportDenied
		}
		if tenantStatus == "closed" {
			return ErrSupportTenantClosed
		}
		if scope == "read" && method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
			return ErrSupportReadOnly
		}

		if err := database.SetScope(ctx, tx, tenantID, userID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   tenantID,
			ActorType:  "platform_support",
			ActorID:    userID,
			Action:     "support.request",
			EntityType: "support_access_grant",
			EntityID:   grantID,
			After: map[string]any{
				"method": method,
				"path":   path,
				"scope":  scope,
			},
		}); err != nil {
			return err
		}

		var permSet permissions.Set
		if scope == "write" {
			permSet = permissions.NewSet(supportWriteKeys(), false, true, nil)
		} else {
			var keys []string
			for _, p := range permissions.All() {
				if strings.HasSuffix(p.Key, ".view") {
					keys = append(keys, p.Key)
				}
			}
			permSet = permissions.NewSet(keys, false, true, nil)
		}
		out = Access{
			TenantID:       tenantID,
			TenantStatus:   tenantStatus,
			Status:         "active",
			Perms:          permSet,
			IsSupport:      true,
			SupportGrantID: grantID,
			SupportScope:   scope,
		}
		return nil
	})
	return out, err
}

// supportExcluded are never granted to platform support, even with a write
// grant: who works in the tenant and with what rights, the tenant's own
// settings, and reopening or closing statutory periods stay with the tenant.
var supportExcluded = map[string]bool{
	permissions.TenantSettingsManage: true,
	permissions.FinancePeriodReopen:  true,
	permissions.FinanceFYClose:       true,
}

// supportWriteKeys is the allow-list for a write-scope support grant (A13).
// It is not owner access: owner-only actions stay unavailable.
func supportWriteKeys() []string {
	var keys []string
	for _, p := range permissions.All() {
		if p.Module == "team" || supportExcluded[p.Key] {
			continue
		}
		keys = append(keys, p.Key)
	}
	return keys
}
