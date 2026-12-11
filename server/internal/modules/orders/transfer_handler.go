package orders

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

func (h *Handler) transferRoutes(r chi.Router) {
	view := h.require(permissions.OrderView)
	transfer := h.require(permissions.OrderTransfer)

	r.With(view).Get("/orders/{id}/transfers", h.orderTransfers)
	r.With(transfer).Post("/orders/{id}/transfers", h.requestTransfer)
	r.With(view).Get("/transfers", h.transfers)
	r.With(view).Get("/transfers/{id}", h.transfer)
	r.With(transfer).Post("/transfers/{id}/accept", h.transferAction((*Service).AcceptTransfer))
	r.With(transfer).Post("/transfers/{id}/reject", h.transferAction((*Service).RejectTransfer))
	r.With(transfer).Post("/transfers/{id}/cancel", h.transferAction((*Service).CancelTransfer))
}

func (h *Handler) orderTransfers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	list, err := h.svc.OrderTransfers(r.Context(), id)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) requestTransfer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errNotFound())
		return
	}
	var in TransferRequestInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	tr, err := h.svc.RequestTransfer(r.Context(), id, in)
	reply(h, w, r, http.StatusCreated, tr, err)
}

func (h *Handler) transfers(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, TransferListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := TransferFilter{
		Statuses: fl.Enum("status", TransferStatuses...),
		OrderID:  fl.UUID("order_id"),
		BranchID: fl.UUID("branch_id"),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	if dir := strings.TrimSpace(r.URL.Query().Get("direction")); dir != "" {
		if !slices.Contains(TransferDirections, dir) {
			h.fail(w, r, httpx.FieldErrors{"direction": "Use incoming or outgoing."}.Err())
			return
		}
		f.Direction = dir
	}
	list, meta, err := h.svc.Transfers(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) transfer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errTransferNotFound())
		return
	}
	tr, err := h.svc.Transfer(r.Context(), id)
	reply(h, w, r, http.StatusOK, tr, err)
}

func (h *Handler) transferAction(fn func(*Service, context.Context, uuid.UUID, TransitionInput) (OrderTransfer, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			h.fail(w, r, errTransferNotFound())
			return
		}
		var in TransitionInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			h.fail(w, r, err)
			return
		}
		tr, err := fn(h.svc, r.Context(), id, in)
		reply(h, w, r, http.StatusOK, tr, err)
	}
}
