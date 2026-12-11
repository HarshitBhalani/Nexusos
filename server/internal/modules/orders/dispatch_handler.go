package orders

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

func (h *Handler) dispatchRoutes(r chi.Router) {
	view := h.require(permissions.OrderView)
	dispatch := h.require(permissions.OrderDispatch)

	r.With(view).Get("/dispatches", h.dispatches)
	r.With(dispatch, h.idempotent).Post("/dispatches", h.createDispatch)
	r.With(view).Get("/dispatches/{id}", h.dispatch)
	r.With(dispatch).Post("/dispatches/{id}/deliver", h.deliverDispatch)

	r.With(dispatch, h.idempotent).Post("/orders/{id}/handover", h.handoverOrder)
	r.With(h.require(permissions.OrderSupplyUncertain)).Post("/orders/{id}/supply-status", h.setSupplyStatus)
	r.With(h.require(permissions.InvoiceCreateEarly), h.idempotent).Post("/invoices/early", h.earlyInvoice)
}

func (h *Handler) dispatches(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, DispatchListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := DispatchFilter{
		BranchID:       fl.UUID("branch_id"),
		CustomerID:     fl.UUID("customer_id"),
		OrderID:        fl.UUID("order_id"),
		SupplyStatuses: fl.Enum("supply_status", DispatchSupplyStatuses...),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	bad := httpx.FieldErrors{}
	f.From, f.To = dateParam(r, "from", bad), dateParam(r, "to", bad)
	if err := bad.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Dispatches(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errDispatchNotFound())
		return
	}
	d, err := h.svc.Dispatch(r.Context(), id)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) createDispatch(w http.ResponseWriter, r *http.Request) {
	var in DispatchInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.CreateDispatch(r.Context(), in)
	reply(h, w, r, http.StatusCreated, d, err)
}

func (h *Handler) deliverDispatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errDispatchNotFound())
		return
	}
	var in DeliverInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.DeliverDispatch(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) handoverOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	var in HandoverInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	o, err := h.svc.HandoverOrder(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, o, err)
}

func (h *Handler) setSupplyStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	var in SupplyStatusInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	o, err := h.svc.SetSupplyStatus(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, o, err)
}

func (h *Handler) earlyInvoice(w http.ResponseWriter, r *http.Request) {
	var in EarlyInvoiceInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	inv, err := h.svc.CreateEarlyInvoice(r.Context(), in)
	reply(h, w, r, http.StatusCreated, inv, err)
}
