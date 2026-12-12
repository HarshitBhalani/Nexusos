package billing

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

func (h *Handler) draftAndCancellationRoutes(r chi.Router) {
	invManage := h.require(permissions.InvoiceManage)
	invCancel := h.require(permissions.InvoiceCancel)
	invReview := h.require(permissions.InvoiceReview)
	invView := h.require(permissions.InvoiceView)

	r.With(invManage).Post("/invoices", h.createDraftInvoice)
	r.With(invManage).Patch("/invoices/{id}", h.updateDraftInvoice)
	r.With(invManage, h.idempotent).Post("/invoices/{id}/finalise", h.finaliseInvoice)
	r.With(invManage).Post("/invoices/{id}/discard", h.discardInvoice)
	r.With(invCancel).Post("/invoices/{id}/cancel", h.requestCancellation)

	r.With(invView).Get("/invoice-cancellations", h.cancellations)
	r.With(invView).Get("/invoice-cancellations/{id}", h.cancellation)
	r.With(invReview).Post("/invoice-cancellations/{id}/review", h.reviewCancellation)
	r.With(invCancel).Post("/invoice-cancellations/{id}/approve", h.cancellationDecision((*Service).ApproveCancellation))
	r.With(invCancel).Post("/invoice-cancellations/{id}/reject", h.cancellationDecision((*Service).RejectCancellation))
}

func (h *Handler) createDraftInvoice(w http.ResponseWriter, r *http.Request) {
	var in DraftInvoiceInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.CreateDraftInvoice(r.Context(), in)
	reply(h, w, r, http.StatusCreated, d, err)
}

func (h *Handler) updateDraftInvoice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	var in DraftInvoicePatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.UpdateDraftInvoice(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) finaliseInvoice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	var in FinaliseInvoiceInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.FinaliseInvoice(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) discardInvoice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	var in DiscardInvoiceInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.DiscardInvoice(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) requestCancellation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	var in CancelInvoiceRequestInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.RequestCancellation(r.Context(), id, in)
	reply(h, w, r, http.StatusCreated, c, err)
}

func (h *Handler) cancellations(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, CancellationListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := CancellationFilter{
		BranchID:  fl.UUID("branch_id"),
		InvoiceID: fl.UUID("invoice_id"),
		Statuses:  fl.Enum("status", CancellationStatuses...),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Cancellations(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) cancellation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errCancellationNotFound())
		return
	}
	c, err := h.svc.CancellationOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) reviewCancellation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errCancellationNotFound())
		return
	}
	var in ReviewCancellationInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.ReviewCancellation(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) cancellationDecision(fn func(*Service, context.Context, uuid.UUID, DecisionCancellationInput) (InvoiceCancellation, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			h.fail(w, r, errCancellationNotFound())
			return
		}
		var in DecisionCancellationInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			h.fail(w, r, err)
			return
		}
		c, err := fn(h.svc, r.Context(), id, in)
		reply(h, w, r, http.StatusOK, c, err)
	}
}
