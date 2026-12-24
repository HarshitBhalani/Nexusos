// Package auditlog exposes read-only, strictly tenant-scoped audit trail
// queries for tenants and reusable query helpers for audited platform support.
package auditlog

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
)

var ActorTypes = []string{"user", "platform_admin", "platform_support", "system"}

var ListSpec = listq.Spec{
	Sorts: map[string]string{
		"occurred_at": "a.occurred_at",
		"action":      "a.action",
		"entity_type": "a.entity_type",
	},
	DefaultSort: "-occurred_at",
	IDColumn:    "a.id",
}

type Entry struct {
	ID         uuid.UUID       `json:"id"`
	TenantID   *uuid.UUID      `json:"tenant_id,omitempty"`
	ActorType  string          `json:"actor_type"`
	ActorID    *uuid.UUID      `json:"actor_id,omitempty"`
	ActorName  *string         `json:"actor_name,omitempty"`
	ActorEmail *string         `json:"actor_email,omitempty"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   *uuid.UUID      `json:"entity_id,omitempty"`
	Before     json.RawMessage `json:"before,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
	Reason     *string         `json:"reason,omitempty"`
	RequestID  *string         `json:"request_id,omitempty"`
	IP         *string         `json:"ip,omitempty"`
	UserAgent  *string         `json:"user_agent,omitempty"`
	OccurredAt time.Time       `json:"occurred_at"`
}

type Filter struct {
	EntityType string
	EntityID   *uuid.UUID
	ActorID    *uuid.UUID
	ActorQuery string
	ActorTypes []string
	Action     string
	From       *time.Time
	To         *time.Time
	ToDateOnly bool
}

type Service struct {
	tx *database.TxManager
}

func NewService(tx *database.TxManager) *Service {
	return &Service{tx: tx}
}

// List returns paginated audit logs strictly scoped to the caller's active tenant.
func (s *Service) List(ctx context.Context, tenantID uuid.UUID, p listq.Params, f Filter) ([]Entry, listq.Meta, error) {
	var (
		items []Entry
		meta  listq.Meta
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		items, meta, err = QueryTenant(ctx, tx, tenantID, p, f)
		return err
	})
	return items, meta, err
}

// QueryTenant executes a tenant-scoped audit log search using tx.
func QueryTenant(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, p listq.Params, f Filter) ([]Entry, listq.Meta, error) {
	var w listq.Where
	w.Add("a.tenant_id = ?", tenantID)
	applyCommonFilters(&w, p, f)
	return execQuery(ctx, tx, p, &w, false)
}

// QueryPlatform executes a platform-level audit search (platform_admin,
// platform_support, or NULL tenant_id system events; never leaks tenant user rows).
func QueryPlatform(ctx context.Context, tx pgx.Tx, p listq.Params, tenantID *uuid.UUID, f Filter) ([]Entry, listq.Meta, error) {
	var w listq.Where
	w.Add("(a.tenant_id IS NULL OR a.actor_type IN ('platform_admin', 'platform_support'))")
	if tenantID != nil {
		w.Add("a.tenant_id = ?", *tenantID)
	}
	applyCommonFilters(&w, p, f)
	// Platform staff see that something happened in a tenant, not the tenant's
	// data: before/after of tenant rows need a support grant (TenantAuditLogs).
	return execQuery(ctx, tx, p, &w, true)
}

func applyCommonFilters(w *listq.Where, p listq.Params, f Filter) {
	if f.EntityType != "" {
		w.Add("a.entity_type = ?", f.EntityType)
	}
	if f.EntityID != nil {
		w.Add("a.entity_id = ?", *f.EntityID)
	}
	if len(f.ActorTypes) > 0 {
		w.Add("a.actor_type = ANY(?)", f.ActorTypes)
	}
	if f.ActorID != nil {
		w.Add("a.actor_id = ?", *f.ActorID)
	} else if f.ActorQuery != "" {
		pat := listq.LikePattern(f.ActorQuery)
		w.Add("(u.name ILIKE ? OR u.email::text ILIKE ?)", pat, pat)
	}
	if f.Action != "" {
		if prefix, ok := strings.CutSuffix(f.Action, ".*"); ok {
			w.Add("a.action LIKE ?", prefix+".%")
		} else {
			w.Add("a.action = ?", f.Action)
		}
	}
	if f.From != nil {
		w.Add("a.occurred_at >= ?", *f.From)
	}
	if f.To != nil {
		if f.ToDateOnly {
			w.Add("a.occurred_at < ?", f.To.Add(24*time.Hour))
		} else {
			w.Add("a.occurred_at <= ?", *f.To)
		}
	}
	if p.Q != "" {
		pat := listq.LikePattern(p.Q)
		w.Add("(a.action ILIKE ? OR a.entity_type ILIKE ? OR COALESCE(a.reason, '') ILIKE ? OR COALESCE(u.name, '') ILIKE ? OR COALESCE(u.email::text, '') ILIKE ?)",
			pat, pat, pat, pat, pat)
	}
}

