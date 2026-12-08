package onboarding

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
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

// Routes registers the wizard. Setting up the business is an owner/admin task.
func (h *Handler) Routes(r chi.Router) {
	r.Route("/onboarding", func(r chi.Router) {
		r.Use(h.require(permissions.TenantSettingsManage))
		r.Get("/", h.state)
		r.Put("/steps/{key}/draft", h.saveDraft)
		r.Post("/steps/{key}/complete", h.complete)
		r.Post("/steps/{key}/skip", h.skip)
		r.Post("/complete", h.launch)
		r.Get("/checklist", h.checklist)
		r.Post("/checklist/dismiss", h.dismiss)
	})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request, v any, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, v)
}

func (h *Handler) state(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.State(r.Context())
	h.reply(w, r, st, err)
}

func (h *Handler) saveDraft(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Data json.RawMessage `json:"data"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	step, err := h.svc.SaveDraft(r.Context(), chi.URLParam(r, "key"), in.Data)
	h.reply(w, r, step, err)
}

func (h *Handler) complete(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.Complete(r.Context(), chi.URLParam(r, "key"))
	h.reply(w, r, st, err)
}

func (h *Handler) skip(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.Skip(r.Context(), chi.URLParam(r, "key"))
	h.reply(w, r, st, err)
}

func (h *Handler) launch(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.Launch(r.Context())
	h.reply(w, r, st, err)
}

func (h *Handler) checklist(w http.ResponseWriter, r *http.Request) {
	c, err := h.svc.Checklist(r.Context())
	h.reply(w, r, c, err)
}

func (h *Handler) dismiss(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DismissChecklist(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
