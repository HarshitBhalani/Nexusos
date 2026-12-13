// Package platform implements platform-administrator endpoints (tenant directory,
// suspension/resumption, onboarding pipeline visibility, time-boxed support
// access grants per Decision A13, platform audit logs, and system health).
package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/modules/auditlog"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const totalOnboardingSteps = 8

var TenantStatuses = []string{"onboarding", "active", "suspended", "closed"}

var TenantListSpec = listq.Spec{
	Sorts: map[string]string{
		"created_at": "t.created_at",
		"name":       "t.name",
		"status":     "t.status",
		"updated_at": "t.updated_at",
	},
	DefaultSort: "-created_at",
	IDColumn:    "t.id",
}

type Deps struct {
	Tx        *database.TxManager
	Pool      *pgxpool.Pool
	Redis     *redis.Client
	Inspector *asynq.Inspector
	Log       *slog.Logger
	StartedAt time.Time
}

type Service struct {
	tx        *database.TxManager
	pool      *pgxpool.Pool
	rdb       *redis.Client
	inspector *asynq.Inspector
	log       *slog.Logger
	startedAt time.Time
}

func NewService(d Deps) *Service {
	started := d.StartedAt
	if started.IsZero() {
		started = time.Now().UTC()
	}
	return &Service{
		tx:        d.Tx,
		pool:      d.Pool,
		rdb:       d.Redis,
		inspector: d.Inspector,
		log:       d.Log,
		startedAt: started,
	}
}