func execQuery(ctx context.Context, tx pgx.Tx, p listq.Params, w *listq.Where, maskTenantData bool) ([]Entry, listq.Meta, error) {
	payload := "a.before, a.after"
	if maskTenantData {
		payload = "CASE WHEN a.tenant_id IS NULL THEN a.before END, CASE WHEN a.tenant_id IS NULL THEN a.after END"
	}
	fromSQL := "FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id " + w.SQL()
	var total int
	if err := tx.QueryRow(ctx, "SELECT count(*) "+fromSQL, w.Args()...).Scan(&total); err != nil {
		return nil, listq.Meta{}, err
	}

	limitArg := w.Arg(p.Limit())
	offsetArg := w.Arg(p.Offset())
	rows, err := tx.Query(ctx, `
		SELECT a.id, a.tenant_id, a.actor_type, a.actor_id, u.name, u.email::text,
		       a.action, a.entity_type, a.entity_id, `+payload+`, a.reason,
		       a.request_id, host(a.ip), a.user_agent, a.occurred_at
		`+fromSQL+`
		ORDER BY `+p.OrderBy()+`
		LIMIT `+limitArg+` OFFSET `+offsetArg, w.Args()...)
	if err != nil {
		return nil, listq.Meta{}, err
	}
	defer rows.Close()

	items := make([]Entry, 0)
	for rows.Next() {
		var (
			e         Entry
			beforeRaw []byte
			afterRaw  []byte
		)
		if err := rows.Scan(
			&e.ID, &e.TenantID, &e.ActorType, &e.ActorID, &e.ActorName, &e.ActorEmail,
			&e.Action, &e.EntityType, &e.EntityID, &beforeRaw, &afterRaw, &e.Reason,
			&e.RequestID, &e.IP, &e.UserAgent, &e.OccurredAt,
		); err != nil {
			return nil, listq.Meta{}, err
		}
		if len(beforeRaw) > 0 {
			e.Before = json.RawMessage(beforeRaw)
		}
		if len(afterRaw) > 0 {
			e.After = json.RawMessage(afterRaw)
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, listq.Meta{}, err
	}
	return items, p.Meta(total), nil
}

// ParseFilter parses standard audit log query parameters (?entity_type, ?entity_id,
// ?actor, ?actor_id, ?actor_type, ?action, ?from, ?to, ?q, ?page, ?page_size, ?sort).
func ParseFilter(r *http.Request) (listq.Params, Filter, error) {
	p, err := listq.Parse(r, ListSpec)
	if err != nil {
		return listq.Params{}, Filter{}, err
	}
	fl := listq.NewFilters(r)
	f := Filter{
		EntityType: strings.TrimSpace(r.URL.Query().Get("entity_type")),
		EntityID:   fl.UUID("entity_id"),
		ActorID:    fl.UUID("actor_id"),
		ActorTypes: fl.Enum("actor_type", ActorTypes...),
		Action:     strings.TrimSpace(r.URL.Query().Get("action")),
	}
	if err := fl.Err(); err != nil {
		return listq.Params{}, Filter{}, err
	}

	fe := httpx.FieldErrors{}
	if actor := strings.TrimSpace(r.URL.Query().Get("actor")); actor != "" {
		if id, parseErr := uuid.Parse(actor); parseErr == nil {
			f.ActorID = &id
		} else {
			f.ActorQuery = actor
		}
	}
	if fromRaw := strings.TrimSpace(r.URL.Query().Get("from")); fromRaw != "" {
		t, _, ok := parseTimestampOrDate(fromRaw)
		if !ok {
			fe.Add("from", "Use a date like 2026-04-01 or an RFC3339 timestamp.")
		} else {
			f.From = &t
		}
	}
	if toRaw := strings.TrimSpace(r.URL.Query().Get("to")); toRaw != "" {
		t, dateOnly, ok := parseTimestampOrDate(toRaw)
		if !ok {
			fe.Add("to", "Use a date like 2026-04-01 or an RFC3339 timestamp.")
		} else {
			f.To = &t
			f.ToDateOnly = dateOnly
		}
	}
	if err := fe.Err(); err != nil {
		return listq.Params{}, Filter{}, err
	}
	return p, f, nil
}

func parseTimestampOrDate(raw string) (time.Time, bool, bool) {
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.UTC(), true, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), false, true
	}
	return time.Time{}, false, false
}
