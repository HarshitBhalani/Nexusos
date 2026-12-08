package identity

import (
	"context"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

// Guided tours (Phase 4E): per user and tenant, which tours were finished or
// dismissed so each is offered once. The web app owns tour content and keys;
// the server checks shape only, like table preferences.

var tourKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// TourStatus values a tour can end in.
const (
	TourCompleted = "completed"
	TourDismissed = "dismissed"
)

type TourState struct {
	Key       string    `json:"key"`
	Status    string    `json:"status"`
	UpdatedAt time.Time `json:"updated_at"`
}

func errNoTour() error { return apperr.NotFound("No such tour.") }

// Tours lists the tours the caller has finished or dismissed in this tenant.
func (s *Service) Tours(ctx context.Context) ([]TourState, error) {
	out := []TourState{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT tour_key, status, updated_at FROM user_tours
			WHERE tenant_id = app_current_tenant() AND user_id = $1 ORDER BY tour_key`, userOf(ctx))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t TourState
			if err := rows.Scan(&t.Key, &t.Status, &t.UpdatedAt); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}

// SaveTour records how the caller left a tour. Finishing a tour that was
// dismissed (replayed later) overwrites the earlier outcome.
func (s *Service) SaveTour(ctx context.Context, key, status string) (TourState, error) {
	if !tourKeyPattern.MatchString(key) {
		return TourState{}, errNoTour()
	}
	if status != TourCompleted && status != TourDismissed {
		f := httpx.FieldErrors{}
		f.Add("status", "Use completed or dismissed.")
		return TourState{}, f.Err()
	}
	t := TourState{Key: key, Status: status}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO user_tours (tenant_id, user_id, tour_key, status)
			VALUES (app_current_tenant(), $1, $2, $3)
			ON CONFLICT (tenant_id, user_id, tour_key) DO UPDATE SET status = EXCLUDED.status
			RETURNING updated_at`, userOf(ctx), key, status).Scan(&t.UpdatedAt)
	})
	return t, err
}
