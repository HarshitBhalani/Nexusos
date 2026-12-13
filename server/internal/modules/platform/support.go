package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

var SupportGrantStatuses = []string{"requested", "approved", "rejected", "revoked"}

var SupportListSpec = listq.Spec{
	Sorts: map[string]string{
		"requested_at": "g.requested_at",
		"expires_at":   "g.expires_at",
		"status":       "g.status",
	},
	DefaultSort: "-requested_at",
	IDColumn:    "g.id",
}

type SupportGrant struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	TenantName      string     `json:"tenant_name"`
	TenantSlug      string     `json:"tenant_slug"`
	PlatformUserID  uuid.UUID  `json:"platform_user_id"`
	PlatformName    string     `json:"platform_user_name"`
	PlatformEmail   string     `json:"platform_user_email"`
	Reason          string     `json:"reason"`
	Scope           string     `json:"scope"`
	DurationHours   int        `json:"duration_hours"`
	Status          string     `json:"status"`
	EffectiveStatus string     `json:"effective_status"`
	RequestedAt     time.Time  `json:"requested_at"`
	ApprovedBy      *uuid.UUID `json:"approved_by,omitempty"`
	ApprovedByName  *string    `json:"approved_by_name,omitempty"`
	ApprovedAt      *time.Time `json:"approved_at,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	RevokedBy       *uuid.UUID `json:"revoked_by,omitempty"`
	RevokedByName   *string    `json:"revoked_by_name,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	DecisionNote    *string    `json:"decision_note,omitempty"`
	Version         int        `json:"version"`
}

type RequestSupportInput struct {
	TenantID      uuid.UUID `json:"tenant_id"`
	Reason        string    `json:"reason"`
	Scope         string    `json:"scope"`
	DurationHours int       `json:"duration_hours"`
}

type ApproveSupportInput struct {
	Note          string `json:"note"`
	DurationHours int    `json:"duration_hours"`
	Version       int    `json:"version"`
}

type DecisionSupportInput struct {
	Reason  string `json:"reason"`
	Note    string `json:"note"`
	Version int    `json:"version"`
}

// RequestSupportAccess creates a time-boxed support request (A13: max 24h,
// read-only default) that the tenant owner/admin must approve before any
// tenant data becomes readable.
func (s *Service) RequestSupportAccess(ctx context.Context, in RequestSupportInput) (SupportGrant, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return SupportGrant{}, err
	}
	f := httpx.FieldErrors{}
	if in.TenantID == uuid.Nil {
		f.Add("tenant_id", "Select a tenant.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) < 5 || len(reason) > 500 {
		f.Add("reason", "Provide a support reason between 5 and 500 characters.")
	}
	scope := strings.TrimSpace(in.Scope)
	if scope == "" {
		scope = "read"
	} else if scope != "read" && scope != "write" {
		f.Add("scope", "Use read or write.")
	}
	hours := in.DurationHours
	if hours == 0 {
		hours = 4
	} else if hours < 1 || hours > 24 {
		f.Add("duration_hours", "Duration must be between 1 and 24 hours.")
	}
	if err := f.Err(); err != nil {
		return SupportGrant{}, err
	}

	var out SupportGrant
	id := uuid.Must(uuid.NewV7())
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var tenantStatus string
		err := tx.QueryRow(ctx, `SELECT status FROM tenants WHERE id = $1`, in.TenantID).Scan(&tenantStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Tenant not found.")
		}
		if err != nil {
			return err
		}
		if tenantStatus == "closed" {
			return apperr.Conflict("INVALID_TRANSITION", "Cannot request support access for a closed tenant.")
		}
		var activeExists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
			  SELECT 1 FROM support_access_grants
			  WHERE tenant_id = $1 AND platform_user_id = $2
			    AND ((status = 'requested') OR (status = 'approved' AND revoked_at IS NULL AND expires_at > now()))
			)`, in.TenantID, userID).Scan(&activeExists); err != nil {
			return err
		}
		if activeExists {
			return apperr.Conflict("SUPPORT_ACCESS_EXISTS", "An active or pending support access grant already exists for this tenant.")
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO support_access_grants (id, tenant_id, platform_user_id, reason, scope, duration_hours, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'requested')`,
			id, in.TenantID, userID, reason, scope, hours)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return apperr.Conflict("SUPPORT_ACCESS_EXISTS", "A pending support access request already exists for this tenant.")
			}
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   in.TenantID,
			ActorType:  "platform_admin",
			ActorID:    userID,
			Action:     "support_access.requested",
			EntityType: "support_access_grant",
			EntityID:   id,
			After: map[string]any{
				"scope":          scope,
				"duration_hours": hours,
			},
			Reason: reason,
		}); err != nil {
			return err
		}
		out, err = loadSupportGrant(ctx, tx, id)
		return err
	})
	return out, err
}

