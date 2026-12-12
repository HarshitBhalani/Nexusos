package files

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/storage"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler { return &Handler{svc: svc, log: log} }

// Routes registers tenant-scoped routes. Permissions depend on the file kind,
// so they are checked in the handlers.
func (h *Handler) Routes(r chi.Router) {
	r.Post("/files/upload-url", h.uploadURL)
	r.Post("/files/{id}/confirm", h.confirm)
	r.Get("/files/{id}/download-url", h.downloadURL)
}

// PublicRoutes serves signed URLs. No session: the token is the capability.
// These routes have their own size limit (the signed declared size) instead
// of the JSON body limit.
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Put("/files/content/{token}", h.put)
	r.Get("/files/content/{token}", h.get)
}

// importPerms: uploading an import file needs permission to import something.
var importPerms = []string{permissions.ProductManage, permissions.CustomerCreate, permissions.PricingManage}

func forbidden() error {
	return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to do this.")
}

func (h *Handler) uploadURL(w http.ResponseWriter, r *http.Request) {
	var in UploadInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	a, _ := access.From(r.Context())
	allowed := false
	switch in.Kind {
	case KindProductImage:
		allowed = a.Perms.Has(permissions.ProductManage)
	case KindDeliveryProof, KindDeliverySignature:
		allowed = a.Perms.Has(permissions.DeliveryExecute) || a.Perms.Has(permissions.DeliveryManage)
	case KindImport:
		for _, p := range importPerms {
			allowed = allowed || a.Perms.Has(p)
		}
	default:
		allowed = true // let validation report the bad kind
	}
	if !allowed {
		respond.Error(w, r, h.log, forbidden())
		return
	}
	up, err := h.svc.CreateUpload(r.Context(), in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusCreated, up)
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	f, err := h.svc.Confirm(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, f)
}

func (h *Handler) downloadURL(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	link, f, err := h.svc.DownloadURL(r.Context(), id)
	if err == nil {
		a, _ := access.From(r.Context())
		switch f.Kind {
		case KindProductImage:
			if !a.Perms.Has(permissions.ProductView) {
				err = forbidden()
			}
		case KindDeliveryProof, KindDeliverySignature:
			if !a.Perms.Has(permissions.OrderView) && !a.Perms.Has(permissions.DeliveryExecute) && !a.Perms.Has(permissions.DeliveryManage) {
				err = forbidden()
			}
		}
	}
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, link)
}

func linkErr() error {
	return apperr.New(apperr.KindAuthorization, "LINK_INVALID", "This link is invalid or has expired. Request a new one.")
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) {
	g, err := h.svc.signer.Verify(chi.URLParam(r, "token"), "put")
	if err != nil {
		respond.Error(w, r, h.log, linkErr())
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != g.ContentType {
		respond.Error(w, r, h.log, apperr.Validation("CONTENT_TYPE_MISMATCH",
			fmt.Sprintf("Send the file with Content-Type: %s.", g.ContentType)))
		return
	}
	if r.ContentLength >= 0 && r.ContentLength != g.MaxBytes {
		respond.Error(w, r, h.log, apperr.Validation("SIZE_MISMATCH",
			fmt.Sprintf("The upload must be exactly %d bytes, as declared.", g.MaxBytes)))
		return
	}
	n, err := h.svc.store.Put(r.Context(), g.Key, r.Body, g.MaxBytes)
	if errors.Is(err, storage.ErrTooLarge) || (err == nil && n != g.MaxBytes) {
		if err == nil {
			_ = h.svc.store.Delete(r.Context(), g.Key)
		}
		respond.Error(w, r, h.log, apperr.Validation("SIZE_MISMATCH",
			fmt.Sprintf("The upload must be exactly %d bytes, as declared.", g.MaxBytes)))
		return
	}
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	g, err := h.svc.signer.Verify(chi.URLParam(r, "token"), "get")
	if err != nil {
		respond.Error(w, r, h.log, linkErr())
		return
	}
	rc, size, err := h.svc.store.Open(r.Context(), g.Key)
	if errors.Is(err, storage.ErrNotFound) {
		respond.Error(w, r, h.log, apperr.NotFound("File not found."))
		return
	}
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	defer rc.Close()
	disp := "attachment"
	if g.Inline {
		disp = "inline"
	}
	hd := w.Header()
	hd.Set("Content-Type", g.ContentType)
	hd.Set("Content-Length", strconv.FormatInt(size, 10))
	hd.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": g.Filename}))
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, rc)
	}
}
