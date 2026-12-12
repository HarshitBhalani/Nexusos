package printing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

var (
	DocTypes = []string{"invoice", "pos_receipt", "order", "quotation", "payment", "credit_note", "statement"}
	Papers   = []string{"a4p", "a4l", "t58", "t80"}
	hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

type TemplateConfig struct {
	HeaderTitle    string `json:"header_title"`
	ShowLogo       bool   `json:"show_logo"`
	ShowGSTIN      bool   `json:"show_gstin"`
	ShowHSN        bool   `json:"show_hsn"`
	ShowTaxBreakup bool   `json:"show_tax_breakup"`
	ShowQR         bool   `json:"show_qr"`
	FooterText     string `json:"footer_text"`
	AccentColor    string `json:"accent_color,omitempty"`
}

type Template struct {
	ID             uuid.UUID  `json:"id"`
	DocType        string     `json:"doc_type"`
	Paper          string     `json:"paper"`
	Name           string     `json:"name"`
	IsDefault      bool       `json:"is_default"`
	CurrentVersion int        `json:"current_version"`
	CreatedBy      *uuid.UUID `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Version        int        `json:"version"`
}

type TemplateDetail struct {
	Template
	Config TemplateConfig `json:"config"`
}

type TemplateVersion struct {
	ID         uuid.UUID      `json:"id"`
	TemplateID uuid.UUID      `json:"template_id"`
	Version    int            `json:"version"`
	Config     TemplateConfig `json:"config"`
	CreatedBy  *uuid.UUID     `json:"created_by"`
	CreatedAt  time.Time      `json:"created_at"`
}

type CreateTemplateInput struct {
	DocType   string         `json:"doc_type"`
	Paper     string         `json:"paper"`
	Name      string         `json:"name"`
	IsDefault bool           `json:"is_default"`
	Config    TemplateConfig `json:"config"`
}

type UpdateTemplateInput struct {
	Version   *int            `json:"version"`
	Name      *string         `json:"name"`
	Paper     *string         `json:"paper"`
	IsDefault *bool           `json:"is_default"`
	Config    *TemplateConfig `json:"config"`
}

type DuplicateInput struct {
	Name string `json:"name"`
}

type Service struct {
	tx  *database.TxManager
	pdf PDFRenderer
}

type Option func(*Service)

func WithPDFRenderer(r PDFRenderer) Option {
	return func(s *Service) {
		if r != nil {
			s.pdf = r
		}
	}
}

func NewService(tx *database.TxManager, opts ...Option) *Service {
	s := &Service{
		tx:  tx,
		pdf: NewChromiumRenderer(""),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

func errTemplateNotFound() error { return apperr.NotFound("Print template not found.") }

func validateConfig(f *httpx.FieldErrors, c *TemplateConfig) {
	c.HeaderTitle = strings.TrimSpace(c.HeaderTitle)
	if len([]rune(c.HeaderTitle)) < 1 || len([]rune(c.HeaderTitle)) > 80 {
		f.Add("config.header_title", "Use 1–80 characters.")
	}
	c.FooterText = strings.TrimSpace(c.FooterText)
	if len([]rune(c.FooterText)) > 500 {
		f.Add("config.footer_text", "Use at most 500 characters.")
	}
	c.AccentColor = strings.TrimSpace(c.AccentColor)
	if c.AccentColor != "" && !hexColor.MatchString(c.AccentColor) {
		f.Add("config.accent_color", "Use a hex colour like #1677FF.")
	}
}

func scanTemplate(row pgx.Row) (Template, error) {
	var t Template
	err := row.Scan(&t.ID, &t.DocType, &t.Paper, &t.Name, &t.IsDefault,
		&t.CurrentVersion, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt, &t.Version)
	return t, err
}

func loadTemplateDetail(ctx context.Context, tx pgx.Tx, id uuid.UUID, reqVer *int) (TemplateDetail, error) {
	var out TemplateDetail
	t, err := scanTemplate(tx.QueryRow(ctx, `SELECT id, doc_type, paper, name, is_default, current_version,
		created_by, created_at, updated_at, version FROM print_templates WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, errTemplateNotFound()
	}
	if err != nil {
		return out, err
	}
	out.Template = t
	ver := t.CurrentVersion
	if reqVer != nil {
		ver = *reqVer
	}
	var rawCfg []byte
	err = tx.QueryRow(ctx, `SELECT config FROM print_template_versions WHERE template_id = $1 AND version = $2`,
		id, ver).Scan(&rawCfg)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, apperr.NotFound("Print template version not found.")
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(rawCfg, &out.Config); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) Templates(ctx context.Context, docType string) ([]Template, error) {
	if docType != "" && !slices.Contains(DocTypes, docType) {
		return nil, rowops.FieldErr("doc_type", "Unknown document type.")
	}
	out := []Template{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		q := `SELECT id, doc_type, paper, name, is_default, current_version, created_by, created_at, updated_at, version
			FROM print_templates`
		var args []any
		if docType != "" {
			q += ` WHERE doc_type = $1`
			args = append(args, docType)
		}
		q += ` ORDER BY doc_type ASC, is_default DESC, lower(name) ASC`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Template, error) { return scanTemplate(r) })
		if out == nil {
			out = []Template{}
		}
		return err
	})
	return out, err
}

