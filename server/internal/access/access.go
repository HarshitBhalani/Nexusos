// Package access resolves who is calling (Principal, from the access token)
// and what they may do in the active tenant (Access, from the database,
// cached briefly in Redis).
package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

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
	TenantID     uuid.UUID
	TenantStatus string
	MembershipID uuid.UUID
	Status       string // membership status
	PermsVersion int
	Perms        permissions.Set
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
