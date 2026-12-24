package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/events"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const defaultHeartbeat = 20 * time.Second

type EventTypeMeta struct {
	Type         string `json:"type"`
	Label        string `json:"label"`
	Description  string `json:"description"`
	DefaultInApp bool   `json:"default_in_app"`
	DefaultPush  bool   `json:"default_push"`
	DefaultEmail bool   `json:"default_email"`
}

// KnownEventTypes lists notification categories users can configure.
var KnownEventTypes = []EventTypeMeta{
	{
		Type:         "order_transfer.requested",
		Label:        "Order transfer requested",
		Description:  "A branch requested transferring an order to your branch.",
		DefaultInApp: true,
		DefaultPush:  true,
	},
	{
		Type:         "order_transfer.accepted",
		Label:        "Order transfer accepted",
		Description:  "A destination branch accepted your transfer request.",
		DefaultInApp: true,
		DefaultPush:  true,
	},
	{
		Type:         "order_transfer.rejected",
		Label:        "Order transfer rejected",
		Description:  "A destination branch declined your transfer request.",
		DefaultInApp: true,
		DefaultPush:  true,
	},
	{
		Type:         "order_transfer.cancelled",
		Label:        "Order transfer cancelled",
		Description:  "A pending order transfer request was withdrawn.",
		DefaultInApp: true,
		DefaultPush:  false,
	},
	{
		Type:         "orders.reservation_expired",
		Label:        "Stock reservation expired",
		Description:  "Soft stock reservations on an order elapsed and were released.",
		DefaultInApp: true,
		DefaultPush:  true,
	},
	{
		Type:         "finance.fy_closed",
		Label:        "Financial year closed",
		Description:  "Year-end closing completed and balances rolled forward.",
		DefaultInApp: true,
		DefaultPush:  false,
	},
	{
		Type:         "dataio.export_ready",
		Label:        "Export file ready",
		Description:  "A scheduled spreadsheet or report export completed.",
		DefaultInApp: true,
		DefaultPush:  false,
	},
}

func knownEventType(t string) (EventTypeMeta, bool) {
	for _, m := range KnownEventTypes {
		if m.Type == t {
			return m, true
		}
	}
	return EventTypeMeta{}, false
}

type Service struct {
	tx        *database.TxManager
	pool      *pgxpool.Pool // nexus_platform pool for outbox_events
	bus       events.Bus
	push      PushSender
	log       *slog.Logger
	heartbeat time.Duration
}

type Option func(*Service)

func WithPushSender(p PushSender) Option {
	return func(s *Service) {
		if p != nil {
			s.push = p
		}
	}
}

func WithHeartbeat(d time.Duration) Option {
	return func(s *Service) {
		if d > 0 {
			s.heartbeat = d
		}
	}
}

