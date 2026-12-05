package catalog

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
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

// Routes registers tenant-scoped routes; the caller applies Authenticate and RequireTenant.
func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.ProductView)
	master := h.require(permissions.ProductMasterManage)
	manage := h.require(permissions.ProductManage)
	tax := h.require(permissions.TaxClassManage)

	r.With(view).Get("/categories", h.categories)
	r.With(master).Post("/categories", h.createCategory)
	r.With(master).Patch("/categories/{id}", h.updateCategory)
	r.With(master).Post("/categories/{id}/archive", h.archive(h.svc.ArchiveCategory, true))
	r.With(master).Post("/categories/{id}/restore", h.archive(h.svc.ArchiveCategory, false))

	r.With(view).Get("/brands", h.brands)
	r.With(master).Post("/brands", h.saveBrand)
	r.With(master).Patch("/brands/{id}", h.saveBrand)
	r.With(master).Post("/brands/{id}/archive", h.archive(h.svc.ArchiveBrand, true))
	r.With(master).Post("/brands/{id}/restore", h.archive(h.svc.ArchiveBrand, false))

	r.With(view).Get("/units", h.units)
	r.With(master).Post("/units", h.saveUnit)
	r.With(master).Patch("/units/{id}", h.saveUnit)
	r.With(master).Post("/units/{id}/archive", h.archive(h.svc.ArchiveUnit, true))
	r.With(master).Post("/units/{id}/restore", h.archive(h.svc.ArchiveUnit, false))

	r.With(view).Get("/tax-classes", h.taxClasses)
	r.With(view).Get("/tax-classes/{id}", h.taxClass)
	r.With(tax).Post("/tax-classes", h.createTaxClass)
	r.With(tax).Patch("/tax-classes/{id}", h.updateTaxClass)
	r.With(tax).Post("/tax-classes/{id}/rates", h.addRate)
	r.With(tax).Delete("/tax-classes/{id}/rates/{rateId}", h.deleteRate)
	r.With(tax).Post("/tax-classes/{id}/archive", h.archive(h.svc.ArchiveTaxClass, true))
	r.With(tax).Post("/tax-classes/{id}/restore", h.archive(h.svc.ArchiveTaxClass, false))

	r.With(view).Get("/products", h.products)
	r.With(view).Get("/products/lookup", h.lookup)
	r.With(view).Get("/products/{id}", h.product)
	r.With(manage).Post("/products", h.createProduct)
	r.With(manage).Patch("/products/{id}", h.updateProduct)
	r.With(manage).Post("/products/{id}/archive", h.archive(h.svc.ArchiveProduct, true))
	r.With(manage).Post("/products/{id}/restore", h.archive(h.svc.ArchiveProduct, false))
	r.With(manage).Post("/products/{id}/variants", h.addVariant)
	r.With(manage).Patch("/products/{id}/variants/{variantId}", h.updateVariant)
	r.With(manage).Post("/products/{id}/variants/{variantId}/archive", h.archiveVariant(true))
	r.With(manage).Post("/products/{id}/variants/{variantId}/restore", h.archiveVariant(false))
	r.With(view).Get("/products/{id}/images", h.images)
	r.With(manage).Post("/products/{id}/images", h.addImage)
	r.With(manage).Put("/products/{id}/images/order", h.reorderImages)
	r.With(manage).Delete("/products/{id}/images/{imageId}", h.removeImage)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

// reply sends v with status, or the error.
func reply[T any](h *Handler, w http.ResponseWriter, r *http.Request, status int, v T, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, status, v)
}

func caller(r *http.Request) Caller {
	a, _ := access.From(r.Context())
	return Caller{CanSeeCost: a.Perms.Has(permissions.ProductCostView)}
}

func includeArchived(r *http.Request) (bool, error) {
	f := listq.NewFilters(r)
	v := f.Bool("include_archived", false)
	return v, f.Err()
}

// decode strictly parses the JSON request body into dst.
func decode[T any](r *http.Request, dst *T) error { return httpx.DecodeJSON(r, dst) }

