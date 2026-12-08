package team

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

// Role matches GET /roles (org module) plus usage counts.
type Role struct {
	ID          uuid.UUID `json:"id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"is_system"`
	IsOwner     bool      `json:"is_owner"`
	Permissions []string  `json:"permissions"`
	Version     int       `json:"version"`
}

type RoleInput struct {
	Name        *string  `json:"name"`
	Description *string  `json:"description"`
	Permissions []string `json:"permissions"` // nil on PATCH keeps the current set
	Version     int      `json:"version"`
}

func loadRole(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Role, error) {
	q := `SELECT r.id, r.key, r.name, r.description, r.is_system, r.is_owner, r.version,
		COALESCE((SELECT array_agg(rp.permission_key ORDER BY rp.permission_key) FROM role_permissions rp
		          WHERE rp.tenant_id = r.tenant_id AND rp.role_id = r.id), '{}')
		FROM roles r WHERE r.id = $1`
	if lock {
		q += ` FOR UPDATE OF r`
	}
	var r Role
	err := tx.QueryRow(ctx, q, id).Scan(&r.ID, &r.Key, &r.Name, &r.Description, &r.IsSystem, &r.IsOwner,
		&r.Version, &r.Permissions)
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, apperr.NotFound("Role not found.")
	}
	if r.IsOwner {
		r.Permissions = allKeys()
	}
	return r, err
}

