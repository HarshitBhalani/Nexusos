// Package tenancy carries the authenticated tenant context through a request.
//
// The tenant is ALWAYS resolved from the authenticated membership by the
// tenant middleware (Phase 2). Nothing else may construct a Context from
// client input.
package tenancy

import (
	"context"

	"github.com/google/uuid"
)

type Context struct {
	TenantID       uuid.UUID
	UserID         uuid.UUID
	MembershipID   uuid.UUID
	SessionID      uuid.UUID // the signed-in session; uuid.Nil for background work
	SupportGrantID uuid.UUID
	SupportScope   string
}

type ctxKey struct{}

// With returns ctx carrying the tenant context.
func With(ctx context.Context, tc Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, tc)
}

// From returns the tenant context, or false if the request is not tenant-scoped.
func From(ctx context.Context) (Context, bool) {
	tc, ok := ctx.Value(ctxKey{}).(Context)
	if !ok || tc.TenantID == uuid.Nil {
		return Context{}, false
	}
	return tc, true
}
