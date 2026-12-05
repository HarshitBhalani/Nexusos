package middleware

import (
	"context"
	"net/http"
	"time"
)

// Deadline attaches a deadline to the request context. Handlers and the DB
// layer observe it; the error envelope is written by respond.Error (as a
// TIMEOUT error), so unlike chi's Timeout this never writes a second header.
func Deadline(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
