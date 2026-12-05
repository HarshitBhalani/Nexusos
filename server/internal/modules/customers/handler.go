package customers

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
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

// Routes registers tenant-scoped routes; the caller applies Authenticate and RequireTenant.
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.CustomerView)
	create := h.require(permissions.CustomerCreate)
	edit := h.require(permissions.CustomerEdit)
	approve := h.require(permissions.CustomerApprove)
	groups := h.require(permissions.CustomerGroupManage)

	r.With(view).Get("/customer-groups", h.groups)
	r.With(view).Get("/customer-groups/{id}", h.group)
	r.With(groups).Post("/customer-groups", h.createGroup)
	r.With(groups).Patch("/customer-groups/{id}", h.updateGroup)
	r.With(groups).Post("/customer-groups/{id}/archive", h.archive(h.svc.ArchiveGroup, true))
	r.With(groups).Post("/customer-groups/{id}/restore", h.archive(h.svc.ArchiveGroup, false))

	r.With(view).Get("/customers", h.list)
	r.With(view).Get("/customers/{id}", h.get)
	r.With(create).Post("/customers", h.create)
	r.With(edit).Patch("/customers/{id}", h.update)
	r.With(approve).Post("/customers/{id}/approve", h.review(true))
	r.With(approve).Post("/customers/{id}/reject", h.review(false))
	r.With(edit).Post("/customers/{id}/archive", h.archive(h.svc.Archive, true))
	r.With(edit).Post("/customers/{id}/restore", h.archive(h.svc.Archive, false))

	r.With(edit).Post("/customers/{id}/contacts", h.saveContact)
	r.With(edit).Put("/customers/{id}/contacts/{childId}", h.saveContact)
	r.With(edit).Delete("/customers/{id}/contacts/{childId}", h.deleteChild(h.svc.DeleteContact))
	r.With(edit).Post("/customers/{id}/addresses", h.saveAddress)
	r.With(edit).Put("/customers/{id}/addresses/{childId}", h.saveAddress)
	r.With(edit).Delete("/customers/{id}/addresses/{childId}", h.deleteChild(h.svc.DeleteAddress))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

func reply[T any](h *Handler, w http.ResponseWriter, r *http.Request, status int, v T, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, status, v)
}

func caller(r *http.Request) Caller {
	a, _ := access.From(r.Context())
	return Caller{CanApprove: a.Perms.Has(permissions.CustomerApprove)}
}

// ids parses {id} and, when present in the route, {childId}.
func ids(r *http.Request) (id uuid.UUID, child *uuid.UUID, err error) {
	if id, err = httpx.URLUUID(r, "id"); err != nil {
		return
	}
	if chi.URLParam(r, "childId") != "" {
		var c uuid.UUID
		if c, err = httpx.URLUUID(r, "childId"); err != nil {
			return
		}
		child = &c
	}
	return
}

func (h *Handler) archive(fn func(ctx context.Context, id uuid.UUID, archive bool) error, archive bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := httpx.URLUUID(r, "id")
		if err == nil {
			err = fn(r.Context(), id, archive)
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ───────────────────────────── Groups ─────────────────────────────

func (h *Handler) groups(w http.ResponseWriter, r *http.Request) {
	f := listq.NewFilters(r)
	inc := f.Bool("include_archived", false)
	if err := f.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.Groups(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) group(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	g, err := h.svc.Group(r.Context(), id)
	reply(h, w, r, http.StatusOK, g, err)
}

func (h *Handler) createGroup(w http.ResponseWriter, r *http.Request) {
	var in GroupInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	g, err := h.svc.CreateGroup(r.Context(), in)
	reply(h, w, r, http.StatusCreated, g, err)
}

func (h *Handler) updateGroup(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in GroupPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	g, err := h.svc.UpdateGroup(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, g, err)
}

// ───────────────────────────── Customers ─────────────────────────────

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, ListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := Filter{
		Type:            fl.Enum("type", "retail", "business"),
		GroupID:         fl.UUID("group_id"),
		PriceGroupID:    fl.UUID("price_group_id"),
		ApprovalStatus:  fl.Enum("approval_status", "pending", "approved", "rejected"),
		GSTRegistration: fl.Enum("gst_registration", "registered", "unregistered", "composition", "sez"),
		Status:          fl.Enum("status", "active", "inactive"),
		IncludeArchived: fl.Bool("include_archived", false),
		ArchivedOnly:    fl.Bool("archived", false),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.List(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.Customer(r.Context(), id)
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in CreateInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.Create(r.Context(), in, caller(r))
	reply(h, w, r, http.StatusCreated, c, err)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in Patch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.Update(r.Context(), id, in, caller(r))
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) review(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		var in ReviewInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			h.fail(w, r, err)
			return
		}
		c, err := h.svc.Review(r.Context(), id, approve, in)
		reply(h, w, r, http.StatusOK, c, err)
	}
}

// ───────────────────────────── Contacts & addresses ─────────────────────────────

func (h *Handler) saveContact(w http.ResponseWriter, r *http.Request) {
	id, child, err := ids(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in ContactInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.SaveContact(r.Context(), id, child, in)
	reply(h, w, r, map[bool]int{true: http.StatusCreated, false: http.StatusOK}[child == nil], c, err)
}

func (h *Handler) saveAddress(w http.ResponseWriter, r *http.Request) {
	id, child, err := ids(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in AddressInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.SaveAddress(r.Context(), id, child, in)
	reply(h, w, r, map[bool]int{true: http.StatusCreated, false: http.StatusOK}[child == nil], c, err)
}

func (h *Handler) deleteChild(fn func(ctx context.Context, customerID, childID uuid.UUID) (Customer, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, child, err := ids(r)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		c, err := fn(r.Context(), id, *child)
		reply(h, w, r, http.StatusOK, c, err)
	}
}
