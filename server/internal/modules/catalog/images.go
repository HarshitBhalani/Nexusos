package catalog

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

const maxImages = 10

// Linker signs short-lived image URLs (the files service).
type Linker interface {
	SignedURL(f files.File) files.Link
}

// WithLinker enables image URLs. Without it, image endpoints return no URLs.
func (s *Service) WithLinker(l Linker) *Service {
	s.links = l
	return s
}

// ProductImage is an image of a product; position 0 is the primary image.
// URLs are short-lived: fetch the list again for fresh ones.
type ProductImage struct {
	ID           uuid.UUID  `json:"id"`
	FileID       uuid.UUID  `json:"file_id"`
	Position     int        `json:"position"`
	ContentType  string     `json:"content_type"`
	Width        *int       `json:"width"`
	Height       *int       `json:"height"`
	URL          *string    `json:"url"`
	URLExpiresAt *time.Time `json:"url_expires_at"`
}

// ImageLink is the primary image of a list item.
type ImageLink struct {
	ID        uuid.UUID `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) link(f files.File) (*string, *time.Time) {
	if s.links == nil {
		return nil, nil
	}
	l := s.links.SignedURL(f)
	return &l.URL, &l.ExpiresAt
}

// primaryImages returns the primary image link of each product.
func (s *Service) primaryImages(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]*ImageLink, error) {
	out := map[uuid.UUID]*ImageLink{}
	if s.links == nil || len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT i.product_id, i.id, f.id, f.kind, f.filename, f.content_type, f.storage_key
		FROM product_images i JOIN files f ON f.tenant_id = i.tenant_id AND f.id = i.file_id
		WHERE i.product_id = ANY($1) AND i.position = 0`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid, iid uuid.UUID
		var f files.File
		if err := rows.Scan(&pid, &iid, &f.ID, &f.Kind, &f.Filename, &f.ContentType, &f.StorageKey); err != nil {
			return nil, err
		}
		l := s.links.SignedURL(f)
		out[pid] = &ImageLink{ID: iid, URL: l.URL, ExpiresAt: l.ExpiresAt}
	}
	return out, rows.Err()
}

