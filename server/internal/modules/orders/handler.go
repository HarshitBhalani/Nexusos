package orders

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

type Handler struct {
	svc        *Service
	log        *slog.Logger
	require    func(key string) func(http.Handler) http.Handler
	idempotent func(http.Handler) http.Handler
}

func NewHandler(svc *Service, log *slog.Logger, require func(key string) func(http.Handler) http.Handler,
	idempotent func(http.Handler) http.Handler) *Handler {
	return &Handler{svc: svc, log: log, require: require, idempotent: idempotent}
}

// Routes registers tenant-scoped routes; the caller applies Authenticate and
// RequireTenant. Guards check the key is held somewhere; the service checks
// it in the order's branch.
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.OrderView)
	manage := h.require(permissions.OrderManage)
	r.With(view).Get("/order-types", h.orderTypes)
	r.With(h.require(permissions.OrderTypeManage)).Post("/order-types", h.createType)
	r.With(h.require(permissions.OrderTypeManage)).Patch("/order-types/{id}", h.updateType)

	r.With(view).Get("/orders", h.orders)
	r.With(manage).Post("/orders", h.create)
	r.With(manage).Post("/orders/quote", h.quote)
	r.With(view).Get("/orders/{id}", h.order)
	r.With(manage).Patch("/orders/{id}", h.update)
	r.With(manage).Delete("/orders/{id}", h.delete)
	r.With(manage).Post("/orders/{id}/confirm", h.confirm)
	r.With(manage).Post("/orders/{id}/start", h.transition((*Service).Start))
	r.With(manage).Post("/orders/{id}/ready", h.transition((*Service).Ready))
	r.With(h.require(permissions.OrderCancel)).Post("/orders/{id}/cancel", h.transition((*Service).Cancel))

	h.quotationRoutes(r)
	h.transferRoutes(r)
	h.dispatchRoutes(r)
	h.deliveryRoutes(r)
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

func pathID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	return id, err == nil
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

func (h *Handler) orderTypes(w http.ResponseWriter, r *http.Request) {
	fl := listq.NewFilters(r)
	all := fl.Bool("include_inactive", false)
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.OrderTypes(r.Context(), all)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) createType(w http.ResponseWriter, r *http.Request) {
	var in OrderTypeInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	t, err := h.svc.CreateOrderType(r.Context(), in)
	reply(h, w, r, http.StatusCreated, t, err)
}

func (h *Handler) updateType(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, apperr.NotFound("Order type not found."))
		return
	}
	var in OrderTypeInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	t, err := h.svc.UpdateOrderType(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, t, err)
}

func (h *Handler) orders(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, OrderListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := OrderFilter{
		Statuses:    fl.Enum("status", Statuses...),
		BranchID:    fl.UUID("branch_id"),
		CustomerID:  fl.UUID("customer_id"),
		OrderTypeID: fl.UUID("order_type_id"),
		Late:        fl.Bool("late", false),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	bad := httpx.FieldErrors{}
	f.From, f.To = dateParam(r, "from", bad), dateParam(r, "to", bad)
	switch v := strings.TrimSpace(r.URL.Query().Get("created_by")); v {
	case "":
	case "me":
		f.CreatedByMe = true
	default:
		bad.Add("created_by", "Use me.")
	}
	if err := bad.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Orders(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) order(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	o, err := h.svc.Order(r.Context(), id)
	reply(h, w, r, http.StatusOK, o, err)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in OrderInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	o, err := h.svc.CreateOrder(r.Context(), in)
	reply(h, w, r, http.StatusCreated, o, err)
}

func (h *Handler) quote(w http.ResponseWriter, r *http.Request) {
	var in OrderInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.svc.Quote(r.Context(), in)
	reply(h, w, r, http.StatusOK, q, err)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	var in OrderPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	o, err := h.svc.UpdateOrder(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, o, err)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	if err := h.svc.DeleteOrder(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	var in ConfirmInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	o, err := h.svc.Confirm(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, o, err)
}

func (h *Handler) transition(fn func(*Service, context.Context, uuid.UUID, TransitionInput) (Order, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			h.fail(w, r, errNotFound())
			return
		}
		var in TransitionInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			h.fail(w, r, err)
			return
		}
		o, err := fn(h.svc, r.Context(), id, in)
		reply(h, w, r, http.StatusOK, o, err)
	}
}
