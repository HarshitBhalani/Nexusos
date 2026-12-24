package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/events"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// DispatchInput creates an in-app notification (and push if enabled) for explicit recipients.
type DispatchInput struct {
	Recipients   []uuid.UUID
	Type         string
	Severity     string
	Title        string
	Body         string
	EntityType   string
	EntityID     *uuid.UUID
	Link         string
	DedupePrefix string
}

type pushTarget struct {
	DeviceID uuid.UUID
	Token    string
	Title    string
	Body     string
	Data     map[string]string
}

// NotifyUsers inserts notifications for each recipient inside a tenant tx
// (respecting preferences & dedupe_key), fans out live events over Redis Pub/Sub,
// and delivers FCM pushes (revoking invalid tokens).
func (s *Service) NotifyUsers(ctx context.Context, in DispatchInput) ([]events.Event, error) {
	if len(in.Recipients) == 0 || strings.TrimSpace(in.Title) == "" {
		return nil, nil
	}
	sev := strings.TrimSpace(in.Severity)
	switch sev {
	case "info", "success", "warning", "error":
	default:
		sev = "info"
	}

	var published []events.Event
	var pushes []pushTarget

	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		published, pushes, err = s.deliverInTx(ctx, tx, in, sev)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.fanOutAndPush(ctx, published, pushes)
	return published, nil
}

func (s *Service) deliverInTx(ctx context.Context, tx pgx.Tx, in DispatchInput, sev string) ([]events.Event, []pushTarget, error) {
	t := rowops.Tenancy(ctx)
	seen := map[uuid.UUID]bool{}
	recipients := make([]uuid.UUID, 0, len(in.Recipients))
	for _, uid := range in.Recipients {
		if uid != uuid.Nil && !seen[uid] {
			seen[uid] = true
			recipients = append(recipients, uid)
		}
	}
	if len(recipients) == 0 {
		return nil, nil, nil
	}

	defInApp, defPush := true, true
	if meta, ok := knownEventType(in.Type); ok {
		defInApp, defPush = meta.DefaultInApp, meta.DefaultPush
	}

	prefRows, err := tx.Query(ctx, `SELECT user_id, in_app, push FROM notification_preferences
		WHERE user_id = ANY($1) AND event_type = $2`, recipients, in.Type)
	if err != nil {
		return nil, nil, err
	}
	type prefVal struct{ inApp, push bool }
	prefs := make(map[uuid.UUID]prefVal, len(recipients))
	for prefRows.Next() {
		var uid uuid.UUID
		var pv prefVal
		if err := prefRows.Scan(&uid, &pv.inApp, &pv.push); err != nil {
			prefRows.Close()
			return nil, nil, err
		}
		prefs[uid] = pv
	}
	if err := prefRows.Err(); err != nil {
		prefRows.Close()
		return nil, nil, err
	}
	prefRows.Close()

	var evs []events.Event
	var pushUsers []uuid.UUID
	for _, uid := range recipients {
		inApp, wantPush := defInApp, defPush
		if pv, ok := prefs[uid]; ok {
			inApp, wantPush = pv.inApp, pv.push
		}
		if wantPush {
			pushUsers = append(pushUsers, uid)
		}
		if !inApp {
			continue
		}
		var dedupeKey *string
		if in.DedupePrefix != "" {
			dk := in.DedupePrefix
			if len([]rune(dk)) > 160 {
				dk = string([]rune(dk)[:160])
			}
			dedupeKey = &dk
		}
		var n Notification
		err := tx.QueryRow(ctx, `INSERT INTO notifications
			(id, tenant_id, user_id, type, severity, title, body, entity_type, entity_id, link, dedupe_key)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (tenant_id, user_id, dedupe_key) WHERE dedupe_key IS NOT NULL DO NOTHING
			RETURNING id, seq, type, severity, title, body, entity_type, entity_id, link, read_at, archived_at, created_at`,
			uuid.Must(uuid.NewV7()), t.TenantID, uid, in.Type, sev,
			truncateRunes(in.Title, 200), truncateRunes(in.Body, 1000),
			truncateRunes(in.EntityType, 40), in.EntityID, truncateRunes(in.Link, 300), dedupeKey).
			Scan(&n.ID, &n.Seq, &n.Type, &n.Severity, &n.Title, &n.Body,
				&n.EntityType, &n.EntityID, &n.Link, &n.ReadAt, &n.ArchivedAt, &n.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // deduped
		}
		if err != nil {
			return nil, nil, err
		}
		evs = append(evs, events.Event{
			ID:         n.ID,
			Seq:        n.Seq,
			TenantID:   t.TenantID,
			UserID:     uid,
			Type:       n.Type,
			Severity:   n.Severity,
			Title:      n.Title,
			Body:       n.Body,
			EntityType: n.EntityType,
			EntityID:   n.EntityID,
			Link:       n.Link,
			CreatedAt:  n.CreatedAt,
		})
	}

	var pushes []pushTarget
	if len(pushUsers) > 0 {
		devRows, err := tx.Query(ctx, `SELECT id, fcm_token FROM notification_devices
			WHERE user_id = ANY($1) AND revoked_at IS NULL`, pushUsers)
		if err != nil {
			return nil, nil, err
		}
		defer devRows.Close()
		for devRows.Next() {
			var pt pushTarget
			if err := devRows.Scan(&pt.DeviceID, &pt.Token); err != nil {
				return nil, nil, err
			}
			pt.Title = in.Title
			pt.Body = in.Body
			pt.Data = map[string]string{
				"type":        in.Type,
				"entity_type": in.EntityType,
				"link":        in.Link,
			}
			if in.EntityID != nil {
				pt.Data["entity_id"] = in.EntityID.String()
			}
			pushes = append(pushes, pt)
		}
		if err := devRows.Err(); err != nil {
			return nil, nil, err
		}
	}

	return evs, pushes, nil
}

