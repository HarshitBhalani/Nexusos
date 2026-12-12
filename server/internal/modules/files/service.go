// Package files issues signed upload/download URLs and validates stored
// files (doc 02 §7, doc 14). The client uploads straight to storage with a
// short-lived signed URL, then confirms; confirm checks the actual bytes:
// size, real type (sniffed, never trusted from the client), and for images a
// full decode and re-encode, which also strips metadata such as GPS EXIF.
package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/storage"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

const (
	KindProductImage      = "product_image"
	KindImport            = "import"
	KindExport            = "export"
	KindDeliveryProof     = "delivery_proof"
	KindDeliverySignature = "delivery_signature"

	TypeCSV  = "text/csv"
	TypeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	TypeJPEG = "image/jpeg"
	TypePNG  = "image/png"

	linkTTL = 5 * time.Minute // doc 06: presigned URL TTL

	maxImagePixels = 40_000_000
	maxImageSide   = 8000
)

// Uploads accepted per kind. Declared types are what browsers report (a CSV
// is often "application/vnd.ms-excel" on Windows); the real type is decided
// at confirm.
var policies = map[string]struct {
	maxBytes int64
	types    []string
}{
	KindProductImage:      {5 << 20, []string{TypeJPEG, TypePNG}},
	KindDeliveryProof:     {5 << 20, []string{TypeJPEG, TypePNG}},
	KindDeliverySignature: {5 << 20, []string{TypeJPEG, TypePNG}},
	KindImport: {10 << 20, []string{TypeCSV, TypeXLSX, "application/vnd.ms-excel", "text/plain",
		"application/octet-stream"}},
}

type Service struct {
	tx     *database.TxManager
	store  storage.Store
	signer *storage.Signer
}

func NewService(tx *database.TxManager, store storage.Store, signer *storage.Signer) *Service {
	return &Service{tx: tx, store: store, signer: signer}
}

// File is the API view of a file.
type File struct {
	ID          uuid.UUID  `json:"id"`
	Kind        string     `json:"kind"`
	Filename    string     `json:"filename"`
	ContentType string     `json:"content_type"`
	SizeBytes   int64      `json:"size_bytes"`
	Status      string     `json:"status"`
	Width       *int       `json:"width"`
	Height      *int       `json:"height"`
	CreatedAt   time.Time  `json:"created_at"`
	ConfirmedAt *time.Time `json:"confirmed_at"`

	CreatedBy  *uuid.UUID `json:"-"`
	StorageKey string     `json:"-"`
	SHA256     *string    `json:"-"`
}

const fileCols = `id, kind, filename, content_type, size_bytes, status, width, height, created_at, confirmed_at,
	created_by, storage_key, sha256`

func scanFile(row pgx.Row) (File, error) {
	var f File
	err := row.Scan(&f.ID, &f.Kind, &f.Filename, &f.ContentType, &f.SizeBytes, &f.Status, &f.Width, &f.Height,
		&f.CreatedAt, &f.ConfirmedAt, &f.CreatedBy, &f.StorageKey, &f.SHA256)
	return f, err
}

