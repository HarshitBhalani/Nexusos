package search

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) Routes(r chi.Router) {
	r.Get("/search", h.search)
	r.Get("/search/recent", h.recent)
	r.Post("/search/recent", h.addRecent)
	r.Delete("/search/recent", h.clearRecent)
	r.Delete("/search/recent/{id}", h.deleteRecent)
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var limit int
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			respond.Error(w, r, h.log, rowops.FieldErr("limit", "Invalid limit."))
			return
		}
		limit = n
	}
	res, err := h.svc.Search(r.Context(), q.Get("q"), q.Get("types"), limit)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, res)
}

func (h *Handler) recent(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Recent(r.Context())
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) addRecent(w http.ResponseWriter, r *http.Request) {
	var in RecentSearchInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.AddRecent(r.Context(), in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusCreated, out)
}

func (h *Handler) deleteRecent(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respond.Error(w, r, h.log, apperr.NotFound("Recent search not found."))
		return
	}
	if err := h.svc.DeleteRecent(r.Context(), id); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) clearRecent(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.ClearRecent(r.Context()); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
