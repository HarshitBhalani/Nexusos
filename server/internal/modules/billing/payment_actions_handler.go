package billing

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

func (h *Handler) paymentAndRefundRoutes(r chi.Router) {
	r.With(h.require(permissions.PaymentRecord)).Post("/payments/{id}/allocate", h.allocatePayment)
	r.With(h.require(permissions.PaymentCancel)).Post("/payments/{id}/cancel", h.cancelPayment)
	r.With(h.require(permissions.PaymentReconcile)).Post("/payments/reconcile", h.reconcilePayments)

	r.With(h.require(permissions.PaymentView)).Get("/refunds", h.refunds)
	r.With(h.require(permissions.PaymentView)).Get("/refunds/{id}", h.refund)
	r.With(h.require(permissions.RefundCreate), h.idempotent).Post("/refunds", h.issueRefund)
}

func (h *Handler) allocatePayment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errPaymentNotFound())
		return
	}
	var in AllocatePaymentInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.AllocatePayment(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, p, err)
}

func (h *Handler) cancelPayment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errPaymentNotFound())
		return
	}
	var in CancelPaymentInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.CancelPayment(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, p, err)
}

func (h *Handler) reconcilePayments(w http.ResponseWriter, r *http.Request) {
	var in ReconcilePaymentsInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	res, err := h.svc.ReconcilePayments(r.Context(), in)
	reply(h, w, r, http.StatusOK, res, err)
}

func (h *Handler) issueRefund(w http.ResponseWriter, r *http.Request) {
	var in StandaloneRefundInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	rf, err := h.svc.IssueRefund(r.Context(), in)
	reply(h, w, r, http.StatusCreated, rf, err)
}

func (h *Handler) refunds(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, RefundListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := RefundFilter{
		BranchID:      fl.UUID("branch_id"),
		CustomerID:    fl.UUID("customer_id"),
		PaymentID:     fl.UUID("payment_id"),
		PaymentModeID: fl.UUID("payment_mode_id"),
	}
	if r.URL.Query().Has("standalone") {
		v := fl.Bool("standalone", false)
		f.Standalone = &v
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
	list, meta, err := h.svc.Refunds(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) refund(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errRefundNotFound())
		return
	}
	rf, err := h.svc.RefundOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, rf, err)
}
