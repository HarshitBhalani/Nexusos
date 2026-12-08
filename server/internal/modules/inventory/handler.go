package inventory

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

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

// Routes registers tenant-scoped routes; the caller applies Authenticate and
// RequireTenant. Route guards check the key is held somewhere; the service
// checks it in the branch concerned.
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.StockView)
	manage := h.require(permissions.StockDocManage)
	post := h.require(permissions.StockDocPost)

	r.With(view).Get("/inventory/stock", h.stock)
	r.With(view).Get("/inventory/variants/{id}/stock", h.variantStock)
	r.With(view).Get("/inventory/movements", h.movements)
	r.With(h.require(permissions.StockReorderEdit)).Put("/inventory/reorder-levels", h.reorderLevels)

	r.With(view).Get("/stock-documents", h.documents)
	r.With(manage).Post("/stock-documents", h.createDocument)
	r.With(view).Get("/stock-documents/{id}", h.document)
	r.With(manage).Patch("/stock-documents/{id}", h.updateDocument)
	r.With(manage).Delete("/stock-documents/{id}", h.deleteDocument)
	r.With(post).Post("/stock-documents/{id}/post", h.withPostInput(h.svc.Post))
	r.With(post).Post("/stock-documents/{id}/dispatch", h.withPostInput(h.svc.Dispatch))
	r.With(h.require(permissions.StockReceive)).Post("/stock-documents/{id}/receive", h.action(h.svc.Receive))
	r.With(manage).Post("/stock-documents/{id}/submit", h.action(h.svc.Submit))
	r.With(manage).Post("/stock-documents/{id}/cancel", h.action(h.svc.Cancel))
	r.With(post).Post("/stock-documents/{id}/fulfil", h.fulfil)
	r.With(post).Post("/stock-documents/{id}/reject", h.reject)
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

func requiredBranch(fl *listq.Filters, f httpx.FieldErrors) uuid.UUID {
	id := fl.UUID("branch_id")
	if id == nil {
		f.Add("branch_id", "Choose a branch.")
		return uuid.Nil
	}
	return *id
}

func dateParam(r *http.Request, name string, f httpx.FieldErrors) *time.Time {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		return nil
	}
	d, err := time.Parse(dateLayout, v)
	if err != nil {
		f.Add(name, "Use a date like 2026-04-01.")
		return nil
	}
	return &d
}

func (h *Handler) stock(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, StockListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl, f := listq.NewFilters(r), httpx.FieldErrors{}
	filter := StockFilter{
		BranchID:   requiredBranch(fl, f),
		CategoryID: fl.UUID("category_id"),
		LowStock:   fl.Bool("low_stock", false),
		InStock:    fl.Bool("in_stock", false),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := f.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Stock(r.Context(), p, filter)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) variantStock(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.VariantStock(r.Context(), id)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) movements(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, MovementListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl, f := listq.NewFilters(r), httpx.FieldErrors{}
	filter := MovementFilter{
		BranchID:  requiredBranch(fl, f),
		VariantID: fl.UUID("variant_id"),
		Types:     fl.Enum("type", MovementTypes...),
		From:      dateParam(r, "from", f),
		To:        dateParam(r, "to", f),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := f.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Movements(r.Context(), p, filter)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) reorderLevels(w http.ResponseWriter, r *http.Request) {
	var in ReorderInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.svc.SetReorderLevels(r.Context(), in); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) documents(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, DocumentListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	filter := DocumentFilter{
		Types:    fl.Enum("type", DocTypes...),
		Statuses: fl.Enum("status", DocStatuses...),
		BranchID: fl.UUID("branch_id"),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Documents(r.Context(), p, filter)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) createDocument(w http.ResponseWriter, r *http.Request) {
	var in DocumentInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.CreateDocument(r.Context(), in)
	reply(h, w, r, http.StatusCreated, d, err)
}

func (h *Handler) document(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.Document(r.Context(), id)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) updateDocument(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in DocumentPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.UpdateDocument(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) deleteDocument(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err == nil {
		err = h.svc.DeleteDocument(r.Context(), id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) withPostInput(fn func(ctx context.Context, id uuid.UUID, in PostInput) (Document, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		var in PostInput
		if r.ContentLength != 0 {
			if err := httpx.DecodeJSON(r, &in); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		d, err := fn(r.Context(), id, in)
		reply(h, w, r, http.StatusOK, d, err)
	}
}

func (h *Handler) action(fn func(ctx context.Context, id uuid.UUID) (Document, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		d, err := fn(r.Context(), id)
		reply(h, w, r, http.StatusOK, d, err)
	}
}

func (h *Handler) fulfil(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.Fulfil(r.Context(), id)
	reply(h, w, r, http.StatusCreated, d, err)
}

func (h *Handler) reject(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in DecisionInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.Reject(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}