func (s *Service) TemplateOf(ctx context.Context, id uuid.UUID) (TemplateDetail, error) {
	var out TemplateDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = loadTemplateDetail(ctx, tx, id, nil)
		return err
	})
	return out, err
}

func (s *Service) CreateTemplate(ctx context.Context, in CreateTemplateInput) (TemplateDetail, error) {
	f := httpx.FieldErrors{}
	docType := strings.TrimSpace(in.DocType)
	if !slices.Contains(DocTypes, docType) {
		f.Add("doc_type", "Choose a valid document type.")
	}
	paper := strings.TrimSpace(in.Paper)
	if !slices.Contains(Papers, paper) {
		f.Add("paper", "Use a4p, a4l, t58, or t80.")
	}
	name := strings.TrimSpace(in.Name)
	if len([]rune(name)) < 1 || len([]rune(name)) > 120 {
		f.Add("name", "Use 1–120 characters.")
	}
	cfg := in.Config
	validateConfig(&f, &cfg)
	if err := f.Err(); err != nil {
		return TemplateDetail{}, err
	}

	var out TemplateDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		if in.IsDefault {
			if _, err := tx.Exec(ctx, `UPDATE print_templates SET is_default = false, version = version + 1
				WHERE doc_type = $1 AND is_default`, docType); err != nil {
				return err
			}
		}
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO print_templates
			(id, tenant_id, doc_type, paper, name, is_default, current_version, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, 1, $7)`,
			id, t.TenantID, docType, paper, name, in.IsDefault, t.UserID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return apperr.Conflict("DUPLICATE_NAME", fmt.Sprintf("A %s template named %q already exists.", docType, name))
			}
			return err
		}
		cfgBytes, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO print_template_versions
			(id, tenant_id, template_id, version, config, created_by)
			VALUES ($1, $2, $3, 1, $4, $5)`,
			uuid.Must(uuid.NewV7()), t.TenantID, id, cfgBytes, t.UserID); err != nil {
			return err
		}
		out, err = loadTemplateDetail(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "printing.template.created", "print_template", id, nil, out)
	})
	return out, err
}

func (s *Service) UpdateTemplate(ctx context.Context, id uuid.UUID, in UpdateTemplateInput) (TemplateDetail, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	if in.Name != nil {
		nm := strings.TrimSpace(*in.Name)
		if len([]rune(nm)) < 1 || len([]rune(nm)) > 120 {
			f.Add("name", "Use 1–120 characters.")
		}
	}
	if in.Paper != nil && !slices.Contains(Papers, strings.TrimSpace(*in.Paper)) {
		f.Add("paper", "Use a4p, a4l, t58, or t80.")
	}
	var nextCfg *TemplateConfig
	if in.Config != nil {
		cp := *in.Config
		validateConfig(&f, &cp)
		nextCfg = &cp
	}
	if err := f.Err(); err != nil {
		return TemplateDetail{}, err
	}

	var out TemplateDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var curDocType, curPaper, curName string
		var curDefault bool
		var curCfgVer, curVer int
		err := tx.QueryRow(ctx, `SELECT doc_type, paper, name, is_default, current_version, version
			FROM print_templates WHERE id = $1 FOR UPDATE`, id).
			Scan(&curDocType, &curPaper, &curName, &curDefault, &curCfgVer, &curVer)
		if errors.Is(err, pgx.ErrNoRows) {
			return errTemplateNotFound()
		}
		if err != nil {
			return err
		}
		if curVer != *in.Version {
			return rowops.ErrVersion()
		}
		before, err := loadTemplateDetail(ctx, tx, id, nil)
		if err != nil {
			return err
		}

		paper := curPaper
		if in.Paper != nil {
			paper = strings.TrimSpace(*in.Paper)
		}
		name := curName
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		isDefault := curDefault
		if in.IsDefault != nil {
			if !*in.IsDefault && curDefault {
				return apperr.Conflict("CANNOT_UNSET_DEFAULT", "Set another template as default instead of unsetting the active default.")
			}
			isDefault = *in.IsDefault
		}
		if isDefault && !curDefault {
			if _, err := tx.Exec(ctx, `UPDATE print_templates SET is_default = false, version = version + 1
				WHERE doc_type = $1 AND id <> $2 AND is_default`, curDocType, id); err != nil {
				return err
			}
		}

		newCfgVer := curCfgVer
		if nextCfg != nil {
			newCfgVer = curCfgVer + 1
			cfgBytes, err := json.Marshal(*nextCfg)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO print_template_versions
				(id, tenant_id, template_id, version, config, created_by)
				VALUES ($1, $2, $3, $4, $5, $6)`,
				uuid.Must(uuid.NewV7()), t.TenantID, id, newCfgVer, cfgBytes, t.UserID); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE print_templates
			SET paper = $2, name = $3, is_default = $4, current_version = $5, version = version + 1
			WHERE id = $1`, id, paper, name, isDefault, newCfgVer); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return apperr.Conflict("DUPLICATE_NAME", fmt.Sprintf("A %s template named %q already exists.", curDocType, name))
			}
			return err
		}

		out, err = loadTemplateDetail(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "printing.template.updated", "print_template", id, before, out)
	})
	return out, err
}

