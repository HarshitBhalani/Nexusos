package platform

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/modules/auditlog"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

type Handler struct {
	svc     *Service
	log     *slog.Logger
	require func(key string) func(http.Handler) http.Handler
}

func NewHandler(svc *Service, log *slog.Logger, require func(key string) func(http.Handler) http.Handler) *Handler {
	return &Handler{svc: svc, log: log, require: require}
}

// PlatformRoutes registers /platform/* endpoints (runs after Authenticate,
// guarded by live VerifyAdmin — never grants blanket tenant data reads).
func (h *Handler) PlatformRoutes(r chi.Router) {
	r.Group(func(admin chi.Router) {
		admin.Use(h.requireAdmin)
		admin.Get("/platform/tenants", h.listTenants)
		admin.Get("/platform/tenants/{id}", h.getTenant)
		admin.Post("/platform/tenants/{id}/suspend", h.suspendTenant)
		admin.Post("/platform/tenants/{id}/resume", h.resumeTenant)
		admin.Get("/platform/onboarding", h.onboarding)
		admin.Get("/platform/support-access", h.listPlatformSupport)
		admin.Post("/platform/support-access", h.requestSupport)
		admin.Get("/platform/audit-logs", h.platformAuditLogs)
		admin.Get("/platform/tenants/{id}/audit-logs", h.tenantAuditLogs)
		admin.Get("/platform/health", h.health)
	})
}

// Routes registers tenant-side support-access approval/revocation routes
// (runs inside Authenticate + RequireTenant).
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.TenantSettingsView)
	manage := h.require(permissions.TenantSettingsManage)

	r.With(view).Get("/support-access", h.listTenantSupport)
	r.With(manage).Post("/support-access/{id}/approve", h.approveSupport)
	r.With(manage).Post("/support-access/{id}/reject", h.rejectSupport)
	r.With(manage).Post("/support-access/{id}/revoke", h.revokeSupport)
}

func (h *Handler) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := access.PrincipalFrom(r.Context())
		if !ok || p.UserID == uuid.Nil {
			respond.Error(w, r, h.log, apperr.New(apperr.KindAuthentication, "UNAUTHENTICATED", "Sign in to continue."))
			return
		}
		if err := h.svc.VerifyAdmin(r.Context(), p.UserID); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func pathID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	return id, err == nil
}

func (h *Handler) listTenants(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, TenantListSpec)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	statuses := fl.Enum("status", TenantStatuses...)
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	items, meta, err := h.svc.Tenants(r.Context(), p, statuses)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) getTenant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Tenant not found."))
		return
	}
	out, err := h.svc.Tenant(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) suspendTenant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Tenant not found."))
		return
	}
	var in SuspendInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.SuspendTenant(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) resumeTenant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Tenant not found."))
		return
	}
	var in ResumeInput
	if r.ContentLength != 0 {
		if err := httpx.DecodeJSON(r, &in); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
	}
	out, err := h.svc.ResumeTenant(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) onboarding(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, TenantListSpec)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	stalled := fl.Bool("stalled_only", false)
	statuses := fl.Enum("status", TenantStatuses...)
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, meta, err := h.svc.Onboarding(r.Context(), p, stalled, statuses)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, out, meta)
}

func (h *Handler) listPlatformSupport(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, SupportListSpec)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	tenantID := fl.UUID("tenant_id")
	statuses := fl.Enum("status", SupportGrantStatuses...)
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	items, meta, err := h.svc.ListPlatformSupportAccess(r.Context(), p, tenantID, statuses)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) requestSupport(w http.ResponseWriter, r *http.Request) {
	var in RequestSupportInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.RequestSupportAccess(r.Context(), in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusCreated, out)
}

func (h *Handler) platformAuditLogs(w http.ResponseWriter, r *http.Request) {
	p, f, err := auditlog.ParseFilter(r)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	tenantID := fl.UUID("tenant_id")
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	items, meta, err := h.svc.AuditLogs(r.Context(), p, tenantID, f)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) tenantAuditLogs(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Tenant not found."))
		return
	}
	p, f, err := auditlog.ParseFilter(r)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	items, meta, err := h.svc.TenantAuditLogs(r.Context(), tenantID, p, f)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	out := h.svc.Health(r.Context())
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) listTenantSupport(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, SupportListSpec)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	statuses := fl.Enum("status", SupportGrantStatuses...)
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	items, meta, err := h.svc.ListTenantSupportAccess(r.Context(), p, statuses)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) approveSupport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Support access request not found."))
		return
	}
	var in ApproveSupportInput
	if r.ContentLength != 0 {
		if err := httpx.DecodeJSON(r, &in); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
	}
	out, err := h.svc.ApproveSupportAccess(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) rejectSupport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Support access request not found."))
		return
	}
	var in DecisionSupportInput
	if r.ContentLength != 0 {
		if err := httpx.DecodeJSON(r, &in); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
	}
	out, err := h.svc.RejectSupportAccess(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) revokeSupport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, apperr.NotFound("Support access grant not found."))
		return
	}
	var in DecisionSupportInput
	if r.ContentLength != 0 {
		if err := httpx.DecodeJSON(r, &in); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
	}
	out, err := h.svc.RevokeSupportAccess(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}