// cleanRole validates name, description and permission keys. On create every
// field is required.
func cleanRole(in *RoleInput, create bool) error {
	fe := httpx.FieldErrors{}
	if in.Name != nil {
		n := strings.Join(strings.Fields(*in.Name), " ")
		in.Name = &n
		if l := utf8.RuneCountInString(n); l < 2 || l > 60 {
			fe.Add("name", "Use 2 to 60 characters.")
		}
	} else if create {
		fe.Add("name", "Enter a name.")
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		in.Description = &d
		if utf8.RuneCountInString(d) > 300 {
			fe.Add("description", "Use at most 300 characters.")
		}
	}
	if in.Permissions != nil || create {
		keys := []string{}
		for _, k := range in.Permissions {
			if _, ok := permissions.Lookup(k); !ok {
				fe.Add("permissions", "Unknown permission "+strconv.Quote(k)+".")
				continue
			}
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		if len(keys) == 0 {
			fe.Add("permissions", "Choose at least one permission.")
		}
		in.Permissions = keys
	}
	return fe.Err()
}

var nonKey = regexp.MustCompile(`[^a-z0-9]+`)

// roleKeyBase derives a key matching roles.key ('^[a-z][a-z0-9_]{1,39}$').
func roleKeyBase(name string) string {
	k := strings.Trim(nonKey.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if k == "" || k[0] < 'a' || k[0] > 'z' {
		k = "role_" + k
	}
	if len(k) > 32 {
		k = strings.TrimRight(k[:32], "_")
	}
	if len(k) < 2 {
		k = "role_" + k
	}
	return k
}

func checkNameFree(ctx context.Context, tx pgx.Tx, name string, except uuid.UUID) error {
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM roles WHERE lower(name) = lower($1) AND id <> $2)`,
		name, except).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return apperr.Conflict("ROLE_NAME_TAKEN", "Another role has this name.")
	}
	return nil
}

func setRolePermissions(ctx context.Context, tx pgx.Tx, tenantID, roleID uuid.UUID, keys []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM role_permissions WHERE role_id = $1`, roleID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO role_permissions (tenant_id, role_id, permission_key)
		SELECT $1, $2, unnest($3::text[])`, tenantID, roleID, keys)
	return err
}

// CreateRole creates a custom role with permissions the actor holds.
func (s *Service) CreateRole(ctx context.Context, in RoleInput) (Role, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Role{}, err
	}
	if err := cleanRole(&in, true); err != nil {
		return Role{}, err
	}
	if m := a.missing(in.Permissions); len(m) > 0 {
		return Role{}, errEscalation(m)
	}
	desc := ""
	if in.Description != nil {
		desc = *in.Description
	}
	var out Role
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkNameFree(ctx, tx, *in.Name, uuid.Nil); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		base := roleKeyBase(*in.Name)
		key := base
		for n := 2; ; n++ {
			// A savepoint keeps the transaction usable after a key collision.
			_, err := tx.Exec(ctx, `SAVEPOINT role_key`)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO roles (id, tenant_id, key, name, description) VALUES ($1, $2, $3, $4, $5)`,
				id, a.tenantID, key, *in.Name, desc)
			if err == nil {
				break
			}
			if !database.IsUniqueViolation(err, "") || n > 50 {
				return fmt.Errorf("insert role: %w", err)
			}
			if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT role_key`); err != nil {
				return err
			}
			key = base + "_" + strconv.Itoa(n)
		}
		if err := setRolePermissions(ctx, tx, a.tenantID, id, in.Permissions); err != nil {
			return err
		}
		if out, err = loadRole(ctx, tx, id, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.role.created", EntityType: "role", EntityID: id, After: out})
	})
	return out, err
}

// UpdateRole edits a role. The owner role is fixed. Editing a role changes
// the access of everyone who holds it, so the actor must hold both the old
// and the new permissions.
func (s *Service) UpdateRole(ctx context.Context, id uuid.UUID, in RoleInput) (Role, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return Role{}, err
	}
	if err := cleanRole(&in, false); err != nil {
		return Role{}, err
	}
	var out Role
	var affected []uuid.UUID
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := loadRole(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if before.IsOwner {
			return apperr.Conflict("ROLE_LOCKED", "The Owner role always has full access and can't be edited.")
		}
		if in.Version != before.Version {
			return errVersionConflict()
		}
		if m := a.missing(append(slices.Clone(before.Permissions), in.Permissions...)); len(m) > 0 {
			return errEscalation(m)
		}
		if in.Name != nil {
			if err := checkNameFree(ctx, tx, *in.Name, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE roles SET name = COALESCE($2, name), description = COALESCE($3, description),
			version = version + 1 WHERE id = $1`, id, in.Name, in.Description); err != nil {
			return err
		}
		if in.Permissions != nil && !slices.Equal(in.Permissions, before.Permissions) {
			if err := setRolePermissions(ctx, tx, a.tenantID, id, in.Permissions); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `UPDATE memberships m SET perms_version = perms_version + 1
				FROM membership_roles mr WHERE mr.membership_id = m.id AND mr.role_id = $1
				  AND m.tenant_id = app_current_tenant() RETURNING m.id`, id)
			if err != nil {
				return err
			}
			if affected, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
				return err
			}
		}
		if out, err = loadRole(ctx, tx, id, false); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.role.updated", EntityType: "role", EntityID: id, Before: before, After: out})
	})
	if err != nil {
		return Role{}, err
	}
	s.invalidate(ctx, a.tenantID, affected...)
	return out, nil
}

// DeleteRole deletes a custom role that nobody holds and no pending
// invitation grants.
func (s *Service) DeleteRole(ctx context.Context, id uuid.UUID) error {
	a, err := actorFrom(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := loadRole(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if before.IsSystem || before.IsOwner {
			return apperr.Conflict("ROLE_LOCKED", "Built-in roles can't be deleted. You can edit their permissions instead.")
		}
		if m := a.missing(before.Permissions); len(m) > 0 {
			return errEscalation(m)
		}
		var members, invites int
		if err := tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM membership_roles mr JOIN memberships m ON m.id = mr.membership_id
			        WHERE mr.role_id = $1 AND m.status <> 'removed' AND m.tenant_id = app_current_tenant()),
			       (SELECT count(*) FROM invitations WHERE status = 'pending' AND $1 = ANY(role_ids))`,
			id).Scan(&members, &invites); err != nil {
			return err
		}
		if members > 0 || invites > 0 {
			return apperr.Conflict("ROLE_IN_USE", "Take this role away from everyone who has it first.").
				WithDetails(map[string]any{"members": members, "pending_invitations": invites})
		}
		if _, err := tx.Exec(ctx, `DELETE FROM roles WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: a.tenantID, ActorID: a.userID,
			Action: "team.role.deleted", EntityType: "role", EntityID: id, Before: before})
	})
}
