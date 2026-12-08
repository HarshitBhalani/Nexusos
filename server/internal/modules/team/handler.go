package team

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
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

// Routes registers team management. GET /roles lives in the org module.
func (h *Handler) Routes(r chi.Router) {
	r.Route("/team", func(r chi.Router) {
		r.With(h.require(permissions.TeamMemberView)).Get("/members", h.members)
		r.With(h.require(permissions.TeamMemberView)).Get("/members/{id}", h.member)
		r.With(h.require(permissions.TeamMemberManage)).Patch("/members/{id}", h.updateMember)
		r.With(h.require(permissions.TeamMemberManage)).Post("/members/{id}/suspend", h.suspend)
		r.With(h.require(permissions.TeamMemberManage)).Post("/members/{id}/activate", h.activate)
		r.With(h.require(permissions.TeamMemberManage)).Post("/members/{id}/remove", h.remove)

		r.With(h.require(permissions.TeamInvitationManage)).Get("/invitations", h.invitations)
		r.With(h.require(permissions.TeamInvitationManage)).Post("/invitations", h.invite)
		r.With(h.require(permissions.TeamInvitationManage)).Post("/invitations/{id}/resend", h.resend)
		r.With(h.require(permissions.TeamInvitationManage)).Post("/invitations/{id}/revoke", h.revoke)
	})
	r.With(h.require(permissions.TeamRoleManage)).Post("/roles", h.createRole)
	r.With(h.require(permissions.TeamRoleManage)).Patch("/roles/{id}", h.updateRole)
	r.With(h.require(permissions.TeamRoleManage)).Delete("/roles/{id}", h.deleteRole)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, status, v)
}

func (h *Handler) members(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Members(r.Context(), r.URL.Query().Get("status"))
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) member(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Member(r.Context(), id)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) updateMember(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in MemberAccessInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.UpdateMemberAccess(r.Context(), id, in)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) suspend(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Suspend(r.Context(), id)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) activate(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Activate(r.Context(), id)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.svc.Remove(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) invitations(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Invitations(r.Context(), r.URL.Query().Get("status"))
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) invite(w http.ResponseWriter, r *http.Request) {
	var in InviteInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Invite(r.Context(), in)
	h.reply(w, r, http.StatusCreated, out, err)
}

func (h *Handler) resend(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Resend(r.Context(), id)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Revoke(r.Context(), id)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) createRole(w http.ResponseWriter, r *http.Request) {
	var in RoleInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.CreateRole(r.Context(), in)
	h.reply(w, r, http.StatusCreated, out, err)
}

func (h *Handler) updateRole(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in RoleInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.UpdateRole(r.Context(), id, in)
	h.reply(w, r, http.StatusOK, out, err)
}

func (h *Handler) deleteRole(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.svc.DeleteRole(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