func (h *Handler) archive(fn func(ctx context.Context, id uuid.UUID, archive bool) error, archive bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if err := fn(r.Context(), id, archive); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// optionalID returns the {id} path parameter, or nil on create routes.
func optionalID(r *http.Request) (*uuid.UUID, error) {
	if chi.URLParam(r, "id") == "" {
		return nil, nil
	}
	id, err := httpx.URLUUID(r, "id")
	return &id, err
}

func createdOr(id *uuid.UUID) int {
	if id == nil {
		return http.StatusCreated
	}
	return http.StatusOK
}

// ───────────────────────────── Masters ─────────────────────────────

func (h *Handler) categories(w http.ResponseWriter, r *http.Request) {
	inc, err := includeArchived(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.Categories(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) createCategory(w http.ResponseWriter, r *http.Request) {
	var in CategoryInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.CreateCategory(r.Context(), in)
	reply(h, w, r, http.StatusCreated, c, err)
}

func (h *Handler) updateCategory(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in CategoryInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.UpdateCategory(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) brands(w http.ResponseWriter, r *http.Request) {
	inc, err := includeArchived(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.Brands(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) saveBrand(w http.ResponseWriter, r *http.Request) {
	id, err := optionalID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in BrandInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	b, err := h.svc.SaveBrand(r.Context(), id, in)
	reply(h, w, r, createdOr(id), b, err)
}

func (h *Handler) units(w http.ResponseWriter, r *http.Request) {
	inc, err := includeArchived(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.Units(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) saveUnit(w http.ResponseWriter, r *http.Request) {
	id, err := optionalID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in UnitInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	u, err := h.svc.SaveUnit(r.Context(), id, in)
	reply(h, w, r, createdOr(id), u, err)
}

// ───────────────────────────── Tax classes ─────────────────────────────

func (h *Handler) taxClasses(w http.ResponseWriter, r *http.Request) {
	inc, err := includeArchived(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.svc.TaxClasses(r.Context(), inc)
	reply(h, w, r, http.StatusOK, list, err)
}

func (h *Handler) taxClass(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.TaxClass(r.Context(), id)
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) createTaxClass(w http.ResponseWriter, r *http.Request) {
	var in TaxClassInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.CreateTaxClass(r.Context(), in)
	reply(h, w, r, http.StatusCreated, c, err)
}

func (h *Handler) updateTaxClass(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in TaxClassInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.UpdateTaxClass(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, c, err)
}

func (h *Handler) addRate(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in RateInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.AddRate(r.Context(), id, in)
	reply(h, w, r, http.StatusCreated, c, err)
}

func (h *Handler) deleteRate(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rateID, err := httpx.URLUUID(r, "rateId")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.svc.DeleteRate(r.Context(), id, rateID)
	reply(h, w, r, http.StatusOK, c, err)
}

// ───────────────────────────── Products ─────────────────────────────

func (h *Handler) products(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, ProductListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := ProductFilter{
		CategoryID:      fl.UUID("category_id"),
		BrandID:         fl.UUID("brand_id"),
		TaxClassID:      fl.UUID("tax_class_id"),
		Status:          fl.Enum("status", "active", "inactive"),
		IncludeArchived: fl.Bool("include_archived", false),
		ArchivedOnly:    fl.Bool("archived", false),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Products(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) lookup(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.Lookup(r.Context(), r.URL.Query().Get("code"), caller(r))
	reply(h, w, r, http.StatusOK, res, err)
}

func (h *Handler) product(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.Product(r.Context(), id, caller(r))
	reply(h, w, r, http.StatusOK, p, err)
}

func (h *Handler) createProduct(w http.ResponseWriter, r *http.Request) {
	var in ProductInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.CreateProduct(r.Context(), in, caller(r))
	reply(h, w, r, http.StatusCreated, p, err)
}

func (h *Handler) updateProduct(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in ProductInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.UpdateProduct(r.Context(), id, in, caller(r))
	reply(h, w, r, http.StatusOK, p, err)
}

func (h *Handler) addVariant(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in VariantInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.AddVariant(r.Context(), id, in, caller(r))
	reply(h, w, r, http.StatusCreated, p, err)
}

func (h *Handler) updateVariant(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	vid, err := httpx.URLUUID(r, "variantId")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in VariantInput
	if err := decode(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.UpdateVariant(r.Context(), id, vid, in, caller(r))
	reply(h, w, r, http.StatusOK, p, err)
}

func (h *Handler) archiveVariant(archive bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := httpx.URLUUID(r, "id")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		vid, err := httpx.URLUUID(r, "variantId")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		p, err := h.svc.ArchiveVariant(r.Context(), id, vid, archive, caller(r))
		reply(h, w, r, http.StatusOK, p, err)
	}
}

// ───────────────────────────── Product images ─────────────────────────────

func (h *Handler) images(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	imgs, err := h.svc.ProductImages(r.Context(), id)
	reply(h, w, r, http.StatusOK, imgs, err)
}

func (h *Handler) addImage(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	var in AddImageInput
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	imgs, err := h.svc.AddImage(r.Context(), id, in)
	reply(h, w, r, http.StatusCreated, imgs, err)
}

func (h *Handler) reorderImages(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	var in ReorderInput
	if err == nil {
		err = decode(r, &in)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	imgs, err := h.svc.ReorderImages(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, imgs, err)
}

func (h *Handler) removeImage(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	var imageID uuid.UUID
	if err == nil {
		imageID, err = httpx.URLUUID(r, "imageId")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	imgs, err := h.svc.RemoveImage(r.Context(), id, imageID)
	reply(h, w, r, http.StatusOK, imgs, err)
}
