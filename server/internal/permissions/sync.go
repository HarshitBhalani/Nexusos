package permissions

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Sync upserts the catalogue into the permissions table, deletes keys no
// longer in code, and grants keys that are NEW in this sync to existing
// system roles whose template includes them. Keys that already existed are
// never re-granted, so a tenant's edits to its system roles are preserved.
//
// It runs during `migrate up` as the schema owner, which must bypass RLS
// (superuser locally; BYPASSRLS in managed databases) because it touches
// every tenant's roles.
func Sync(ctx context.Context, conn *pgx.Conn) (added []string, err error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing := map[string]bool{}
	rows, err := tx.Query(ctx, "SELECT key FROM permissions")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		existing[k] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	keep := make([]string, 0, len(catalogue))
	for _, p := range All() {
		keep = append(keep, p.Key)
		if _, err := tx.Exec(ctx, `
			INSERT INTO permissions (key, module, description, branch_scoped, sensitive)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (key) DO UPDATE SET module = EXCLUDED.module, description = EXCLUDED.description,
			  branch_scoped = EXCLUDED.branch_scoped, sensitive = EXCLUDED.sensitive`,
			p.Key, p.Module, p.Description, p.BranchScoped, p.Sensitive); err != nil {
			return nil, fmt.Errorf("upsert %s: %w", p.Key, err)
		}
		if !existing[p.Key] {
			added = append(added, p.Key)
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM permissions WHERE key <> ALL($1)", keep); err != nil {
		return nil, fmt.Errorf("delete removed permissions: %w", err)
	}

	for _, key := range added {
		for _, t := range Templates {
			if !contains(t.Permissions, key) {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO role_permissions (tenant_id, role_id, permission_key)
				SELECT tenant_id, id, $1 FROM roles WHERE key = $2 AND is_system
				ON CONFLICT DO NOTHING`, key, t.Key); err != nil {
				return nil, fmt.Errorf("grant %s to %s roles: %w", key, t.Key, err)
			}
		}
	}
	return added, tx.Commit(ctx)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
