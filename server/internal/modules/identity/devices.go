package identity

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
)

// revokeUserDevices stops push delivery to a user's devices in every tenant.
// With only set, it revokes the devices registered by that session (logout);
// otherwise it revokes all of them except those of the session kept (password
// change; uuid.Nil keeps none). It switches tx to the user's scope, the only
// scope in which row-level security lets a user touch devices across tenants.
func revokeUserDevices(ctx context.Context, tx pgx.Tx, userID, session uuid.UUID, only bool) error {
	if err := database.SetScope(ctx, tx, uuid.Nil, userID); err != nil {
		return err
	}
	q := `UPDATE notification_devices SET revoked_at = now()
		WHERE user_id = $1 AND revoked_at IS NULL AND session_id IS DISTINCT FROM $2`
	if only {
		q = `UPDATE notification_devices SET revoked_at = now()
		WHERE user_id = $1 AND revoked_at IS NULL AND session_id = $2`
	}
	_, err := tx.Exec(ctx, q, userID, session)
	return err
}
