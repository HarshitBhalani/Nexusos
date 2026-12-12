package billing

import (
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
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type Handler struct {
	svc     *Service
	log     *slog.Logger
	require func(key string) func(http.Handler) http.Handler
	// idempotent makes a POST safe to retry with the same Idempotency-Key.
	idempotent func(http.Handler) http.Handler
}

func NewHandler(svc *Service, log *slog.Logger, require func(key string) func(http.Handler) http.Handler,
	idempotent func(http.Handler) http.Handler) *Handler {
	return &Handler{svc: svc, log: log, require: require, idempotent: idempotent}
}

// Routes registers tenant-scoped routes; the caller applies Authenticate and
// RequireTenant. Guards check the key is held somewhere; the service checks
// it in the branch concerned.
func (h *Handler) Routes(r chi.Router) {
	// Any member may read the payment modes (the POS and receipt forms need them).
	r.Get("/payment-modes", h.paymentModes)
	r.With(h.require(permissions.PaymentModeManage)).Post("/payment-modes", h.createMode)
	r.With(h.require(permissions.PaymentModeManage)).Patch("/payment-modes/{id}", h.updateMode)

	sell := h.require(permissions.PosSell)
	r.With(sell).Post("/pos/quote", h.quote)
	r.With(sell, h.idempotent).Post("/pos/checkout", h.checkout)

	view := h.require(permissions.InvoiceView)
	r.With(view).Get("/invoices", h.invoices)
	r.With(view).Get("/invoices/{id}", h.invoice)
	r.With(h.require(permissions.CreditNoteCreate), h.idempotent).Post("/invoices/{id}/credit-notes", h.issueCreditNote)
	r.With(view).Get("/credit-notes", h.creditNotes)
	r.With(view).Get("/credit-notes/{id}", h.creditNote)

	r.With(sell).Post("/pos/sessions", h.openSession)
	r.With(sell).Get("/pos/sessions", h.sessions)
	r.With(sell).Get("/pos/sessions/current", h.currentSession)
	r.With(sell).Get("/pos/sessions/{id}", h.session)
	r.With(sell).Post("/pos/sessions/{id}/close", h.closeSession)
	r.With(sell).Get("/pos/counter-board", h.counterBoard)
	r.With(sell).Post("/invoices/{id}/counter-status", h.counterStatus)

	r.With(h.require(permissions.PaymentView)).Get("/payments", h.payments)
	r.With(h.require(permissions.PaymentView)).Get("/payments/{id}", h.payment)
	r.With(h.require(permissions.PaymentRecord), h.idempotent).Post("/payments", h.recordReceipt)

	h.draftAndCancellationRoutes(r)
	h.paymentAndRefundRoutes(r)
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

func (h *Handler) paymentModes(w http.ResponseWriter, r *http.Request) {
	fl := listq.NewFilters(r)
	all := fl.Bool("include_inactive", false)
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.PaymentModes(r.Context(), all)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) createMode(w http.ResponseWriter, r *http.Request) {
	var in PaymentModeInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	m, err := h.svc.CreatePaymentMode(r.Context(), in)
	reply(h, w, r, http.StatusCreated, m, err)
}

func (h *Handler) updateMode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errModeNotFound())
		return
	}
	var in PaymentModeInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	m, err := h.svc.UpdatePaymentMode(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, m, err)
}

func (h *Handler) quote(w http.ResponseWriter, r *http.Request) {
	var in QuoteInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.svc.Quote(r.Context(), in)
	reply(h, w, r, http.StatusOK, q, err)
}

func (h *Handler) checkout(w http.ResponseWriter, r *http.Request) {
	var in CheckoutInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	inv, err := h.svc.Checkout(r.Context(), in)
	reply(h, w, r, http.StatusCreated, inv, err)
}

