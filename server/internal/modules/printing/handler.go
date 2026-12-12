package printing

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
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
	view := h.require(permissions.PrintingView)
	manage := h.require(permissions.PrintingManage)

	r.With(view).Get("/print-templates", h.list)
	r.With(manage).Post("/print-templates", h.create)
	r.With(view).Get("/print-templates/{id}", h.get)
	r.With(manage).Patch("/print-templates/{id}", h.update)
	r.With(manage).Delete("/print-templates/{id}", h.delete)
	r.With(manage).Post("/print-templates/{id}/duplicate", h.duplicate)
	r.With(manage).Post("/print-templates/{id}/set-default", h.setDefault)
	r.With(view).Get("/print-templates/{id}/versions", h.versions)

	// Document rendering & PDF endpoints check the document's own view/branch permission.
	r.Get("/print/render/{doc_type}/{id}", h.renderHTML)
	r.Get("/print/pdf/{doc_type}/{id}", h.renderPDF)
}

func pathUUID(r *http.Request, key string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	return id, err == nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Templates(r.Context(), strings.TrimSpace(r.URL.Query().Get("doc_type")))
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in CreateTemplateInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.CreateTemplate(r.Context(), in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusCreated, out)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "id")
	if !ok {
		respond.Error(w, r, h.log, errTemplateNotFound())
		return
	}
	out, err := h.svc.TemplateOf(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "id")
	if !ok {
		respond.Error(w, r, h.log, errTemplateNotFound())
		return
	}
	var in UpdateTemplateInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.UpdateTemplate(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "id")
	if !ok {
		respond.Error(w, r, h.log, errTemplateNotFound())
		return
	}
	if err := h.svc.DeleteTemplate(r.Context(), id); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) duplicate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "id")
	if !ok {
		respond.Error(w, r, h.log, errTemplateNotFound())
		return
	}
	var in DuplicateInput
	if r.ContentLength > 0 {
		if err := httpx.DecodeJSON(r, &in); err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
	}
	out, err := h.svc.DuplicateTemplate(r.Context(), id, in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusCreated, out)
}

func (h *Handler) setDefault(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "id")
	if !ok {
		respond.Error(w, r, h.log, errTemplateNotFound())
		return
	}
	out, err := h.svc.SetDefault(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) versions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(r, "id")
	if !ok {
		respond.Error(w, r, h.log, errTemplateNotFound())
		return
	}
	out, err := h.svc.Versions(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func parseRenderParams(r *http.Request) (docType string, docID uuid.UUID, tplID *uuid.UUID, ver *int, err error) {
	docType = strings.TrimSpace(chi.URLParam(r, "doc_type"))
	docID, idErr := uuid.Parse(chi.URLParam(r, "id"))
	if idErr != nil {
		return "", uuid.Nil, nil, nil, apperr.NotFound("Document not found.")
	}
	if rawTpl := strings.TrimSpace(r.URL.Query().Get("template")); rawTpl != "" {
		u, uErr := uuid.Parse(rawTpl)
		if uErr != nil {
			return "", uuid.Nil, nil, nil, rowops.FieldErr("template", "Choose a valid template id.")
		}
		tplID = &u
	}
	if rawVer := strings.TrimSpace(r.URL.Query().Get("version")); rawVer != "" {
		v, vErr := strconv.Atoi(rawVer)
		if vErr != nil || v < 1 {
			return "", uuid.Nil, nil, nil, rowops.FieldErr("version", "Use a positive version number.")
		}
		ver = &v
	}
	return docType, docID, tplID, ver, nil
}

func (h *Handler) renderHTML(w http.ResponseWriter, r *http.Request) {
	docType, docID, tplID, ver, err := parseRenderParams(r)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	html, _, err := h.svc.RenderHTML(r.Context(), docType, docID, tplID, ver)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}

func (h *Handler) renderPDF(w http.ResponseWriter, r *http.Request) {
	docType, docID, tplID, ver, err := parseRenderParams(r)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	pdfBytes, filename, err := h.svc.RenderPDF(r.Context(), docType, docID, tplID, ver)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdfBytes)
}
