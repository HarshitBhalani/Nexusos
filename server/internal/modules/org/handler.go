package org

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

type Handler struct {
	svc *Service
	log *slog.Logger
	// Require returns a middleware enforcing one permission.
	require func(key string) func(http.Handler) http.Handler
}

func NewHandler(svc *Service, log *slog.Logger, require func(key string) func(http.Handler) http.Handler) *Handler {
	return &Handler{svc: svc, log: log, require: require}
}

// Routes registers tenant-scoped routes; the caller applies Authenticate and
// RequireTenant.
func (h *Handler) Routes(r chi.Router) {
	r.With(h.require(permissions.TenantSettingsView)).Get("/tenant", h.tenant)
	r.With(h.require(permissions.TenantSettingsManage)).Patch("/tenant", h.updateTenant)

	r.With(h.require(permissions.OrgEntityView)).Get("/business-entities", h.entities)
	r.With(h.require(permissions.OrgEntityManage)).Post("/business-entities", h.createEntity)
	r.With(h.require(permissions.OrgEntityManage)).Patch("/business-entities/{id}", h.updateEntity)

	r.With(h.require(permissions.OrgBranchView)).Get("/branches", h.branches)
	r.With(h.require(permissions.OrgBranchManage)).Post("/branches", h.createBranch)
	r.With(h.require(permissions.OrgBranchManage)).Patch("/branches/{id}", h.updateBranch)

	r.With(h.require(permissions.TeamRoleView)).Get("/roles", h.roles)
	r.With(h.require(permissions.TeamRoleView)).Get("/permissions/catalogue", h.catalogue)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

func (h *Handler) tenant(w http.ResponseWriter, r *http.Request) {
	t, err := h.svc.Tenant(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, t)
}

func (h *Handler) entities(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Entities(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, list)
}

func (h *Handler) createEntity(w http.ResponseWriter, r *http.Request) {
	var in EntityInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	if in.Version != nil {
		f := httpx.FieldErrors{}
		f.Add("version", "Don't send a version when creating.")
		h.fail(w, r, f.Err())
		return
	}
	e, err := h.svc.CreateEntity(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusCreated, e)
}

func (h *Handler) updateEntity(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in EntityInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	e, err := h.svc.UpdateEntity(r.Context(), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, e)
}

func (h *Handler) branches(w http.ResponseWriter, r *http.Request) {
	a, _ := access.From(r.Context())
	list, err := h.svc.Branches(r.Context(), a.Perms.AllBranches(), a.Perms.BranchIDs())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, list)
}

func (h *Handler) createBranch(w http.ResponseWriter, r *http.Request) {
	var in BranchInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	if in.Version != nil {
		f := httpx.FieldErrors{}
		f.Add("version", "Don't send a version when creating.")
		h.fail(w, r, f.Err())
		return
	}
	b, err := h.svc.CreateBranch(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusCreated, b)
}

func (h *Handler) updateBranch(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	a, _ := access.From(r.Context())
	if !a.Perms.CanAccessBranch(id.String()) {
		h.fail(w, r, apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to this branch."))
		return
	}
	var in BranchInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	b, err := h.svc.UpdateBranch(r.Context(), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, b)
}

func (h *Handler) roles(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Roles(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, list)
}

type permissionDef struct {
	Key          string `json:"key"`
	Module       string `json:"module"`
	Description  string `json:"description"`
	BranchScoped bool   `json:"branch_scoped"`
	Sensitive    bool   `json:"sensitive"`
}

func (h *Handler) catalogue(w http.ResponseWriter, r *http.Request) {
	all := permissions.All()
	out := make([]permissionDef, 0, len(all))
	for _, p := range all {
		out = append(out, permissionDef{Key: p.Key, Module: p.Module, Description: p.Description,
			BranchScoped: p.BranchScoped, Sensitive: p.Sensitive})
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) updateTenant(w http.ResponseWriter, r *http.Request) {
	var in TenantPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	t, err := h.svc.UpdateTenant(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, t)
}