func (h *Handler) invoices(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, InvoiceListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := InvoiceFilter{
		BranchID:        fl.UUID("branch_id"),
		CustomerID:      fl.UUID("customer_id"),
		DocKinds:        fl.Enum("doc_kind", DocKinds...),
		Statuses:        fl.Enum("status", InvoiceStatuses...),
		PaymentStatuses: fl.Enum("payment_status", PaymentStatuses...),
		Channels:        fl.Enum("channel", Channels...),
		PosSessionID:    fl.UUID("pos_session_id"),
		Overdue:         fl.Bool("overdue", false),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	bad := httpx.FieldErrors{}
	f.From, f.To = dateParam(r, "from", bad), dateParam(r, "to", bad)
	// created_by=me is the caller's own sales history.
	if v := strings.TrimSpace(r.URL.Query().Get("created_by")); v != "" {
		if v == "me" {
			me := rowops.Tenancy(r.Context()).UserID
			f.CreatedBy = &me
		} else if id, err := uuid.Parse(v); err == nil {
			f.CreatedBy = &id
		} else {
			bad.Add("created_by", "Use me or a user ID.")
		}
	}
	if err := bad.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Invoices(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) invoice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	inv, err := h.svc.InvoiceOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, inv, err)
}

func (h *Handler) payments(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, PaymentListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := PaymentFilter{
		BranchID:      fl.UUID("branch_id"),
		CustomerID:    fl.UUID("customer_id"),
		PaymentModeID: fl.UUID("payment_mode_id"),
		Sources:       fl.Enum("source", PaymentSources...),
		Statuses:      fl.Enum("status", ReceiptStatuses...),
		Unallocated:   fl.Bool("unallocated", false),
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
	list, meta, err := h.svc.Payments(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) payment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errPaymentNotFound())
		return
	}
	p, err := h.svc.PaymentOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, p, err)
}

func (h *Handler) recordReceipt(w http.ResponseWriter, r *http.Request) {
	var in ReceiptInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.RecordReceipt(r.Context(), in)
	reply(h, w, r, http.StatusCreated, p, err)
}

func (h *Handler) issueCreditNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	var in CreditNoteInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	n, err := h.svc.IssueCreditNote(r.Context(), id, in)
	reply(h, w, r, http.StatusCreated, n, err)
}

func (h *Handler) creditNotes(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, CreditNoteListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := CreditNoteFilter{BranchID: fl.UUID("branch_id"), CustomerID: fl.UUID("customer_id"), InvoiceID: fl.UUID("invoice_id")}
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
	list, meta, err := h.svc.CreditNotes(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) creditNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errCreditNoteNotFound())
		return
	}
	n, err := h.svc.CreditNoteOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, n, err)
}

func (h *Handler) openSession(w http.ResponseWriter, r *http.Request) {
	var in OpenSessionInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.OpenSession(r.Context(), in)
	reply(h, w, r, http.StatusCreated, d, err)
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, SessionListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := SessionFilter{BranchID: fl.UUID("branch_id"), OpenedBy: fl.UUID("opened_by"), Statuses: fl.Enum("status", "open", "closed")}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Sessions(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) currentSession(w http.ResponseWriter, r *http.Request) {
	fl := listq.NewFilters(r)
	branch := fl.UUID("branch_id")
	if branch == nil {
		h.fail(w, r, rowops.FieldErr("branch_id", "Choose a branch."))
		return
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.CurrentSession(r.Context(), *branch)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) session(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errSessionNotFound())
		return
	}
	d, err := h.svc.SessionOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) closeSession(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errSessionNotFound())
		return
	}
	var in CloseSessionInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	d, err := h.svc.CloseSession(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, d, err)
}

func (h *Handler) counterBoard(w http.ResponseWriter, r *http.Request) {
	fl := listq.NewFilters(r)
	branch := fl.UUID("branch_id")
	if branch == nil {
		h.fail(w, r, rowops.FieldErr("branch_id", "Choose a branch."))
		return
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.CounterBoard(r.Context(), *branch)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) counterStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errInvoiceNotFound())
		return
	}
	var in struct {
		CounterStatus string `json:"counter_status"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.SetCounterStatus(r.Context(), id, in.CounterStatus)
	reply(h, w, r, http.StatusOK, c, err)
}
