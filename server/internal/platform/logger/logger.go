// Package logger builds the process-wide structured logger.
package logger

import (
	"io"
	"log/slog"
	"strings"
)

// sensitiveKeys are attribute keys whose values are never written to logs (doc 14).
var sensitiveKeys = []string{
	"password", "token", "secret", "authorization", "cookie", "otp", "api_key",
	"phone", "gstin", "tax_id", "pan", "fcm_token",
}

const redacted = "[REDACTED]"

// New returns a JSON or text slog.Logger that redacts sensitive attributes.
func New(w io.Writer, format string, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level, ReplaceAttr: redact}
	var h slog.Handler
	if format == "text" {
		h = slog.NewTextHandler(w, opts)
	} else {
		h = slog.NewJSONHandler(w, opts)
	}
	return slog.New(h)
}

func redact(_ []string, a slog.Attr) slog.Attr {
	key := strings.ToLower(a.Key)
	for _, s := range sensitiveKeys {
		if strings.Contains(key, s) {
			return slog.String(a.Key, redacted)
		}
	}
	return a
}
