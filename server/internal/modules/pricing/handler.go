package pricing

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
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

// Routes registers tenant-scoped routes; the caller applies Authenticate and RequireTenant.
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.PricingView)
	manage := h.require(permissions.PricingManage)

	r.With(view).Get("/price-groups", h.priceGroups)
	r.With(view).Get("/price-groups/{id}", h.priceGroup)
	r.With(manage).Post("/price-groups", h.createPriceGroup)
	r.With(manage).Patch("/price-groups/{id}", h.updatePriceGroup)
	r.With(manage).Post("/price-groups/{id}/archive", h.archive(h.svc.ArchivePriceGroup, true))
	r.With(manage).Post("/price-groups/{id}/restore", h.archive(h.svc.ArchivePriceGroup, false))

	for _, lvl := range []struct {
		path  string
		owner Owner
	}{{"/price-groups/{id}/prices", GroupPrices}, {"/customers/{id}/prices", CustomerPrices}} {
		r.With(view).Get(lvl.path, h.entries(lvl.owner))
		r.With(manage).Post(lvl.path, h.saveEntry(lvl.owner))
		r.With(manage).Put(lvl.path+"/{priceId}", h.saveEntry(lvl.owner))
		r.With(manage).Delete(lvl.path+"/{priceId}", h.deleteEntry(lvl.owner))
	}

	r.With(view).Get("/price-lists", h.priceLists)
	r.With(view).Get("/price-lists/{id}", h.priceList)
	r.With(manage).Post("/price-lists", h.createPriceList)
	r.With(manage).Patch("/price-lists/{id}", h.updatePriceList)
	r.With(manage).Post("/price-lists/{id}/archive", h.archive(h.svc.ArchivePriceList, true))
	r.With(manage).Post("/price-lists/{id}/restore", h.archive(h.svc.ArchivePriceList, false))
	r.With(view).Get("/price-lists/{id}/items", h.listItems)
	r.With(manage).Put("/price-lists/{id}/items", h.upsertListItems)
	r.With(manage).Delete("/price-lists/{id}/items/{itemId}", h.deleteListItem)

	r.With(view).Post("/pricing/resolve", h.resolve)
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

func includeArchived(r *http.Request) (bool, error) {
	f := listq.NewFilters(r)
	v := f.Bool("include_archived", false)
	return v, f.Err()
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

// ───────────────────────────── Price groups ─────────────────────────────

func (h *Handler) priceGroups(w http.ResponseWriter, r *http.Request) {
	inc, err := includeArchived(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.PriceGroups(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) priceGroup(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	g, err := h.svc.PriceGroup(r.Context(), id)
	reply(h, w, r, http.StatusOK, g, err)
}

func (h *Handler) createPriceGroup(w http.ResponseWriter, r *http.Request) {
	var in PriceGroupInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	g, err := h.svc.CreatePriceGroup(r.Context(), in)
	reply(h, w, r, http.StatusCreated, g, err)
}

func (h *Handler) updatePriceGroup(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in PriceGroupPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	g, err := h.svc.UpdatePriceGroup(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, g, err)
}

// ───────────────────────────── Dated prices ─────────────────────────────

func (h *Handler) entries(o Owner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		p, err := listq.Parse(r, EntryListSpec)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		fl := listq.NewFilters(r)
		f := EntryFilter{VariantID: fl.UUID("variant_id"), BranchID: fl.UUID("branch_id")}
		if err := fl.Err(); err != nil {
			h.fail(w, r, err)
			return
		}
		if v := r.URL.Query().Get("active_on"); v != "" {
			fe := httpx.FieldErrors{}
			f.ActiveOn = parseDate(v, "active_on", fe)
			if err := fe.Err(); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		list, meta, err := h.svc.Entries(r.Context(), o, owner, p, f)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		respond.JSONWithMeta(w, http.StatusOK, list, meta)
	}
}

func (h *Handler) saveEntry(o Owner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		var in EntryInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			h.fail(w, r, err)
			return
		}
		if chi.URLParam(r, "priceId") == "" {
			e, err := h.svc.CreateEntry(r.Context(), o, owner, in)
			reply(h, w, r, http.StatusCreated, e, err)
			return
		}
		id, err := httpx.URLUUID(r, "priceId")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		e, err := h.svc.UpdateEntry(r.Context(), o, owner, id, in)
		reply(h, w, r, http.StatusOK, e, err)
	}
}

func (h *Handler) deleteEntry(o Owner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		id, err := httpx.URLUUID(r, "priceId")
		if err == nil {
			err = h.svc.DeleteEntry(r.Context(), o, owner, id)
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ───────────────────────────── Price lists ─────────────────────────────

func (h *Handler) priceLists(w http.ResponseWriter, r *http.Request) {
	inc, err := includeArchived(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.PriceLists(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) priceList(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	l, err := h.svc.PriceList(r.Context(), id)
	reply(h, w, r, http.StatusOK, l, err)
}

func (h *Handler) createPriceList(w http.ResponseWriter, r *http.Request) {
	var in PriceListInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	l, err := h.svc.CreatePriceList(r.Context(), in)
	reply(h, w, r, http.StatusCreated, l, err)
}

func (h *Handler) updatePriceList(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in PriceListPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	l, err := h.svc.UpdatePriceList(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, l, err)
}

func (h *Handler) listItems(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := listq.Parse(r, ListItemSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	items, meta, err := h.svc.ListItems(r.Context(), id, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) upsertListItems(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in ListItemsInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	n, err := h.svc.UpsertListItems(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, map[string]int{"written": n}, err)
}

func (h *Handler) deleteListItem(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	item, err := httpx.URLUUID(r, "itemId")
	if err == nil {
		err = h.svc.DeleteListItem(r.Context(), id, item)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ───────────────────────────── Resolve ─────────────────────────────

func (h *Handler) resolve(w http.ResponseWriter, r *http.Request) {
	var in ResolveInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	a, _ := access.From(r.Context())
	if in.BranchID != uuid.Nil && !a.Perms.CanAccessBranch(in.BranchID.String()) {
		h.fail(w, r, apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to this branch."))
		return
	}
	res, err := h.svc.Resolve(r.Context(), in)
	reply(h, w, r, http.StatusOK, res, err)
}
