// Package audit writes the append-only audit log (doc 07). Record must be
// called inside the same transaction as the change it describes.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/reqctx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

type Entry struct {
	TenantID   uuid.UUID // uuid.Nil for user-level events (e.g. password change)
	ActorType  string    // user, platform_admin, platform_support, system
	ActorID    uuid.UUID
	Action     string // e.g. "tenant.created", "branch.updated"
	EntityType string
	EntityID   uuid.UUID
	Before     any
	After      any
	Reason     string
}

// Client describes the caller's device; it is attached to the context by the
// HTTP layer.
type Client struct {
	IP        netip.Addr
	UserAgent string
}

type clientKey struct{}

func WithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

func ClientFrom(ctx context.Context) Client {
	c, _ := ctx.Value(clientKey{}).(Client)
	return c
}

func Record(ctx context.Context, tx pgx.Tx, e Entry) error {
	// Anything done inside a support session is done by platform support,
	// whichever module records it (A13).
	if tc, ok := tenancy.From(ctx); ok && tc.SupportGrantID != uuid.Nil && (e.ActorType == "" || e.ActorType == "user") {
		e.ActorType = "platform_support"
	}
	if e.ActorType == "" {
		e.ActorType = "user"
	}
	before, err := jsonOrNil(e.Before)
	if err != nil {
		return err
	}
	after, err := jsonOrNil(e.After)
	if err != nil {
		return err
	}
	c := ClientFrom(ctx)
	var ip *string
	if c.IP.IsValid() {
		s := c.IP.String()
		ip = &s
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (id, tenant_id, actor_type, actor_id, action, entity_type, entity_id,
		                        before, after, reason, request_id, ip, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, ''), NULLIF($11, ''), $12::inet, NULLIF($13, ''))`,
		uuid.Must(uuid.NewV7()), nilUUID(e.TenantID), e.ActorType, nilUUID(e.ActorID), e.Action, e.EntityType,
		nilUUID(e.EntityID), before, after, e.Reason, reqctx.RequestID(ctx), ip, truncate(c.UserAgent, 400))
	if err != nil {
		return fmt.Errorf("audit %s: %w", e.Action, err)
	}
	return nil
}

func jsonOrNil(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

func nilUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
