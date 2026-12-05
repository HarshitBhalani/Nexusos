package taxes

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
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
// RequireTenant. Evaluating tax is part of quoting a sale, so it needs the
// same permission as resolving a price.
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.PricingView)
	r.With(view).Get("/tax/rule-sets", h.ruleSets)
	r.With(view).Post("/tax/evaluate", h.evaluate)
}

func (h *Handler) ruleSets(w http.ResponseWriter, r *http.Request) {
	sets, err := h.svc.RuleSets(r.Context())
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, sets)
}

func (h *Handler) evaluate(w http.ResponseWriter, r *http.Request) {
	var in EvaluateInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	a, _ := access.From(r.Context())
	if in.BranchID != uuid.Nil && !a.Perms.CanAccessBranch(in.BranchID.String()) {
		respond.Error(w, r, h.log, apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to this branch."))
		return
	}
	ev, err := h.svc.Evaluate(r.Context(), in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, ev)
}