type TenantSummary struct {
	ID                  uuid.UUID  `json:"id"`
	Name                string     `json:"name"`
	Slug                string     `json:"slug"`
	Status              string     `json:"status"`
	PlanCode            string     `json:"plan_code"`
	Country             string     `json:"country"`
	Currency            string     `json:"currency"`
	State               *string    `json:"state,omitempty"`
	City                *string    `json:"city,omitempty"`
	OwnerUserID         uuid.UUID  `json:"owner_user_id"`
	OwnerName           string     `json:"owner_name"`
	OwnerEmail          string     `json:"owner_email"`
	BranchCount         int64      `json:"branch_count"`
	ActiveMemberCount   int64      `json:"active_member_count"`
	OnboardingStartedAt *time.Time `json:"onboarding_started_at,omitempty"`
	OnboardingDoneAt    *time.Time `json:"onboarding_completed_at,omitempty"`
	CompletedSteps      int64      `json:"completed_steps"`
	SkippedSteps        int64      `json:"skipped_steps"`
	TotalSteps          int        `json:"total_steps"`
	SuspendedAt         *time.Time `json:"suspended_at,omitempty"`
	SuspendedReason     *string    `json:"suspended_reason,omitempty"`
	Version             int        `json:"version"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type OnboardingStepStatus struct {
	StepKey     string     `json:"step_key"`
	Status      string     `json:"status"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type TenantDetail struct {
	TenantSummary
	SuspendedBy           *uuid.UUID             `json:"suspended_by,omitempty"`
	OnboardingDismissedAt *time.Time             `json:"onboarding_dismissed_at,omitempty"`
	OnboardingSteps       []OnboardingStepStatus `json:"onboarding_steps"`
	RecentPlatformAudit   []auditlog.Entry       `json:"recent_platform_audit"`
}

type OnboardingSummary struct {
	TotalTenants   int64 `json:"total_tenants"`
	InOnboarding   int64 `json:"in_onboarding"`
	Completed      int64 `json:"completed"`
	StalledOver24h int64 `json:"stalled_over_24h"`
}

type OnboardingPipeline struct {
	Summary OnboardingSummary `json:"summary"`
	Items   []TenantSummary   `json:"items"`
}

type SuspendInput struct {
	Reason  string `json:"reason"`
	Version int    `json:"version"`
}

type ResumeInput struct {
	Reason  string `json:"reason"`
	Version int    `json:"version"`
}

// VerifyAdmin confirms live in Postgres that userID is an active platform admin.
func (s *Service) VerifyAdmin(ctx context.Context, userID uuid.UUID) error {
	var ok bool
	err := s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT is_platform_admin AND status = 'active'
			FROM users WHERE id = $1`, userID).Scan(&ok)
	})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !ok) {
		return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "Platform administrator access is required.")
	}
	return err
}

func callerUserID(ctx context.Context) (uuid.UUID, error) {
	p, ok := access.PrincipalFrom(ctx)
	if !ok || p.UserID == uuid.Nil {
		return uuid.Nil, apperr.New(apperr.KindAuthentication, "UNAUTHENTICATED", "Sign in to continue.")
	}
	return p.UserID, nil
}

// Tenants lists tenant directory metadata across the platform (no business rows).
func (s *Service) Tenants(ctx context.Context, p listq.Params, statuses []string) ([]TenantSummary, listq.Meta, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	var (
		items []TenantSummary
		meta  listq.Meta
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var w listq.Where
		if len(statuses) > 0 {
			w.Add("t.status = ANY(?)", statuses)
		}
		if p.Q != "" {
			pat := listq.LikePattern(p.Q)
			w.Add(`(t.name ILIKE ? OR t.slug ILIKE ? OR COALESCE(t.city, '') ILIKE ?
				OR COALESCE(t.state, '') ILIKE ? OR u.name ILIKE ? OR u.email::text ILIKE ?)`,
				pat, pat, pat, pat, pat, pat)
		}
		fromSQL := `FROM tenants t JOIN users u ON u.id = t.owner_user_id ` + w.SQL()
		var total int
		if err := tx.QueryRow(ctx, "SELECT count(*) "+fromSQL, w.Args()...).Scan(&total); err != nil {
			return err
		}
		limitArg, offsetArg := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `
			SELECT t.id, t.name, t.slug, t.status, t.plan_code, t.country, t.currency,
			       t.state, t.city, t.owner_user_id, u.name, u.email::text,
			       t.suspended_at, t.suspended_reason, t.version, t.created_at, t.updated_at
			`+fromSQL+`
			ORDER BY `+p.OrderBy()+`
			LIMIT `+limitArg+` OFFSET `+offsetArg, w.Args()...)
		if err != nil {
			return err
		}
		items, err = collectTenantSummaries(rows)
		if err != nil {
			return err
		}
		if err := attachStats(ctx, tx, items); err != nil {
			return err
		}
		meta = p.Meta(total)
		return nil
	})
	return items, meta, err
}

// Tenant returns platform metadata, onboarding step progress, and platform/support audit activity.
func (s *Service) Tenant(ctx context.Context, tenantID uuid.UUID) (TenantDetail, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return TenantDetail{}, err
	}
	var out TenantDetail
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		return s.loadTenantDetailTx(ctx, tx, tenantID, &out)
	})
	return out, err
}

func (s *Service) loadTenantDetailTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, out *TenantDetail) error {
	rows, err := tx.Query(ctx, `
		SELECT t.id, t.name, t.slug, t.status, t.plan_code, t.country, t.currency,
		       t.state, t.city, t.owner_user_id, u.name, u.email::text,
		       t.suspended_at, t.suspended_reason, t.version, t.created_at, t.updated_at,
		       t.suspended_by
		FROM tenants t
		JOIN users u ON u.id = t.owner_user_id
		WHERE t.id = $1`, tenantID)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return apperr.NotFound("Tenant not found.")
	}
	var sum TenantSummary
	if err := rows.Scan(
		&sum.ID, &sum.Name, &sum.Slug, &sum.Status, &sum.PlanCode, &sum.Country, &sum.Currency,
		&sum.State, &sum.City, &sum.OwnerUserID, &sum.OwnerName, &sum.OwnerEmail,
		&sum.SuspendedAt, &sum.SuspendedReason, &sum.Version, &sum.CreatedAt, &sum.UpdatedAt,
		&out.SuspendedBy,
	); err != nil {
		return err
	}
	rows.Close()
	sum.TotalSteps = totalOnboardingSteps

	list := []TenantSummary{sum}
	if err := attachStats(ctx, tx, list); err != nil {
		return err
	}
	out.TenantSummary = list[0]
	var dismissed *time.Time
	err = tx.QueryRow(ctx, `SELECT onboarding_dismissed_at FROM platform_tenant_stats($1)`, []uuid.UUID{tenantID}).Scan(&dismissed)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	out.OnboardingDismissedAt = dismissed

	stepRows, err := tx.Query(ctx, `SELECT step_key, status, completed_at FROM platform_onboarding_steps($1)`, tenantID)
	if err != nil {
		return err
	}
	out.OnboardingSteps = make([]OnboardingStepStatus, 0)
	for stepRows.Next() {
		var st OnboardingStepStatus
		if err := stepRows.Scan(&st.StepKey, &st.Status, &st.CompletedAt); err != nil {
			stepRows.Close()
			return err
		}
		out.OnboardingSteps = append(out.OnboardingSteps, st)
	}
	stepRows.Close()
	if err := stepRows.Err(); err != nil {
		return err
	}

	auditItems, _, err := auditlog.QueryPlatform(ctx, tx, auditlog.ListSpec.DefaultParams(20), &tenantID, auditlog.Filter{})
	if err != nil {
		return err
	}
	out.RecentPlatformAudit = auditItems
	return nil
}

// SuspendTenant transitions an active or onboarding tenant to suspended, logs a
// platform_admin audit row, and invalidates cached member access immediately.
func (s *Service) SuspendTenant(ctx context.Context, tenantID uuid.UUID, in SuspendInput) (TenantDetail, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return TenantDetail{}, err
	}
	reason := strings.TrimSpace(in.Reason)
	f := httpx.FieldErrors{}
	if len(reason) < 5 || len(reason) > 500 {
		f.Add("reason", "Provide a suspension reason between 5 and 500 characters.")
	}
	if err := f.Err(); err != nil {
		return TenantDetail{}, err
	}

	var (
		out       TenantDetail
		memberIDs []uuid.UUID
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var status string
		var version int
		err := tx.QueryRow(ctx, `SELECT status, version FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(&status, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Tenant not found.")
		}
		if err != nil {
			return err
		}
		if in.Version > 0 && version != in.Version {
			return rowops.ErrVersion()
		}
		if status != "active" && status != "onboarding" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Cannot suspend a tenant with status %q.", status))
		}
		if _, err := tx.Exec(ctx, `
			UPDATE tenants
			SET status = 'suspended', suspended_at = now(), suspended_reason = $2, suspended_by = $3, version = version + 1
			WHERE id = $1`, tenantID, reason, userID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   tenantID,
			ActorType:  "platform_admin",
			ActorID:    userID,
			Action:     "tenant.suspended",
			EntityType: "tenant",
			EntityID:   tenantID,
			Before:     map[string]any{"status": status},
			After:      map[string]any{"status": "suspended"},
			Reason:     reason,
		}); err != nil {
			return err
		}
		memberIDs, err = loadTenantMemberIDs(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		return s.loadTenantDetailTx(ctx, tx, tenantID, &out)
	})
	if err != nil {
		return TenantDetail{}, err
	}
	s.invalidateAccessCache(ctx, tenantID, memberIDs)
	return out, nil
}