func NewService(tx *database.TxManager, pool *pgxpool.Pool, bus events.Bus, log *slog.Logger, opts ...Option) *Service {
	s := &Service{
		tx:        tx,
		pool:      pool,
		bus:       bus,
		push:      NoopPushSender{},
		log:       log,
		heartbeat: defaultHeartbeat,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

type Notification struct {
	ID         uuid.UUID  `json:"id"`
	Seq        int64      `json:"seq"`
	Type       string     `json:"type"`
	Severity   string     `json:"severity"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	EntityType string     `json:"entity_type,omitempty"`
	EntityID   *uuid.UUID `json:"entity_id,omitempty"`
	Link       string     `json:"link,omitempty"`
	ReadAt     *time.Time `json:"read_at"`
	ArchivedAt *time.Time `json:"archived_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

type CursorMeta struct {
	NextCursor  *string `json:"next_cursor"`
	HasMore     bool    `json:"has_more"`
	UnreadCount int     `json:"unread_count"`
}

type ListFilter struct {
	Cursor     *int64
	Limit      int
	UnreadOnly bool
	Archived   bool
}

type Preference struct {
	EventType   string `json:"event_type"`
	Label       string `json:"label"`
	Description string `json:"description"`
	InApp       bool   `json:"in_app"`
	Push        bool   `json:"push"`
	Email       bool   `json:"email"`
}

type PreferenceInput struct {
	EventType string `json:"event_type"`
	InApp     bool   `json:"in_app"`
	Push      bool   `json:"push"`
	Email     bool   `json:"email"`
}

type Device struct {
	ID         uuid.UUID  `json:"id"`
	Platform   string     `json:"platform"`
	DeviceName string     `json:"device_name"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

type RegisterDeviceInput struct {
	FCMToken   string `json:"fcm_token"`
	Platform   string `json:"platform"`
	DeviceName string `json:"device_name"`
}

func scanNotification(row pgx.Row) (Notification, error) {
	var n Notification
	err := row.Scan(&n.ID, &n.Seq, &n.Type, &n.Severity, &n.Title, &n.Body,
		&n.EntityType, &n.EntityID, &n.Link, &n.ReadAt, &n.ArchivedAt, &n.CreatedAt)
	return n, err
}

const notifSelect = `SELECT id, seq, type, severity, title, body, entity_type, entity_id, link, read_at, archived_at, created_at
	FROM notifications`

func (s *Service) List(ctx context.Context, f ListFilter) ([]Notification, CursorMeta, error) {
	limit := f.Limit
	if limit < 1 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	var out []Notification
	var meta CursorMeta
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM notifications
			WHERE user_id = $1 AND archived_at IS NULL AND read_at IS NULL`, t.UserID).
			Scan(&meta.UnreadCount); err != nil {
			return err
		}

		args := []any{t.UserID}
		conds := []string{"user_id = $1"}
		if f.Archived {
			conds = append(conds, "archived_at IS NOT NULL")
		} else {
			conds = append(conds, "archived_at IS NULL")
		}
		if f.UnreadOnly {
			conds = append(conds, "read_at IS NULL")
		}
		if f.Cursor != nil {
			args = append(args, *f.Cursor)
			conds = append(conds, fmt.Sprintf("seq < $%d", len(args)))
		}
		args = append(args, limit+1)
		q := notifSelect + ` WHERE ` + strings.Join(conds, " AND ") +
			fmt.Sprintf(` ORDER BY seq DESC LIMIT $%d`, len(args))
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Notification, error) {
			return scanNotification(r)
		})
		if err != nil {
			return err
		}
		if len(items) > limit {
			meta.HasMore = true
			items = items[:limit]
			next := strconv.FormatInt(items[len(items)-1].Seq, 10)
			meta.NextCursor = &next
		}
		if items == nil {
			items = []Notification{}
		}
		out = items
		return nil
	})
	return out, meta, err
}

func (s *Service) UnreadCount(ctx context.Context) (int, error) {
	var count int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*)::int FROM notifications
			WHERE user_id = $1 AND archived_at IS NULL AND read_at IS NULL`,
			rowops.Tenancy(ctx).UserID).Scan(&count)
	})
	return count, err
}

func (s *Service) MarkRead(ctx context.Context, id uuid.UUID) (Notification, error) {
	var out Notification
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		n, err := scanNotification(tx.QueryRow(ctx, `UPDATE notifications
			SET read_at = COALESCE(read_at, now())
			WHERE id = $1 AND user_id = $2
			RETURNING id, seq, type, severity, title, body, entity_type, entity_id, link, read_at, archived_at, created_at`,
			id, rowops.Tenancy(ctx).UserID))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Notification not found.")
		}
		out = n
		return err
	})
	return out, err
}

func (s *Service) Archive(ctx context.Context, id uuid.UUID) (Notification, error) {
	var out Notification
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		n, err := scanNotification(tx.QueryRow(ctx, `UPDATE notifications
			SET archived_at = COALESCE(archived_at, now()),
			    read_at = COALESCE(read_at, now())
			WHERE id = $1 AND user_id = $2
			RETURNING id, seq, type, severity, title, body, entity_type, entity_id, link, read_at, archived_at, created_at`,
			id, rowops.Tenancy(ctx).UserID))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Notification not found.")
		}
		out = n
		return err
	})
	return out, err
}

func (s *Service) MarkAllRead(ctx context.Context) (int, error) {
	var updated int64
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notifications
			SET read_at = now()
			WHERE user_id = $1 AND archived_at IS NULL AND read_at IS NULL`,
			rowops.Tenancy(ctx).UserID)
		if err != nil {
			return err
		}
		updated = tag.RowsAffected()
		return nil
	})
	return int(updated), err
}

