// Package httpx holds small HTTP helpers shared by handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// DecodeJSON strictly decodes a JSON request body into dst: unknown fields,
// trailing data and non-JSON content types are rejected with 422/415-style
// validation errors; oversized bodies with 413.
func DecodeJSON(r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return apperr.Validation("VALIDATION_FAILED", "Content-Type must be application/json.")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return decodeError(err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return apperr.Validation("VALIDATION_FAILED", "Request body must contain a single JSON object.")
	}
	return nil
}

func decodeError(err error) error {
	var maxErr *http.MaxBytesError
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &maxErr):
		return apperr.New(apperr.KindPayloadTooLarge, "PAYLOAD_TOO_LARGE", "The request body is too large.")
	case errors.Is(err, io.EOF):
		return apperr.Validation("VALIDATION_FAILED", "Request body is required.")
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		return apperr.Validation("VALIDATION_FAILED", "Request body is not valid JSON.")
	case errors.As(err, &typeErr):
		return FieldErrors{typeErr.Field: fmt.Sprintf("must be a %s", typeErr.Type.String())}.Err()
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
		return FieldErrors{field: "is not a recognised field"}.Err()
	default:
		return apperr.Validation("VALIDATION_FAILED", "Request body is invalid.")
	}
}

// FieldErrors collects per-field validation messages.
type FieldErrors map[string]string

// Add records msg for field unless the field already has an error.
func (f FieldErrors) Add(field, msg string) {
	if _, exists := f[field]; !exists {
		f[field] = msg
	}
}

// Err returns a VALIDATION_FAILED error, or nil when there are no errors.
func (f FieldErrors) Err() error {
	if len(f) == 0 {
		return nil
	}
	fields := make(map[string]any, len(f))
	for k, v := range f {
		fields[k] = v
	}
	return apperr.Validation("VALIDATION_FAILED", "Some fields are invalid.").
		WithDetails(map[string]any{"fields": fields})
}

// URLUUID parses a UUID path parameter; invalid IDs are reported as not
// found so callers can't distinguish malformed from missing.
func URLUUID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return uuid.Nil, apperr.NotFound("The requested resource was not found.")
	}
	return id, nil
}