// ResumeTenant restores a suspended tenant to active (or onboarding if launch was never completed).
func (s *Service) ResumeTenant(ctx context.Context, tenantID uuid.UUID, in ResumeInput) (TenantDetail, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return TenantDetail{}, err
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		reason = "Tenant resumed by platform administrator."
	} else if len(reason) > 500 {
		return TenantDetail{}, rowops.FieldErr("reason", "Reason cannot exceed 500 characters.")
	}

	var (
		out       TenantDetail
		memberIDs []uuid.UUID
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var status string
		var version int
		err := tx.QueryRow(ctx, `SELECT status, version FROM tenants WHERE id = $1 FOR UPDATE`, tenantID).Scan(&status, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Tenant not found.")
		}
		if err != nil {
			return err
		}
		if in.Version > 0 && version != in.Version {
			return rowops.ErrVersion()
		}
		if status != "suspended" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Cannot resume a tenant with status %q.", status))
		}
		var completedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT onboarding_completed_at FROM platform_tenant_stats($1)`, []uuid.UUID{tenantID}).Scan(&completedAt); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		nextStatus := "active"
		if completedAt == nil {
			nextStatus = "onboarding"
		}
		if _, err := tx.Exec(ctx, `
			UPDATE tenants
			SET status = $2, suspended_at = NULL, suspended_reason = NULL, suspended_by = NULL, version = version + 1
			WHERE id = $1`, tenantID, nextStatus); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   tenantID,
			ActorType:  "platform_admin",
			ActorID:    userID,
			Action:     "tenant.resumed",
			EntityType: "tenant",
			EntityID:   tenantID,
			Before:     map[string]any{"status": status},
			After:      map[string]any{"status": nextStatus},
			Reason:     reason,
		}); err != nil {
			return err
		}
		memberIDs, err = loadTenantMemberIDs(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		return s.loadTenantDetailTx(ctx, tx, tenantID, &out)
	})
	if err != nil {
		return TenantDetail{}, err
	}
	s.invalidateAccessCache(ctx, tenantID, memberIDs)
	return out, nil
}

// Onboarding lists platform onboarding pipeline metrics and tenants matching filters.
func (s *Service) Onboarding(ctx context.Context, p listq.Params, stalledOnly bool, statuses []string) (OnboardingPipeline, listq.Meta, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return OnboardingPipeline{}, listq.Meta{}, err
	}
	var (
		out  OnboardingPipeline
		meta listq.Meta
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT
			  count(*) AS total_tenants,
			  count(*) FILTER (WHERE status = 'onboarding') AS in_onboarding,
			  count(*) FILTER (WHERE status = 'active') AS completed,
			  count(*) FILTER (WHERE status = 'onboarding' AND created_at < now() - interval '24 hours') AS stalled_over_24h
			FROM tenants`).Scan(
			&out.Summary.TotalTenants,
			&out.Summary.InOnboarding,
			&out.Summary.Completed,
			&out.Summary.StalledOver24h,
		); err != nil {
			return err
		}

		var w listq.Where
		if len(statuses) > 0 {
			w.Add("t.status = ANY(?)", statuses)
		} else {
			w.Add("t.status = 'onboarding'")
		}
		if stalledOnly {
			w.Add("t.created_at < now() - interval '24 hours'")
		}
		if p.Q != "" {
			pat := listq.LikePattern(p.Q)
			w.Add(`(t.name ILIKE ? OR t.slug ILIKE ? OR u.name ILIKE ? OR u.email::text ILIKE ?)`, pat, pat, pat, pat)
		}
		fromSQL := `FROM tenants t JOIN users u ON u.id = t.owner_user_id ` + w.SQL()
		var total int
		if err := tx.QueryRow(ctx, "SELECT count(*) "+fromSQL, w.Args()...).Scan(&total); err != nil {
			return err
		}
		limitArg, offsetArg := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `
			SELECT t.id, t.name, t.slug, t.status, t.plan_code, t.country, t.currency,
			       t.state, t.city, t.owner_user_id, u.name, u.email::text,
			       t.suspended_at, t.suspended_reason, t.version, t.created_at, t.updated_at
			`+fromSQL+`
			ORDER BY `+p.OrderBy()+`
			LIMIT `+limitArg+` OFFSET `+offsetArg, w.Args()...)
		if err != nil {
			return err
		}
		items, err := collectTenantSummaries(rows)
		if err != nil {
			return err
		}
		if err := attachStats(ctx, tx, items); err != nil {
			return err
		}
		out.Items = items
		meta = p.Meta(total)
		return nil
	})
	return out, meta, err
}