func (s *Service) Preferences(ctx context.Context) ([]Preference, error) {
	overrides := map[string]Preference{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT event_type, in_app, push, email
			FROM notification_preferences WHERE user_id = $1`, rowops.Tenancy(ctx).UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Preference
			if err := rows.Scan(&p.EventType, &p.InApp, &p.Push, &p.Email); err != nil {
				return err
			}
			overrides[p.EventType] = p
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return mergePreferences(overrides), nil
}

func mergePreferences(overrides map[string]Preference) []Preference {
	out := make([]Preference, 0, len(KnownEventTypes))
	for _, meta := range KnownEventTypes {
		p := Preference{
			EventType:   meta.Type,
			Label:       meta.Label,
			Description: meta.Description,
			InApp:       meta.DefaultInApp,
			Push:        meta.DefaultPush,
			Email:       meta.DefaultEmail,
		}
		if ov, ok := overrides[meta.Type]; ok {
			p.InApp = ov.InApp
			p.Push = ov.Push
			p.Email = ov.Email
		}
		out = append(out, p)
	}
	return out
}

func (s *Service) UpdatePreferences(ctx context.Context, inputs []PreferenceInput) ([]Preference, error) {
	f := httpx.FieldErrors{}
	for i, in := range inputs {
		if _, ok := knownEventType(in.EventType); !ok {
			f.Add(fmt.Sprintf("preferences[%d].event_type", i), "Unknown notification event type.")
		}
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		for _, in := range inputs {
			if _, err := tx.Exec(ctx, `INSERT INTO notification_preferences
				(tenant_id, user_id, event_type, in_app, push, email, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, now())
				ON CONFLICT (tenant_id, user_id, event_type) DO UPDATE
				SET in_app = EXCLUDED.in_app, push = EXCLUDED.push, email = EXCLUDED.email, updated_at = now()`,
				t.TenantID, t.UserID, in.EventType, in.InApp, in.Push, in.Email); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Preferences(ctx)
}

var validPlatforms = []string{"web", "android", "ios"}

func (s *Service) RegisterDevice(ctx context.Context, in RegisterDeviceInput) (Device, error) {
	f := httpx.FieldErrors{}
	tok := strings.TrimSpace(in.FCMToken)
	if len(tok) < 10 || len(tok) > 512 {
		f.Add("fcm_token", "Provide a valid push token (10–512 characters).")
	}
	plat := strings.TrimSpace(in.Platform)
	if !slices.Contains(validPlatforms, plat) {
		f.Add("platform", "Use web, android, or ios.")
	}
	name := strings.TrimSpace(in.DeviceName)
	if len([]rune(name)) > 120 {
		f.Add("device_name", "Use at most 120 characters.")
	}
	if err := f.Err(); err != nil {
		return Device{}, err
	}

	var out Device
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		id := uuid.Must(uuid.NewV7())
		return tx.QueryRow(ctx, `INSERT INTO notification_devices
			(id, tenant_id, user_id, fcm_token, platform, device_name, session_id, last_seen_at, revoked_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now(), NULL)
			ON CONFLICT (tenant_id, fcm_token) DO UPDATE
			SET user_id = EXCLUDED.user_id,
			    platform = EXCLUDED.platform,
			    device_name = EXCLUDED.device_name,
			    session_id = EXCLUDED.session_id,
			    last_seen_at = now(),
			    revoked_at = NULL
			RETURNING id, platform, device_name, last_seen_at, revoked_at, created_at`,
			id, t.TenantID, t.UserID, tok, plat, name, nullableID(t.SessionID)).
			Scan(&out.ID, &out.Platform, &out.DeviceName, &out.LastSeenAt, &out.RevokedAt, &out.CreatedAt)
	})
	return out, err
}

func nullableID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func (s *Service) RevokeDevice(ctx context.Context, token string) error {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return apperr.NotFound("Device not found.")
	}
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notification_devices
			SET revoked_at = COALESCE(revoked_at, now())
			WHERE fcm_token = $1 AND user_id = $2`, tok, rowops.Tenancy(ctx).UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("Device not found.")
		}
		return nil
	})
}

func (s *Service) ReplaySince(ctx context.Context, lastSeq int64, limit int) ([]events.Event, error) {
	if limit < 1 {
		limit = 200
	}
	var out []events.Event
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		rows, err := tx.Query(ctx, notifSelect+`
			WHERE user_id = $1 AND seq > $2 AND archived_at IS NULL
			ORDER BY seq ASC LIMIT $3`, t.UserID, lastSeq, limit)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Notification, error) {
			return scanNotification(r)
		})
		if err != nil {
			return err
		}
		out = make([]events.Event, len(items))
		for i, n := range items {
			out[i] = events.Event{
				ID:         n.ID,
				Seq:        n.Seq,
				TenantID:   t.TenantID,
				UserID:     t.UserID,
				Type:       n.Type,
				Severity:   n.Severity,
				Title:      n.Title,
				Body:       n.Body,
				EntityType: n.EntityType,
				EntityID:   n.EntityID,
				Link:       n.Link,
				CreatedAt:  n.CreatedAt,
			}
		}
		return nil
	})
	return out, err
}
