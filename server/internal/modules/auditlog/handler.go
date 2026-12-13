package auditlog

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

type Handler struct {
	svc     *Service
	log     *slog.Logger
	require func(key string) func(http.Handler) http.Handler
}

func NewHandler(svc *Service, log *slog.Logger, require func(key string) func(http.Handler) http.Handler) *Handler {
	return &Handler{svc: svc, log: log, require: require}
}

func (h *Handler) Routes(r chi.Router) {
	r.With(h.require(permissions.AuditLogView)).Get("/audit-logs", h.list)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	tc, ok := tenancy.From(r.Context())
	if !ok {
		return
	}
	p, f, err := ParseFilter(r)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	items, meta, err := h.svc.List(r.Context(), tc.TenantID, p, f)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}
