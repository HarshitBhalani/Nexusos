package system

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func newRouter(checks ...Checker) http.Handler {
	h := NewHandler(Info{Name: "NexusOS", Version: "test", Environment: "test"},
		slog.New(slog.NewTextHandler(io.Discard, nil)), checks...)
	r := chi.NewRouter()
	h.RegisterProbes(r)
	r.Route("/api/v1", h.RegisterAPI)
	return r
}

func ok(name string) Checker {
	return CheckFunc{CheckName: name, Fn: func(context.Context) error { return nil }}
}

func failing(name string) Checker {
	return CheckFunc{CheckName: name, Fn: func(context.Context) error {
		return errors.New("dial tcp 10.0.0.5:5432: connection refused")
	}}
}

func get(t *testing.T, h http.Handler, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON from %s: %v (%s)", path, err, rec.Body)
	}
	return rec, body
}

func TestHealthzIgnoresDependencies(t *testing.T) {
	rec, body := get(t, newRouter(failing("postgres")), "/healthz")
	if rec.Code != http.StatusOK || body["success"] != true {
		t.Errorf("got %d %v", rec.Code, body)
	}
}

func TestReadyzAllHealthy(t *testing.T) {
	rec, body := get(t, newRouter(ok("postgres"), ok("redis")), "/readyz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	data := body["data"].(map[string]any)
	checks := data["checks"].(map[string]any)
	if checks["postgres"] != "ok" || checks["redis"] != "ok" {
		t.Errorf("unexpected checks: %v", checks)
	}
}

func TestReadyzFailureHidesInternals(t *testing.T) {
	rec, body := get(t, newRouter(ok("redis"), failing("postgres")), "/readyz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Errorf("internal error leaked: %s", rec.Body)
	}
	errBody := body["error"].(map[string]any)
	if errBody["code"] != "SERVICE_UNAVAILABLE" {
		t.Errorf("code = %v", errBody["code"])
	}
	checks := errBody["details"].(map[string]any)["checks"].(map[string]any)
	if checks["postgres"] != "unavailable" || checks["redis"] != "ok" {
		t.Errorf("unexpected checks: %v", checks)
	}
}

func TestSystemInfo(t *testing.T) {
	rec, body := get(t, newRouter(), "/api/v1/system/info")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	data := body["data"].(map[string]any)
	if data["name"] != "NexusOS" || data["version"] != "test" || data["environment"] != "test" || data["time"] == "" {
		t.Errorf("unexpected data: %v", data)
	}
}
