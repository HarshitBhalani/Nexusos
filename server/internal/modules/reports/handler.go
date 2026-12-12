package reports

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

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

func (h *Handler) Routes(r chi.Router) {
	r.Get("/reports", h.catalogue)
	r.Get("/reports/{key}", h.run)
	r.With(h.require(permissions.ReportExport)).Post("/reports/{key}/export", h.export)
}

func (h *Handler) catalogue(w http.ResponseWriter, r *http.Request) {
	respond.JSON(w, http.StatusOK, h.svc.Catalogue(r.Context()))
}

func (h *Handler) run(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	q := r.URL.Query()
	raw := map[string]string{}
	for _, k := range []string{"branch_id", "customer_id", "group_id", "payment_mode_id",
		"from", "to", "channel", "doc_kind", "status", "supply_status", "overdue_only",
		"low_stock_only", "late", "q"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			raw[k] = v
		}
	}
	f, err := filterFromMap(raw)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("page_size"))
	res, meta, err := h.svc.Run(r.Context(), key, f, q.Get("sort"), page, pageSize)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, res, meta)
}

type exportInput struct {
	Format string            `json:"format"`
	Params map[string]string `json:"params"`
}

func (h *Handler) export(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	var in exportInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	job, err := h.svc.Export(r.Context(), key, strings.TrimSpace(in.Format), in.Params)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, job)
}
