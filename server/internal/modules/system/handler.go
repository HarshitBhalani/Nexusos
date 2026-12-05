// Package system exposes liveness, readiness and build information.
package system

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

const checkTimeout = 2 * time.Second

type Info struct {
	Name        string
	Version     string
	Environment string
}

type Handler struct {
	checks []Checker
	info   Info
	log    *slog.Logger
	now    func() time.Time
}

func NewHandler(info Info, log *slog.Logger, checks ...Checker) *Handler {
	return &Handler{checks: checks, info: info, log: log, now: time.Now}
}

// RegisterProbes mounts /healthz and /readyz at the router root.
func (h *Handler) RegisterProbes(r chi.Router) {
	r.Get("/healthz", h.healthz)
	r.Get("/readyz", h.readyz)
}

// RegisterAPI mounts versioned system endpoints under /api/v1.
func (h *Handler) RegisterAPI(r chi.Router) {
	r.Get("/system/info", h.systemInfo)
}

// healthz is liveness: the process is up and serving. It never touches
// dependencies, so a database outage doesn't get the container restarted.
func (h *Handler) healthz(w http.ResponseWriter, _ *http.Request) {
	respond.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyz is readiness: every dependency answers. Failure details are logged;
// the response only says which check failed (no hostnames or error text).
func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	results := make(map[string]string, len(h.checks))
	var mu sync.Mutex
	var wg sync.WaitGroup
	healthy := true

	for _, c := range h.checks {
		wg.Add(1)
		go func(c Checker) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
			defer cancel()
			err := c.Check(ctx)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				healthy = false
				results[c.Name()] = "unavailable"
				h.log.WarnContext(r.Context(), "readiness check failed", "check", c.Name(), "error", err)
				return
			}
			results[c.Name()] = "ok"
		}(c)
	}
	wg.Wait()

	if !healthy {
		respond.Error(w, r, h.log, apperr.New(apperr.KindUnavailable, "SERVICE_UNAVAILABLE",
			"The service is not ready to handle requests.").WithDetails(map[string]any{"checks": results}))
		return
	}
	respond.JSON(w, http.StatusOK, map[string]any{"status": "ready", "checks": results})
}

type infoResponse struct {
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Environment string    `json:"environment"`
	Time        time.Time `json:"time"`
}

func (h *Handler) systemInfo(w http.ResponseWriter, _ *http.Request) {
	respond.JSON(w, http.StatusOK, infoResponse{
		Name:        h.info.Name,
		Version:     h.info.Version,
		Environment: h.info.Environment,
		Time:        h.now().UTC(),
	})
}