func (s *Service) DuplicateTemplate(ctx context.Context, id uuid.UUID, in DuplicateInput) (TemplateDetail, error) {
	customName := strings.TrimSpace(in.Name)
	if len([]rune(customName)) > 120 {
		return TemplateDetail{}, rowops.FieldErr("name", "Use at most 120 characters.")
	}
	var out TemplateDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		src, err := loadTemplateDetail(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		name := customName
		if name == "" {
			name = src.Name + " (Copy)"
			if len([]rune(name)) > 120 {
				name = string([]rune(src.Name)[:112]) + " (Copy)"
			}
		}
		newID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO print_templates
			(id, tenant_id, doc_type, paper, name, is_default, current_version, created_by)
			VALUES ($1, $2, $3, $4, $5, false, 1, $6)`,
			newID, t.TenantID, src.DocType, src.Paper, name, t.UserID); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return apperr.Conflict("DUPLICATE_NAME", fmt.Sprintf("A %s template named %q already exists.", src.DocType, name))
			}
			return err
		}
		cfgBytes, err := json.Marshal(src.Config)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO print_template_versions
			(id, tenant_id, template_id, version, config, created_by)
			VALUES ($1, $2, $3, 1, $4, $5)`,
			uuid.Must(uuid.NewV7()), t.TenantID, newID, cfgBytes, t.UserID); err != nil {
			return err
		}
		out, err = loadTemplateDetail(ctx, tx, newID, nil)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "printing.template.duplicated", "print_template", newID, nil, out)
	})
	return out, err
}

func (s *Service) SetDefault(ctx context.Context, id uuid.UUID) (TemplateDetail, error) {
	var out TemplateDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var docType string
		var wasDefault bool
		err := tx.QueryRow(ctx, `SELECT doc_type, is_default FROM print_templates WHERE id = $1 FOR UPDATE`, id).
			Scan(&docType, &wasDefault)
		if errors.Is(err, pgx.ErrNoRows) {
			return errTemplateNotFound()
		}
		if err != nil {
			return err
		}
		if !wasDefault {
			if _, err := tx.Exec(ctx, `UPDATE print_templates SET is_default = false, version = version + 1
				WHERE doc_type = $1 AND id <> $2 AND is_default`, docType, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE print_templates SET is_default = true, version = version + 1
				WHERE id = $1`, id); err != nil {
				return err
			}
		}
		out, err = loadTemplateDetail(ctx, tx, id, nil)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "printing.template.set_default", "print_template", id, nil, out)
	})
	return out, err
}

func (s *Service) DeleteTemplate(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var isDefault bool
		var name, docType string
		err := tx.QueryRow(ctx, `SELECT doc_type, name, is_default FROM print_templates WHERE id = $1 FOR UPDATE`, id).
			Scan(&docType, &name, &isDefault)
		if errors.Is(err, pgx.ErrNoRows) {
			return errTemplateNotFound()
		}
		if err != nil {
			return err
		}
		if isDefault {
			return apperr.Conflict("CANNOT_DELETE_DEFAULT", "Set another template as default before deleting this one.")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM print_templates WHERE id = $1`, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "printing.template.deleted", "print_template", id,
			map[string]any{"doc_type": docType, "name": name}, nil)
	})
}

func (s *Service) Versions(ctx context.Context, id uuid.UUID) ([]TemplateVersion, error) {
	out := []TemplateVersion{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM print_templates WHERE id = $1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errTemplateNotFound()
		}
		rows, err := tx.Query(ctx, `SELECT id, template_id, version, config, created_by, created_at
			FROM print_template_versions WHERE template_id = $1 ORDER BY version DESC`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v TemplateVersion
			var rawCfg []byte
			if err := rows.Scan(&v.ID, &v.TemplateID, &v.Version, &rawCfg, &v.CreatedBy, &v.CreatedAt); err != nil {
				return err
			}
			if err := json.Unmarshal(rawCfg, &v.Config); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}