// AuditLogs queries platform-scoped audit entries (platform_admin, platform_support, or NULL tenant_id).
func (s *Service) AuditLogs(ctx context.Context, p listq.Params, tenantID *uuid.UUID, f auditlog.Filter) ([]auditlog.Entry, listq.Meta, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	var (
		items []auditlog.Entry
		meta  listq.Meta
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var err error
		items, meta, err = auditlog.QueryPlatform(ctx, tx, p, tenantID, f)
		return err
	})
	return items, meta, err
}

// TenantAuditLogs requires an active, approved, non-expired support access grant
// for the platform admin on tenantID, records a platform_support audit entry, and
// returns the tenant's audit trail.
func (s *Service) TenantAuditLogs(ctx context.Context, tenantID uuid.UUID, p listq.Params, f auditlog.Filter) ([]auditlog.Entry, listq.Meta, error) {
	userID, err := callerUserID(ctx)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	var (
		items []auditlog.Entry
		meta  listq.Meta
	)
	err = s.tx.WithScopeTx(ctx, uuid.Nil, userID, func(tx pgx.Tx) error {
		var grantID uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT id FROM support_access_grants
			WHERE tenant_id = $1 AND platform_user_id = $2
			  AND status = 'approved' AND revoked_at IS NULL AND expires_at > now()
			ORDER BY expires_at DESC LIMIT 1`, tenantID, userID).Scan(&grantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(apperr.KindAuthorization, "SUPPORT_ACCESS_REQUIRED",
				"An approved support access grant is required to read this tenant's data.")
		}
		if err != nil {
			return err
		}
		if err := database.SetScope(ctx, tx, tenantID, userID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{
			TenantID:   tenantID,
			ActorType:  "platform_support",
			ActorID:    userID,
			Action:     "support.audit_logs.viewed",
			EntityType: "support_access_grant",
			EntityID:   grantID,
		}); err != nil {
			return err
		}
		items, meta, err = auditlog.QueryTenant(ctx, tx, tenantID, p, f)
		return err
	})
	return items, meta, err
}

func collectTenantSummaries(rows pgx.Rows) ([]TenantSummary, error) {
	defer rows.Close()
	items := make([]TenantSummary, 0)
	for rows.Next() {
		var it TenantSummary
		if err := rows.Scan(
			&it.ID, &it.Name, &it.Slug, &it.Status, &it.PlanCode, &it.Country, &it.Currency,
			&it.State, &it.City, &it.OwnerUserID, &it.OwnerName, &it.OwnerEmail,
			&it.SuspendedAt, &it.SuspendedReason, &it.Version, &it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		it.TotalSteps = totalOnboardingSteps
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func attachStats(ctx context.Context, tx pgx.Tx, items []TenantSummary) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	idxByID := make(map[uuid.UUID]int, len(items))
	for i := range items {
		ids[i] = items[i].ID
		idxByID[items[i].ID] = i
	}
	rows, err := tx.Query(ctx, `
		SELECT tenant_id, branch_count, active_member_count,
		       onboarding_started_at, onboarding_completed_at, completed_steps, skipped_steps
		FROM platform_tenant_stats($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			tid       uuid.UUID
			branches  int64
			members   int64
			started   *time.Time
			completed *time.Time
			doneSteps int64
			skipSteps int64
		)
		if err := rows.Scan(&tid, &branches, &members, &started, &completed, &doneSteps, &skipSteps); err != nil {
			return err
		}
		if idx, ok := idxByID[tid]; ok {
			items[idx].BranchCount = branches
			items[idx].ActiveMemberCount = members
			items[idx].OnboardingStartedAt = started
			items[idx].OnboardingDoneAt = completed
			items[idx].CompletedSteps = doneSteps
			items[idx].SkippedSteps = skipSteps
		}
	}
	return rows.Err()
}

func loadTenantMemberIDs(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT membership_id FROM platform_tenant_membership_ids($1)`, tenantID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (s *Service) invalidateAccessCache(ctx context.Context, tenantID uuid.UUID, memberIDs []uuid.UUID) {
	if s.rdb == nil || len(memberIDs) == 0 {
		return
	}
	keys := make([]string, 0, len(memberIDs))
	prefix := "acc:" + tenantID.String() + ":"
	for _, mid := range memberIDs {
		keys = append(keys, prefix+mid.String())
	}
	if err := s.rdb.Del(ctx, keys...).Err(); err != nil {
		s.log.WarnContext(ctx, "invalidate tenant access cache failed", "tenant_id", tenantID, "error", err)
	}
}