func (s *Service) loadImages(ctx context.Context, tx pgx.Tx, productID uuid.UUID) ([]ProductImage, error) {
	rows, err := tx.Query(ctx, `
		SELECT i.id, i.position, f.id, f.kind, f.filename, f.content_type, f.storage_key, f.width, f.height
		FROM product_images i JOIN files f ON f.tenant_id = i.tenant_id AND f.id = i.file_id
		WHERE i.product_id = $1 ORDER BY i.position`, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProductImage{}
	for rows.Next() {
		var im ProductImage
		var f files.File
		if err := rows.Scan(&im.ID, &im.Position, &f.ID, &f.Kind, &f.Filename, &f.ContentType, &f.StorageKey,
			&im.Width, &im.Height); err != nil {
			return nil, err
		}
		im.FileID, im.ContentType = f.ID, f.ContentType
		im.URL, im.URLExpiresAt = s.link(f)
		out = append(out, im)
	}
	return out, rows.Err()
}

// lockLiveProduct locks the product row; images can't change on archived products.
func lockLiveProduct(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var archived *time.Time
	err := tx.QueryRow(ctx, `SELECT archived_at FROM products WHERE id = $1 FOR UPDATE`, id).Scan(&archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound("Product not found.")
	}
	if err != nil {
		return err
	}
	if archived != nil {
		return apperr.Validation("ARCHIVED", "Restore the product before changing its images.")
	}
	return nil
}

func (s *Service) ProductImages(ctx context.Context, productID uuid.UUID) ([]ProductImage, error) {
	var out []ProductImage
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products WHERE id = $1)`, productID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.NotFound("Product not found.")
		}
		var err error
		out, err = s.loadImages(ctx, tx, productID)
		return err
	})
	return out, err
}

type AddImageInput struct {
	FileID uuid.UUID `json:"file_id"`
}

// AddImage attaches a confirmed image file as the last image.
func (s *Service) AddImage(ctx context.Context, productID uuid.UUID, in AddImageInput) ([]ProductImage, error) {
	var out []ProductImage
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockLiveProduct(ctx, tx, productID); err != nil {
			return err
		}
		if _, err := files.ReadyFile(ctx, tx, in.FileID, files.KindProductImage, "file_id"); err != nil {
			return err
		}
		var count int
		var used bool
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM product_images WHERE product_id = $1),
			EXISTS (SELECT 1 FROM product_images WHERE file_id = $2)`, productID, in.FileID).Scan(&count, &used); err != nil {
			return err
		}
		if used {
			return fieldErr("file_id", "This image is already attached to a product.")
		}
		if count >= maxImages {
			return apperr.Validation("LIMIT_REACHED", "A product can have at most 10 images.").
				WithDetails(map[string]any{"limit": maxImages})
		}
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO product_images (id, tenant_id, product_id, file_id, position, created_by)
			VALUES ($1, app_current_tenant(), $2, $3, $4, $5)`, id, productID, in.FileID, count, tc(ctx).UserID); err != nil {
			return err
		}
		if err := record(ctx, tx, "product.image_added", "product", productID, nil,
			map[string]any{"image_id": id, "file_id": in.FileID, "position": count}); err != nil {
			return err
		}
		var err error
		out, err = s.loadImages(ctx, tx, productID)
		return err
	})
	return out, err
}

// RemoveImage detaches an image and closes the gap in positions. The file
// itself is kept (an orphan-file sweep is planned with retention rules).
func (s *Service) RemoveImage(ctx context.Context, productID, imageID uuid.UUID) ([]ProductImage, error) {
	var out []ProductImage
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockLiveProduct(ctx, tx, productID); err != nil {
			return err
		}
		var pos int
		var fileID uuid.UUID
		err := tx.QueryRow(ctx, `DELETE FROM product_images WHERE id = $1 AND product_id = $2 RETURNING position, file_id`,
			imageID, productID).Scan(&pos, &fileID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Image not found.")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE product_images SET position = position - 1 WHERE product_id = $1 AND position > $2`,
			productID, pos); err != nil {
			return err
		}
		if err := record(ctx, tx, "product.image_removed", "product", productID,
			map[string]any{"image_id": imageID, "file_id": fileID, "position": pos}, nil); err != nil {
			return err
		}
		out, err = s.loadImages(ctx, tx, productID)
		return err
	})
	return out, err
}

type ReorderInput struct {
	ImageIDs []uuid.UUID `json:"image_ids"`
}

// ReorderImages sets the order; the first becomes the primary image. The list
// must name every image of the product exactly once.
func (s *Service) ReorderImages(ctx context.Context, productID uuid.UUID, in ReorderInput) ([]ProductImage, error) {
	var out []ProductImage
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockLiveProduct(ctx, tx, productID); err != nil {
			return err
		}
		var current []uuid.UUID
		rows, err := tx.Query(ctx, `SELECT id FROM product_images WHERE product_id = $1`, productID)
		if err != nil {
			return err
		}
		if current, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		have := map[uuid.UUID]bool{}
		for _, id := range current {
			have[id] = true
		}
		seen := map[uuid.UUID]bool{}
		for _, id := range in.ImageIDs {
			if !have[id] || seen[id] {
				return fieldErr("image_ids", "List every image of the product exactly once.")
			}
			seen[id] = true
		}
		if len(seen) != len(have) {
			return fieldErr("image_ids", "List every image of the product exactly once.")
		}
		for i, id := range in.ImageIDs {
			if _, err := tx.Exec(ctx, `UPDATE product_images SET position = $2 WHERE id = $1`, id, i); err != nil {
				return err
			}
		}
		if err := record(ctx, tx, "product.images_reordered", "product", productID, nil,
			map[string]any{"image_ids": in.ImageIDs}); err != nil {
			return err
		}
		out, err = s.loadImages(ctx, tx, productID)
		return err
	})
	return out, err
}
