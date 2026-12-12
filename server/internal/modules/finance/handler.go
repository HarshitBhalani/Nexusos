package finance

import (
	"log/slog"
	"net/http"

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

func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.FinanceView)
	lock := h.require(permissions.FinancePeriodLock)
	reopen := h.require(permissions.FinancePeriodReopen)
	closeFY := h.require(permissions.FinanceFYClose)

	r.With(view).Get("/financial-years", h.financialYears)
	r.With(lock).Post("/financial-years", h.createFinancialYear)
	r.With(view).Get("/financial-years/{id}", h.financialYear)
	r.With(lock).Patch("/financial-years/{id}", h.updateFinancialYear)
	r.With(lock).Post("/financial-years/{id}/generate-periods", h.generatePeriods)
	r.With(closeFY).Post("/financial-years/{id}/close", h.closeFinancialYear)
	r.With(reopen).Post("/financial-years/{id}/reopen", h.reopenFinancialYear)
	r.With(view).Get("/financial-years/{id}/closing-report", h.closingReport)

	r.With(lock).Post("/periods/{id}/lock", h.lockPeriod)
	r.With(reopen).Post("/periods/{id}/reopen", h.reopenPeriod)
}

func pathID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	return id, err == nil
}

func reply[T any](h *Handler, w http.ResponseWriter, r *http.Request, status int, v T, err error) {
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, status, v)
}

func (h *Handler) financialYears(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, FYListSpec)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	f := FYFilter{Statuses: fl.Enum("status", FYStatuses...)}
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	list, meta, err := h.svc.FinancialYears(r.Context(), p, f)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) financialYear(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errFYNotFound())
		return
	}
	out, err := h.svc.FinancialYearOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) createFinancialYear(w http.ResponseWriter, r *http.Request) {
	var in CreateFYInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.CreateFinancialYear(r.Context(), in)
	reply(h, w, r, http.StatusCreated, out, err)
}

func (h *Handler) updateFinancialYear(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errFYNotFound())
		return
	}
	var in UpdateFYInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.UpdateFinancialYear(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) generatePeriods(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errFYNotFound())
		return
	}
	out, err := h.svc.GeneratePeriods(r.Context(), id)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) closeFinancialYear(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errFYNotFound())
		return
	}
	var in CloseFYInput
	if r.ContentLength > 0 {
		if err := httpx.DecodeJSON(r, &in); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
	}
	out, err := h.svc.CloseFinancialYear(r.Context(), id, in)
	status := http.StatusAccepted
	if err == nil && out.Status == "completed" {
		status = http.StatusOK
	}
	reply(h, w, r, status, out, err)
}

func (h *Handler) reopenFinancialYear(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errFYNotFound())
		return
	}
	var in ReopenFYInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.ReopenFinancialYear(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) closingReport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errFYNotFound())
		return
	}
	out, err := h.svc.ClosingReportOf(r.Context(), id)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) lockPeriod(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errPeriodNotFound())
		return
	}
	var in LockPeriodInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.LockPeriod(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) reopenPeriod(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		respond.Error(w, r, h.log, errPeriodNotFound())
		return
	}
	var in ReopenPeriodInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.ReopenPeriod(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}
