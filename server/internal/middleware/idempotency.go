package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

// Idempotency makes a POST safe to retry (doc 02 §3). The first request
// with a given Idempotency-Key runs; retries with the same key and body get
// the stored response; the same key with a different body is rejected.
// Keys are scoped to the caller (tenant + user, or anonymous).
//
// Responses with status >= 500 or 429 are not stored, so the client can retry.
// Set-Cookie headers are not replayed: don't use this on endpoints that
// issue cookies.
func Idempotency(pool *pgxpool.Pool, ttl time.Duration, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("Idempotency-Key")
			if len(key) < 8 || len(key) > 128 {
				respond.Error(w, r, log, apperr.Validation("IDEMPOTENCY_KEY_REQUIRED",
					"Send an Idempotency-Key header of 8–128 characters."))
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				var mbe *http.MaxBytesError
				if errors.As(err, &mbe) {
					respond.Error(w, r, log, apperr.New(apperr.KindPayloadTooLarge, "PAYLOAD_TOO_LARGE", "The request body is too large."))
					return
				}
				respond.Error(w, r, log, apperr.Validation("INVALID_BODY", "The request body could not be read."))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			h := sha256.New()
			h.Write([]byte(r.Method + " " + r.URL.Path + "\n"))
			h.Write(body)
			hash := h.Sum(nil)

			var tenantID, userID *uuid.UUID
			if p, ok := access.PrincipalFrom(r.Context()); ok {
				userID = &p.UserID
				if p.TenantID != uuid.Nil {
					tenantID = &p.TenantID
				}
			}

			ctx := r.Context()
			rec, err := claim(ctx, pool, tenantID, userID, key, r.URL.Path, hash, ttl)
			if err != nil {
				respond.Error(w, r, log, err)
				return
			}
			if rec.replay {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Idempotent-Replayed", "true")
				w.WriteHeader(rec.status)
				_, _ = w.Write(rec.body)
				return
			}

			cw := &captureWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(cw, r)

			// Use a fresh context: the request context may be cancelled.
			saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			err = withKeyScope(saveCtx, pool, tenantID, userID, func(tx pgx.Tx) error {
				var err error
				if cw.status >= 500 || cw.status == http.StatusTooManyRequests {
					_, err = tx.Exec(saveCtx, `DELETE FROM idempotency_keys WHERE id = $1`, rec.id)
				} else {
					_, err = tx.Exec(saveCtx, `UPDATE idempotency_keys SET status = 'completed', response_status = $2,
						response_body = $3 WHERE id = $1`, rec.id, cw.status, cw.buf.Bytes())
				}
				return err
			})
			if err != nil {
				log.ErrorContext(ctx, "idempotency: save result", "error", err)
			}
		})
	}
}

type claimResult struct {
	id     uuid.UUID
	replay bool
	status int
	body   []byte
}

// withKeyScope runs fn in a transaction scoped to the key's tenant and user,
// the only scope idempotency_keys rows are visible in (RLS).
func withKeyScope(ctx context.Context, pool *pgxpool.Pool, tenantID, userID *uuid.UUID, fn func(pgx.Tx) error) error {
	var tid, uid uuid.UUID
	if tenantID != nil {
		tid = *tenantID
	}
	if userID != nil {
		uid = *userID
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := database.SetScope(ctx, tx, tid, uid); err != nil {
			return err
		}
		return fn(tx)
	})
}

func claim(ctx context.Context, pool *pgxpool.Pool, tenantID, userID *uuid.UUID, key, route string, hash []byte, ttl time.Duration) (claimResult, error) {
	var out claimResult
	err := withKeyScope(ctx, pool, tenantID, userID, func(tx pgx.Tx) error {
		var err error
		out, err = claimTx(ctx, tx, tenantID, userID, key, route, hash, ttl)
		return err
	})
	return out, err
}

func claimTx(ctx context.Context, tx pgx.Tx, tenantID, userID *uuid.UUID, key, route string, hash []byte, ttl time.Duration) (claimResult, error) {
	for attempt := 0; attempt < 2; attempt++ {
		id := uuid.Must(uuid.NewV7())
		tag, err := tx.Exec(ctx, `
			INSERT INTO idempotency_keys (id, tenant_id, user_id, idem_key, route, request_hash, status, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'in_progress', $7)
			ON CONFLICT ON CONSTRAINT idempotency_keys_scope_uq DO NOTHING`,
			id, tenantID, userID, key, route, hash, time.Now().Add(ttl))
		if err != nil {
			return claimResult{}, err
		}
		if tag.RowsAffected() == 1 {
			return claimResult{id: id}, nil
		}

		var (
			existingID     uuid.UUID
			existingRoute  string
			existingHash   []byte
			status         string
			responseStatus *int
			body           []byte
			expiresAt      time.Time
		)
		err = tx.QueryRow(ctx, `
			SELECT id, route, request_hash, status, response_status, response_body, expires_at
			FROM idempotency_keys
			WHERE tenant_id IS NOT DISTINCT FROM $1 AND user_id IS NOT DISTINCT FROM $2 AND idem_key = $3`,
			tenantID, userID, key).Scan(&existingID, &existingRoute, &existingHash, &status, &responseStatus, &body, &expiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // removed in between (failed first attempt); claim again
		}
		if err != nil {
			return claimResult{}, err
		}
		if time.Now().After(expiresAt) {
			if _, err := tx.Exec(ctx, `DELETE FROM idempotency_keys WHERE id = $1`, existingID); err != nil {
				return claimResult{}, err
			}
			continue
		}
		if existingRoute != route || !bytes.Equal(existingHash, hash) {
			return claimResult{}, apperr.Validation("IDEMPOTENCY_KEY_REUSED",
				"This Idempotency-Key was already used for a different request.")
		}
		if status != "completed" || responseStatus == nil {
			return claimResult{}, apperr.Conflict("IDEMPOTENCY_IN_PROGRESS",
				"The original request is still being processed. Retry shortly.")
		}
		return claimResult{replay: true, status: *responseStatus, body: body}, nil
	}
	return claimResult{}, apperr.Conflict("IDEMPOTENCY_IN_PROGRESS", "The original request is still being processed. Retry shortly.")
}

type captureWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	buf         bytes.Buffer
}

func (c *captureWriter) WriteHeader(status int) {
	if !c.wroteHeader {
		c.status, c.wroteHeader = status, true
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	c.buf.Write(b)
	return c.ResponseWriter.Write(b)
}