// ListPlatformSupportAccess returns support access grants visible to the platform admin.
func (s *Service) ListPlatformSupportAccess(ctx context.Context, p listq.Params, tenantID *uuid.UUID, statuses []string) ([]SupportGrant, listq.Meta, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	var (
		items []SupportGrant
		meta  listq.Meta
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var w listq.Where
		w.Add("g.platform_user_id = ?", userID)
		if tenantID != nil {
			w.Add("g.tenant_id = ?", *tenantID)
		}
		if len(statuses) > 0 {
			w.Add("g.status = ANY(?)", statuses)
		}
		if p.Q != "" {
			pat := listq.LikePattern(p.Q)
			w.Add("(t.name ILIKE ? OR t.slug ILIKE ? OR g.reason ILIKE ?)", pat, pat, pat)
		}
		var err error
		items, meta, err = querySupportGrants(ctx, tx, p, &w)
		return err
	})
	return items, meta, err
}

// ListTenantSupportAccess returns support access grants for the caller's active tenant.
func (s *Service) ListTenantSupportAccess(ctx context.Context, p listq.Params, statuses []string) ([]SupportGrant, listq.Meta, error) {
	tc, ok := tenancy.From(ctx)
	if !ok {
		return nil, listq.Meta{}, apperr.New(apperr.KindAuthorization, "TENANT_REQUIRED", "Select a business to continue.")
	}
	var (
		items []SupportGrant
		meta  listq.Meta
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var w listq.Where
		w.Add("g.tenant_id = ?", tc.TenantID)
		if len(statuses) > 0 {
			w.Add("g.status = ANY(?)", statuses)
		}
		if p.Q != "" {
			pat := listq.LikePattern(p.Q)
			w.Add("(pu.name ILIKE ? OR pu.email::text ILIKE ? OR g.reason ILIKE ?)", pat, pat, pat)
		}
		var err error
		items, meta, err = querySupportGrants(ctx, tx, p, &w)
		return err
	})
	return items, meta, err
}

// ApproveSupportAccess lets a real tenant admin approve a pending support request.
func (s *Service) ApproveSupportAccess(ctx context.Context, id uuid.UUID, in ApproveSupportInput) (SupportGrant, error) {
	tc, ok := tenancy.From(ctx)
	if !ok {
		return SupportGrant{}, apperr.New(apperr.KindAuthorization, "TENANT_REQUIRED", "Select a business to continue.")
	}
	if tc.SupportGrantID != uuid.Nil {
		return SupportGrant{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "Support sessions cannot approve support access grants.")
	}
	note := strings.TrimSpace(in.Note)
	if len(note) > 500 {
		return SupportGrant{}, rowops.FieldErr("note", "Note cannot exceed 500 characters.")
	}
	var out SupportGrant
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var status string
		var requestedHours, version int
		err := tx.QueryRow(ctx, `
			SELECT status, duration_hours, version
			FROM support_access_grants WHERE id = $1 FOR UPDATE`, id).Scan(&status, &requestedHours, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Support access request not found.")
		}
		if err != nil {
			return err
		}
		if in.Version > 0 && version != in.Version {
			return rowops.ErrVersion()
		}
		if status != "requested" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Cannot approve a support request with status %q.", status))
		}
		hours := requestedHours
		if in.DurationHours != 0 {
			if in.DurationHours < 1 || in.DurationHours > requestedHours {
				return rowops.FieldErr("duration_hours", fmt.Sprintf("Duration must be between 1 and %d hours.", requestedHours))
			}
			hours = in.DurationHours
		}
		expiresAt := time.Now().UTC().Add(time.Duration(hours) * time.Hour)
		if _, err := tx.Exec(ctx, `
			UPDATE support_access_grants
			SET status = 'approved', duration_hours = $2, approved_by = $3, approved_at = now(),
			    expires_at = $4, decision_note = NULLIF($5, ''), version = version + 1
			WHERE id = $1`, id, hours, tc.UserID, expiresAt, note); err != nil {
			return err
		}
		if err := rowops.Record(ctx, tx, "support_access.approved", "support_access_grant", id,
			map[string]any{"status": status},
			map[string]any{"status": "approved", "duration_hours": hours, "expires_at": expiresAt}); err != nil {
			return err
		}
		out, err = loadSupportGrant(ctx, tx, id)
		return err
	})
	return out, err
}