func (s *Service) fanOutAndPush(ctx context.Context, published []events.Event, pushes []pushTarget) {
	if s.bus != nil {
		for _, ev := range published {
			if err := s.bus.Publish(ctx, ev); err != nil && s.log != nil {
				s.log.WarnContext(ctx, "publish realtime event", "error", err, "user_id", ev.UserID)
			}
		}
	}
	if s.push == nil || len(pushes) == 0 {
		return
	}
	var invalidIDs []uuid.UUID
	for _, p := range pushes {
		err := s.push.Send(ctx, PushMessage{
			Token: p.Token,
			Title: p.Title,
			Body:  p.Body,
			Data:  p.Data,
		})
		if err == nil {
			continue
		}
		if errors.Is(err, ErrInvalidPushToken) {
			invalidIDs = append(invalidIDs, p.DeviceID)
		} else if s.log != nil {
			s.log.WarnContext(ctx, "push send failed", "device_id", p.DeviceID, "error", err)
		}
	}
	if len(invalidIDs) > 0 {
		_ = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE notification_devices
				SET revoked_at = COALESCE(revoked_at, now())
				WHERE id = ANY($1)`, invalidIDs)
			return err
		})
	}
}

type outboxRow struct {
	ID            uuid.UUID
	TenantID      *uuid.UUID
	EventType     string
	AggregateType string
	AggregateID   uuid.UUID
	Payload       []byte
}

// DispatchOutbox processes unpublished rows in outbox_events, writes user
// notifications via tenant RLS, publishes SSE events, sends FCM pushes, and marks
// rows published. Returns the number of processed outbox rows.
func (s *Service) DispatchOutbox(ctx context.Context, limit int) (int, error) {
	if s.pool == nil {
		return 0, nil
	}
	if limit < 1 {
		limit = 50
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()

	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `SELECT id, tenant_id, event_type, aggregate_type, aggregate_id, payload
		FROM outbox_events
		WHERE published_at IS NULL AND attempts < 10
		ORDER BY created_at ASC
		LIMIT $1
		FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return 0, err
	}
	var batch []outboxRow
	for rows.Next() {
		var r outboxRow
		if err := rows.Scan(&r.ID, &r.TenantID, &r.EventType, &r.AggregateType, &r.AggregateID, &r.Payload); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	if len(batch) == 0 {
		return 0, tx.Commit(ctx)
	}

	type postCommitWork struct {
		tenantID uuid.UUID
		events   []events.Event
		pushes   []pushTarget
	}
	var toFanOut []postCommitWork
	processed := 0

	for _, r := range batch {
		if r.TenantID == nil || *r.TenantID == uuid.Nil {
			if _, err := tx.Exec(ctx, `UPDATE outbox_events SET published_at = now() WHERE id = $1`, r.ID); err != nil {
				return processed, err
			}
			processed++
			continue
		}

		tctx := tenancy.With(ctx, tenancy.Context{TenantID: *r.TenantID})
		var evs []events.Event
		var pushes []pushTarget
		deliverErr := s.tx.WithTenantTx(tctx, func(ttx pgx.Tx) error {
			in, ok, err := buildOutboxNotification(tctx, ttx, r)
			if err != nil || !ok {
				return err
			}
			evs, pushes, err = s.deliverInTx(tctx, ttx, in, in.Severity)
			return err
		})
		if deliverErr != nil {
			_, _ = tx.Exec(ctx, `UPDATE outbox_events SET attempts = attempts + 1, last_error = $2 WHERE id = $1`,
				r.ID, truncateRunes(deliverErr.Error(), 500))
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox_events SET published_at = now(), last_error = NULL WHERE id = $1`, r.ID); err != nil {
			return processed, err
		}
		toFanOut = append(toFanOut, postCommitWork{tenantID: *r.TenantID, events: evs, pushes: pushes})
		processed++
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}

	for _, w := range toFanOut {
		tctx := tenancy.With(ctx, tenancy.Context{TenantID: w.tenantID})
		s.fanOutAndPush(tctx, w.events, w.pushes)
	}
	return processed, nil
}

func buildOutboxNotification(ctx context.Context, tx pgx.Tx, r outboxRow) (DispatchInput, bool, error) {
	var data map[string]any
	if len(r.Payload) > 0 {
		_ = json.Unmarshal(r.Payload, &data)
	}

	out := DispatchInput{
		Type:         r.EventType,
		Severity:     "info",
		EntityType:   r.AggregateType,
		EntityID:     &r.AggregateID,
		DedupePrefix: "outbox:" + r.ID.String(),
	}

	// Explicit recipient list wins if supplied in the payload.
	if rawList, ok := data["recipient_user_ids"].([]any); ok {
		for _, item := range rawList {
			if s, ok := item.(string); ok {
				if uid, err := uuid.Parse(s); err == nil {
					out.Recipients = append(out.Recipients, uid)
				}
			}
		}
	}

	switch r.EventType {
	case "order_transfer.requested":
		num, _ := data["order_number"].(string)
		out.Title = fmt.Sprintf("Incoming transfer request for %s", fallback(num, "order"))
		out.Body, _ = data["reason"].(string)
		out.Link = "/transfers"
		if len(out.Recipients) == 0 {
			branchID := parseUUIDField(data, "to_branch_id")
			users, err := branchUsersWithPerm(ctx, tx, "orders.order.manage", branchID)
			if err != nil {
				return DispatchInput{}, false, err
			}
			out.Recipients = users
		}
	case "order_transfer.accepted":
		num, _ := data["order_number"].(string)
		out.Severity = "success"
		out.Title = fmt.Sprintf("Transfer accepted for %s", fallback(num, "order"))
		out.Body, _ = data["decision_note"].(string)
		out.Link = "/transfers"
		if len(out.Recipients) == 0 {
			branchID := parseUUIDField(data, "from_branch_id")
			users, err := branchUsersWithPerm(ctx, tx, "orders.order.view", branchID)
			if err != nil {
				return DispatchInput{}, false, err
			}
			out.Recipients = users
		}
	case "order_transfer.rejected", "order_transfer.cancelled":
		num, _ := data["order_number"].(string)
		out.Severity = "warning"
		verb := "rejected"
		if r.EventType == "order_transfer.cancelled" {
			verb = "cancelled"
		}
		out.Title = fmt.Sprintf("Transfer %s for %s", verb, fallback(num, "order"))
		out.Body, _ = data["reason"].(string)
		out.Link = "/transfers"
		if len(out.Recipients) == 0 {
			branchID := parseUUIDField(data, "from_branch_id")
			users, err := branchUsersWithPerm(ctx, tx, "orders.order.view", branchID)
			if err != nil {
				return DispatchInput{}, false, err
			}
			out.Recipients = users
		}
	case "orders.reservation_expired":
		// R1: written by expire_stock_reservations with the order's creator
		// as the recipient.
		num, _ := data["order_number"].(string)
		out.Severity = "warning"
		out.Title = fmt.Sprintf("Stock reservation expired for %s", fallback(num, "an order"))
		out.Body = "The stock held for this order was released to the branch. The order is still open, so check stock before dispatch."
		out.Link = "/orders/" + r.AggregateID.String()
	default:
		if title, ok := data["title"].(string); ok && strings.TrimSpace(title) != "" {
			out.Title = title
			out.Body, _ = data["body"].(string)
			out.Link, _ = data["link"].(string)
			if sev, ok := data["severity"].(string); ok {
				out.Severity = sev
			}
			if len(out.Recipients) == 0 {
				perm, _ := data["permission"].(string)
				if perm != "" {
					users, err := branchUsersWithPerm(ctx, tx, perm, parseUUIDField(data, "branch_id"))
					if err != nil {
						return DispatchInput{}, false, err
					}
					out.Recipients = users
				}
			}
		} else {
			return DispatchInput{}, false, nil
		}
	}

	return out, len(out.Recipients) > 0, nil
}

func branchUsersWithPerm(ctx context.Context, tx pgx.Tx, perm string, branchID *uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT m.user_id
		FROM memberships m
		WHERE m.status = 'active'
		  AND (
		    EXISTS (
		      SELECT 1 FROM membership_roles mr
		      JOIN roles r ON r.tenant_id = mr.tenant_id AND r.id = mr.role_id
		      WHERE mr.membership_id = m.id AND r.is_owner
		    )
		    OR (
		      EXISTS (
		        SELECT 1 FROM membership_roles mr
		        JOIN role_permissions rp ON rp.tenant_id = mr.tenant_id AND rp.role_id = mr.role_id
		        WHERE mr.membership_id = m.id AND rp.permission_key = $1
		      )
		      AND ($2::uuid IS NULL OR m.all_branches OR EXISTS (
		        SELECT 1 FROM membership_branches mb WHERE mb.membership_id = m.id AND mb.branch_id = $2
		      ))
		    )
		  )`, perm, branchID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func parseUUIDField(data map[string]any, key string) *uuid.UUID {
	s, ok := data[key].(string)
	if !ok {
		return nil
	}
	u, err := uuid.Parse(s)
	if err != nil {
		return nil
	}
	return &u
}

func fallback(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen])
}