// Get returns a file of the current tenant inside tx (for other modules).
func Get(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (File, error) {
	q := `SELECT ` + fileCols + ` FROM files WHERE id = $1`
	if lock {
		q += ` FOR UPDATE`
	}
	f, err := scanFile(tx.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, apperr.NotFound("File not found.")
	}
	return f, err
}

// ReadyFile returns a confirmed file of the given kind; field names the
// request field for the error.
func ReadyFile(ctx context.Context, tx pgx.Tx, id uuid.UUID, kind, field string) (File, error) {
	f, err := Get(ctx, tx, id, false)
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Kind == apperr.KindNotFound {
		return File{}, httpx.FieldErrors{field: "No such file."}.Err()
	}
	if err != nil {
		return File{}, err
	}
	if f.Kind != kind {
		return File{}, httpx.FieldErrors{field: "This file was not uploaded as " + strings.ReplaceAll(kind, "_", " ") + "."}.Err()
	}
	if f.Status != "ready" {
		return File{}, apperr.Validation("FILE_NOT_READY", "Confirm the upload before using the file.")
	}
	return f, nil
}

// ───────────────────────────── Upload ─────────────────────────────

type UploadInput struct {
	Kind        string `json:"kind"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
}

// Upload tells the client how to send the bytes: a PUT of exactly
// size_bytes with the given headers, before expires_at.
type Upload struct {
	File      File              `json:"file"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expires_at"`
}

// cleanName keeps the last path element, drops control characters and
// limits the length; it is only ever used as a display/download name.
func cleanName(n string) string {
	n = path.Base(strings.ReplaceAll(strings.TrimSpace(n), `\`, "/"))
	n = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' {
			return -1
		}
		return r
	}, n)
	if r := []rune(n); len(r) > 200 {
		n = string(r[len(r)-200:])
	}
	if n == "." || n == "/" {
		return ""
	}
	return n
}

func (s *Service) CreateUpload(ctx context.Context, in UploadInput) (Upload, error) {
	f := httpx.FieldErrors{}
	pol, ok := policies[in.Kind]
	if !ok {
		f.Add("kind", "Use product_image or import.")
	}
	name := cleanName(in.Filename)
	if name == "" {
		f.Add("filename", "Required.")
	}
	in.ContentType = strings.ToLower(strings.TrimSpace(strings.Split(in.ContentType, ";")[0]))
	if ok {
		allowed := false
		for _, t := range pol.types {
			allowed = allowed || t == in.ContentType
		}
		if !allowed {
			f.Add("content_type", "Allowed: "+strings.Join(pol.types, ", ")+".")
		}
		if in.SizeBytes <= 0 || in.SizeBytes > pol.maxBytes {
			f.Add("size_bytes", fmt.Sprintf("Files of this kind can be up to %d MB.", pol.maxBytes>>20))
		}
	}
	if err := f.Err(); err != nil {
		return Upload{}, err
	}
	tc, _ := tenancy.From(ctx)
	id := uuid.New()
	key := storage.Key(tc.TenantID.String(), in.Kind, id.String())
	var file File
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		file, err = scanFile(tx.QueryRow(ctx, `
			INSERT INTO files (id, tenant_id, kind, filename, content_type, size_bytes, storage_key, created_by)
			VALUES ($1, app_current_tenant(), $2, $3, $4, $5, $6, $7) RETURNING `+fileCols,
			id, in.Kind, name, in.ContentType, in.SizeBytes, key, tc.UserID))
		return err
	})
	if err != nil {
		return Upload{}, err
	}
	tok, exp := s.signer.Sign(storage.Grant{Op: "put", Key: key, MaxBytes: in.SizeBytes, ContentType: in.ContentType}, linkTTL)
	return Upload{File: file, Method: "PUT", URL: ContentPath + tok,
		Headers: map[string]string{"Content-Type": in.ContentType}, ExpiresAt: exp}, nil
}

// ContentPath is where signed URLs point; the API serves storage itself for
// the local driver.
const ContentPath = "/api/v1/files/content/"

// ───────────────────────────── Confirm ─────────────────────────────

// Confirm validates the uploaded bytes and marks the file ready. Calling it
// again on a ready file returns it unchanged.
func (s *Service) Confirm(ctx context.Context, id uuid.UUID) (File, error) {
	var out File
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		f, err := Get(ctx, tx, id, true)
		if err != nil {
			return err
		}
		tc, _ := tenancy.From(ctx)
		if f.CreatedBy == nil || *f.CreatedBy != tc.UserID {
			return apperr.NotFound("File not found.") // uploads are private to the uploader until used
		}
		if f.Status == "ready" {
			out = f
			return nil
		}
		if f.Kind == KindExport {
			return apperr.Validation("INVALID_STATE", "Export files are created by the server.")
		}
		rc, size, err := s.store.Open(ctx, f.StorageKey)
		if errors.Is(err, storage.ErrNotFound) {
			return apperr.Validation("FILE_NOT_UPLOADED", "The file has not been uploaded yet.")
		}
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(rc, f.SizeBytes+1))
		_ = rc.Close()
		if err != nil {
			return err
		}
		if size != f.SizeBytes || int64(len(data)) != f.SizeBytes {
			return apperr.Validation("FILE_INVALID", "The uploaded file is not the declared size; upload it again.")
		}

		var w, h *int
		ct := f.ContentType
		switch f.Kind {
		case KindProductImage, KindDeliveryProof, KindDeliverySignature:
			img, newCT, err := reencode(data)
			if err != nil {
				return err
			}
			data, ct = img.data, newCT
			w, h = &img.w, &img.h
			if _, err := s.store.Put(ctx, f.StorageKey, bytes.NewReader(data), int64(len(data))); err != nil {
				return err
			}
		case KindImport:
			sniff := data
			if len(sniff) > 4096 {
				sniff = sniff[:4096]
			}
			format, err := sheet.Detect(sniff)
			if err != nil {
				return apperr.Validation("FILE_INVALID", err.Error())
			}
			ct = TypeCSV
			if format == sheet.XLSX {
				ct = TypeXLSX
			}
		}
		sum := sha256.Sum256(data)
		out, err = scanFile(tx.QueryRow(ctx, `
			UPDATE files SET status = 'ready', confirmed_at = now(), content_type = $2, size_bytes = $3,
			       sha256 = $4, width = $5, height = $6
			WHERE id = $1 RETURNING `+fileCols, id, ct, int64(len(data)), hex.EncodeToString(sum[:]), w, h))
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "file.confirmed", "file", id, nil, map[string]any{"kind": f.Kind, "size_bytes": len(data)})
	})
	return out, err
}

type encoded struct {
	data []byte
	w, h int
}

// reencode decodes the image after checking its dimensions (so a small file
// can't expand into a huge bitmap) and encodes it again. The output contains
// pixels only: no EXIF, no trailing data.
func reencode(data []byte) (encoded, string, error) {
	invalid := func(msg string) error { return apperr.Validation("FILE_INVALID", msg) }
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return encoded{}, "", invalid("The file is not a JPEG or PNG image.")
	}
	if cfg.Width > maxImageSide || cfg.Height > maxImageSide || cfg.Width*cfg.Height > maxImagePixels {
		return encoded{}, "", invalid(fmt.Sprintf("Images can be at most %d×%d pixels.", maxImageSide, maxImageSide))
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return encoded{}, "", invalid("The image is damaged.")
	}
	var buf bytes.Buffer
	ct := TypePNG
	if format == "jpeg" {
		ct = TypeJPEG
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88})
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img)
	}
	if err != nil {
		return encoded{}, "", err
	}
	return encoded{data: buf.Bytes(), w: cfg.Width, h: cfg.Height}, ct, nil
}

// ───────────────────────────── Download ─────────────────────────────

type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SignedURL returns a short-lived download link for a ready file. Callers
// must have checked permission.
func (s *Service) SignedURL(f File) Link {
	tok, exp := s.signer.Sign(storage.Grant{Op: "get", Key: f.StorageKey, ContentType: f.ContentType,
		Filename: f.Filename, Inline: f.Kind == KindProductImage || f.Kind == KindDeliveryProof || f.Kind == KindDeliverySignature}, linkTTL)
	return Link{URL: ContentPath + tok, ExpiresAt: exp}
}

// DownloadURL checks who may read the file: product images follow product
// visibility (checked by the handler); import and export files are private to
// the user who created them.
func (s *Service) DownloadURL(ctx context.Context, id uuid.UUID) (Link, File, error) {
	var f File
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		f, err = Get(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return Link{}, File{}, err
	}
	tc, _ := tenancy.From(ctx)
	shared := f.Kind == KindProductImage || f.Kind == KindDeliveryProof || f.Kind == KindDeliverySignature
	if !shared && (f.CreatedBy == nil || *f.CreatedBy != tc.UserID) {
		return Link{}, File{}, apperr.NotFound("File not found.")
	}
	if f.Status != "ready" {
		return Link{}, File{}, apperr.Validation("FILE_NOT_READY", "The file has not been confirmed.")
	}
	return s.SignedURL(f), f, nil
}

// ───────────────────────────── Server-written files ─────────────────────────────

// SaveGenerated stores bytes produced by the server (exports) and records a
// ready file, inside the caller's tenant transaction.
func (s *Service) SaveGenerated(ctx context.Context, tx pgx.Tx, kind, filename, contentType string, data []byte, createdBy uuid.UUID) (File, error) {
	tc, ok := tenancy.From(ctx)
	if !ok {
		return File{}, errors.New("files: no tenant in context")
	}
	id := uuid.New()
	key := storage.Key(tc.TenantID.String(), kind, id.String())
	if _, err := s.store.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
		return File{}, err
	}
	sum := sha256.Sum256(data)
	f, err := scanFile(tx.QueryRow(ctx, `
		INSERT INTO files (id, tenant_id, kind, filename, content_type, size_bytes, storage_key, status, sha256,
		                   created_by, confirmed_at)
		VALUES ($1, app_current_tenant(), $2, $3, $4, $5, $6, 'ready', $7, $8, now()) RETURNING `+fileCols,
		id, kind, cleanName(filename), contentType, int64(len(data)), key, hex.EncodeToString(sum[:]), createdBy))
	if err != nil {
		_ = s.store.Delete(ctx, key)
	}
	return f, err
}

// ReadAll returns a file's bytes (worker: import parsing).
func (s *Service) ReadAll(ctx context.Context, f File) ([]byte, error) {
	rc, _, err := s.store.Open(ctx, f.StorageKey)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, f.SizeBytes+1))
}