// RejectSupportAccess rejects a pending support request.
func (s *Service) RejectSupportAccess(ctx context.Context, id uuid.UUID, in DecisionSupportInput) (SupportGrant, error) {
	tc, ok := tenancy.From(ctx)
	if !ok {
		return SupportGrant{}, apperr.New(apperr.KindAuthorization, "TENANT_REQUIRED", "Select a business to continue.")
	}
	if tc.SupportGrantID != uuid.Nil {
		return SupportGrant{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "Support sessions cannot reject support access grants.")
	}
	note := strings.TrimSpace(in.Note)
	if note == "" {
		note = strings.TrimSpace(in.Reason)
	}
	if len(note) > 500 {
		return SupportGrant{}, rowops.FieldErr("note", "Note cannot exceed 500 characters.")
	}
	var out SupportGrant
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var status string
		var version int
		err := tx.QueryRow(ctx, `SELECT status, version FROM support_access_grants WHERE id = $1 FOR UPDATE`, id).Scan(&status, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Support access request not found.")
		}
		if err != nil {
			return err
		}
		if in.Version > 0 && version != in.Version {
			return rowops.ErrVersion()
		}
		if status != "requested" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Cannot reject a support request with status %q.", status))
		}
		if _, err := tx.Exec(ctx, `
			UPDATE support_access_grants
			SET status = 'rejected', decision_note = NULLIF($2, ''), version = version + 1
			WHERE id = $1`, id, note); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   tc.TenantID,
			ActorID:    tc.UserID,
			Action:     "support_access.rejected",
			EntityType: "support_access_grant",
			EntityID:   id,
			Before:     map[string]any{"status": status},
			After:      map[string]any{"status": "rejected"},
			Reason:     note,
		}); err != nil {
			return err
		}
		out, err = loadSupportGrant(ctx, tx, id)
		return err
	})
	return out, err
}

