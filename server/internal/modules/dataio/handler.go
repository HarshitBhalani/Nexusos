package dataio

import (
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

// Permissions per kind: importing creates through the owning module, so it
// needs that module's create permission; update mode needs its edit
// permission; exporting needs view.
var (
	importPerm = map[string]string{"products": permissions.ProductManage, "customers": permissions.CustomerCreate,
		"price_list_items": permissions.PricingManage}
	updatePerm = map[string]string{"products": permissions.ProductManage, "customers": permissions.CustomerEdit,
		"price_list_items": permissions.PricingManage}
	exportPerm = map[string]string{"products": permissions.ProductView, "customers": permissions.CustomerView,
		"price_list_items": permissions.PricingView}
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler { return &Handler{svc: svc, log: log} }

// Routes registers tenant-scoped routes. Jobs are private to the user who
// created them; permissions depend on the kind and are checked here.
func (h *Handler) Routes(r chi.Router) {
	r.Get("/imports/templates/{kind}", h.template)
	r.Get("/imports", h.imports)
	r.Post("/imports", h.createImport)
	r.Get("/imports/{id}", h.importJob)
	r.Get("/imports/{id}/rows", h.rows)
	r.Post("/imports/{id}/commit", h.commit)
	r.Get("/exports", h.exports)
	r.Post("/exports", h.createExport)
	r.Get("/exports/{id}", h.exportJob)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

// allowed checks the permission for kind; unknown kinds pass so validation
// can report them.
func allowed(r *http.Request, perms map[string]string, kind string) (Caller, error) {
	a, _ := access.From(r.Context())
	c := Caller{CanSeeCost: a.Perms.Has(permissions.ProductCostView), CanApprove: a.Perms.Has(permissions.CustomerApprove)}
	if p, ok := perms[kind]; ok && !a.Perms.Has(p) {
		return c, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to do this.")
	}
	return c, nil
}

func (h *Handler) template(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	c, err := allowed(r, importPerm, kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "xlsx"
	}
	data, ct, err := Template(kind, format, c)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": kind + "-template." + format}))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (h *Handler) createImport(w http.ResponseWriter, r *http.Request) {
	var in ImportInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := allowed(r, importPerm, in.Kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	job, err := h.svc.CreateImport(r.Context(), in, c)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, job)
}

func (h *Handler) imports(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, JobListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	kinds := fl.Enum("kind", "products", "customers", "price_list_items")
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	kind := ""
	if len(kinds) == 1 {
		kind = kinds[0]
	}
	jobs, meta, err := h.svc.Imports(r.Context(), p, kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, jobs, meta)
}

func (h *Handler) importJob(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	job, err := h.svc.Import(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, job)
}

func (h *Handler) rows(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := listq.Parse(r, RowListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	status := fl.Enum("status", "valid", "error", "committed", "skipped", "failed")
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	rows, meta, err := h.svc.Rows(r.Context(), id, p, status)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, rows, meta)
}

func (h *Handler) commit(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in CommitInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	job, err := h.svc.Import(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if _, err := allowed(r, importPerm, job.Kind); err != nil {
		h.fail(w, r, err)
		return
	}
	_, upErr := allowed(r, updatePerm, job.Kind)
	job, err = h.svc.Commit(r.Context(), id, in, upErr == nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, job)
}

func (h *Handler) createExport(w http.ResponseWriter, r *http.Request) {
	var in ExportInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := allowed(r, exportPerm, in.Kind)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	job, err := h.svc.CreateExport(r.Context(), in, c)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, job)
}

func (h *Handler) exports(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, ExportListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	jobs, meta, err := h.svc.Exports(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, jobs, meta)
}

func (h *Handler) exportJob(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	job, err := h.svc.Export(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, job)
}
