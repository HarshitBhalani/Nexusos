package orders

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

func (h *Handler) quotationRoutes(r chi.Router) {
	view := h.require(permissions.QuotationView)
	manage := h.require(permissions.QuotationManage)
	approve := h.require(permissions.QuotationApprove)

	r.With(view).Get("/quotations", h.quotations)
	r.With(manage).Post("/quotations", h.createQuotation)
	r.With(manage).Post("/quotations/quote", h.quoteQuotation)
	r.With(view).Get("/quotations/{id}", h.quotation)
	r.With(manage).Patch("/quotations/{id}", h.updateQuotation)
	r.With(manage).Delete("/quotations/{id}", h.deleteQuotation)
	r.With(manage).Post("/quotations/{id}/send", h.sendQuotation)
	r.With(approve).Post("/quotations/{id}/approve", h.quotationTransition((*Service).ApproveQuotation))
	r.With(approve).Post("/quotations/{id}/reject", h.quotationTransition((*Service).RejectQuotation))
	r.With(manage).Post("/quotations/{id}/convert", h.convertQuotation)
}

func (h *Handler) quotations(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, QuotationListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := QuotationFilter{
		Statuses:   fl.Enum("status", QuotationStatuses...),
		BranchID:   fl.UUID("branch_id"),
		CustomerID: fl.UUID("customer_id"),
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
	list, meta, err := h.svc.Quotations(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) quotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errQuotationNotFound())
		return
	}
	q, err := h.svc.Quotation(r.Context(), id)
	reply(h, w, r, http.StatusOK, q, err)
}

func (h *Handler) createQuotation(w http.ResponseWriter, r *http.Request) {
	var in QuotationInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.svc.CreateQuotation(r.Context(), in)
	reply(h, w, r, http.StatusCreated, q, err)
}

func (h *Handler) quoteQuotation(w http.ResponseWriter, r *http.Request) {
	var in QuotationInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.svc.QuoteQuotation(r.Context(), in)
	reply(h, w, r, http.StatusOK, q, err)
}

func (h *Handler) updateQuotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errQuotationNotFound())
		return
	}
	var in QuotationPatch
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.svc.UpdateQuotation(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, q, err)
}

func (h *Handler) deleteQuotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errQuotationNotFound())
		return
	}
	if err := h.svc.DeleteQuotation(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) sendQuotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errQuotationNotFound())
		return
	}
	var in SendQuotationInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.svc.SendQuotation(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, q, err)
}

func (h *Handler) quotationTransition(fn func(*Service, context.Context, uuid.UUID, TransitionInput) (Quotation, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			h.fail(w, r, errQuotationNotFound())
			return
		}
		var in TransitionInput
		if err := httpx.DecodeJSON(r, &in); err != nil {
			h.fail(w, r, err)
			return
		}
		q, err := fn(h.svc, r.Context(), id, in)
		reply(h, w, r, http.StatusOK, q, err)
	}
}

func (h *Handler) convertQuotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errQuotationNotFound())
		return
	}
	var in ConvertQuotationInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	o, err := h.svc.ConvertQuotation(r.Context(), id, in)
	reply(h, w, r, http.StatusCreated, o, err)
}