// RevokeSupportAccess immediately ends an approved support grant.
func (s *Service) RevokeSupportAccess(ctx context.Context, id uuid.UUID, in DecisionSupportInput) (SupportGrant, error) {
	tc, ok := tenancy.From(ctx)
	if !ok {
		return SupportGrant{}, apperr.New(apperr.KindAuthorization, "TENANT_REQUIRED", "Select a business to continue.")
	}
	if tc.SupportGrantID != uuid.Nil {
		return SupportGrant{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "Support sessions cannot revoke support access grants.")
	}
	note := strings.TrimSpace(in.Note)
	if note == "" {
		note = strings.TrimSpace(in.Reason)
	}
	if len(note) > 500 {
		return SupportGrant{}, rowops.FieldErr("note", "Note cannot exceed 500 characters.")
	}
	var out SupportGrant
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var status string
		var version int
		var revokedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT status, version, revoked_at FROM support_access_grants WHERE id = $1 FOR UPDATE`, id).
			Scan(&status, &version, &revokedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Support access grant not found.")
		}
		if err != nil {
			return err
		}
		if in.Version > 0 && version != in.Version {
			return rowops.ErrVersion()
		}
		if status != "approved" || revokedAt != nil {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Cannot revoke a support grant with status %q.", status))
		}
		if _, err := tx.Exec(ctx, `
			UPDATE support_access_grants
			SET status = 'revoked', revoked_by = $2, revoked_at = now(),
			    decision_note = COALESCE(NULLIF($3, ''), decision_note), version = version + 1
			WHERE id = $1`, id, tc.UserID, note); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   tc.TenantID,
			ActorID:    tc.UserID,
			Action:     "support_access.revoked",
			EntityType: "support_access_grant",
			EntityID:   id,
			Before:     map[string]any{"status": status},
			After:      map[string]any{"status": "revoked"},
			Reason:     note,
		}); err != nil {
			return err
		}
		out, err = loadSupportGrant(ctx, tx, id)
		return err
	})
	return out, err
}

const grantSelectColumns = `
	SELECT g.id, g.tenant_id, t.name, t.slug, g.platform_user_id, pu.name, pu.email::text,
	       g.reason, g.scope, g.duration_hours, g.status,
	       CASE WHEN g.status = 'approved' AND g.revoked_at IS NULL AND g.expires_at <= now() THEN 'expired' ELSE g.status END AS effective_status,
	       g.requested_at, g.approved_by, au.name, g.approved_at, g.expires_at,
	       g.revoked_by, ru.name, g.revoked_at, g.decision_note, g.version
	FROM support_access_grants g
	JOIN tenants t ON t.id = g.tenant_id
	JOIN users pu ON pu.id = g.platform_user_id
	LEFT JOIN users au ON au.id = g.approved_by
	LEFT JOIN users ru ON ru.id = g.revoked_by `

func loadSupportGrant(ctx context.Context, tx pgx.Tx, id uuid.UUID) (SupportGrant, error) {
	rows, err := tx.Query(ctx, grantSelectColumns+`WHERE g.id = $1`, id)
	if err != nil {
		return SupportGrant{}, err
	}
	items, err := collectSupportGrants(rows)
	if err != nil {
		return SupportGrant{}, err
	}
	if len(items) == 0 {
		return SupportGrant{}, apperr.NotFound("Support access grant not found.")
	}
	return items[0], nil
}

func querySupportGrants(ctx context.Context, tx pgx.Tx, p listq.Params, w *listq.Where) ([]SupportGrant, listq.Meta, error) {
	fromSQL := `
		FROM support_access_grants g
		JOIN tenants t ON t.id = g.tenant_id
		JOIN users pu ON pu.id = g.platform_user_id ` + w.SQL()
	var total int
	if err := tx.QueryRow(ctx, "SELECT count(*) "+fromSQL, w.Args()...).Scan(&total); err != nil {
		return nil, listq.Meta{}, err
	}
	limitArg, offsetArg := w.Arg(p.Limit()), w.Arg(p.Offset())
	rows, err := tx.Query(ctx, grantSelectColumns+w.SQL()+`
		ORDER BY `+p.OrderBy()+`
		LIMIT `+limitArg+` OFFSET `+offsetArg, w.Args()...)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	items, err := collectSupportGrants(rows)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	return items, p.Meta(total), nil
}

func collectSupportGrants(rows pgx.Rows) ([]SupportGrant, error) {
	defer rows.Close()
	items := make([]SupportGrant, 0)
	for rows.Next() {
		var g SupportGrant
		if err := rows.Scan(
			&g.ID, &g.TenantID, &g.TenantName, &g.TenantSlug, &g.PlatformUserID, &g.PlatformName, &g.PlatformEmail,
			&g.Reason, &g.Scope, &g.DurationHours, &g.Status, &g.EffectiveStatus,
			&g.RequestedAt, &g.ApprovedBy, &g.ApprovedByName, &g.ApprovedAt, &g.ExpiresAt,
			&g.RevokedBy, &g.RevokedByName, &g.RevokedAt, &g.DecisionNote, &g.Version,
		); err != nil {
			return nil, err
		}
		items = append(items, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
