// Package respond writes the standard NexusOS JSON envelope.
//
//	success: {"success": true, "data": ..., "meta": ...}
//	error:   {"success": false, "error": {"code", "message", "details", "request_id"}}
package respond

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/reqctx"
)

type envelope struct {
	Success bool       `json:"success"`
	Data    any        `json:"data,omitempty"`
	Meta    any        `json:"meta,omitempty"`
	Error   *errorBody `json:"error,omitempty"`
}

type errorBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
	RequestID string         `json:"request_id"`
}

// JSON writes a success envelope.
func JSON(w http.ResponseWriter, status int, data any) {
	write(w, status, envelope{Success: true, Data: data})
}

// JSONWithMeta writes a success envelope with metadata (e.g. pagination).
func JSONWithMeta(w http.ResponseWriter, status int, data, meta any) {
	write(w, status, envelope{Success: true, Data: data, Meta: meta})
}

// Error writes an error envelope. Internal causes are logged, never returned.
func Error(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	ae := apperr.From(err)
	if errors.Is(err, context.DeadlineExceeded) && ae.Kind == apperr.KindInternal {
		ae = apperr.New(apperr.KindTimeout, "TIMEOUT", "The request took too long to complete.").WithCause(err)
	}
	status := apperr.HTTPStatus(ae.Kind)
	requestID := reqctx.RequestID(r.Context())

	if status >= 500 {
		log.ErrorContext(r.Context(), "request failed",
			"request_id", requestID, "code", ae.Code, "status", status, "error", err)
	} else {
		log.DebugContext(r.Context(), "request rejected",
			"request_id", requestID, "code", ae.Code, "status", status)
	}

	if secs, ok := ae.Details["retry_after_seconds"].(int); ok && status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}

	write(w, status, envelope{Error: &errorBody{
		Code:      ae.Code,
		Message:   ae.Message,
		Details:   ae.Details,
		RequestID: requestID,
	}})
}

func write(w http.ResponseWriter, status int, body envelope) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
