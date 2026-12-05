package logger

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestRedactsSensitiveAttributes(t *testing.T) {
	var buf bytes.Buffer
	log := New(&buf, "json", slog.LevelDebug)
	log.Info("login", "email", "a@b.c", "password", "hunter22", "refresh_token", "abc", "Authorization", "Bearer x")

	out := buf.String()
	for _, leaked := range []string{"hunter22", `"abc"`, "Bearer x"} {
		if strings.Contains(out, leaked) {
			t.Errorf("log output leaked %q: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "a@b.c") {
		t.Errorf("non-sensitive attribute missing: %s", out)
	}
}
