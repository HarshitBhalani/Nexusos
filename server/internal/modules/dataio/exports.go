package dataio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

func recordAudit(ctx context.Context, tx pgx.Tx, action, entity string, id uuid.UUID, after any) error {
	return rowops.Record(ctx, tx, action, entity, id, nil, after)
}

func errNotFoundKind() error { return apperr.NotFound("No such import/export kind.") }

func isNotFound(err error) bool {
	var ae *apperr.Error
	return errors.As(err, &ae) && ae.Kind == apperr.KindNotFound
}

func writeSheet(format string, sheets ...sheet.Sheet) ([]byte, string, error) {
	var buf bytes.Buffer
	switch format {
	case "csv":
		if err := sheet.WriteCSV(&buf, sheets[0]); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), files.TypeCSV, nil
	case "xlsx", "":
		if err := sheet.WriteXLSX(&buf, sheets...); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), files.TypeXLSX, nil
	}
	return nil, "", rowops.FieldErr("format", "Use csv or xlsx.")
}

type ExportJob struct {
	ID          uuid.UUID      `json:"id"`
	Kind        string         `json:"kind"`
	Format      string         `json:"format"`
	Params      map[string]any `json:"params"`
	Status      string         `json:"status"`
	RowCount    *int           `json:"row_count"`
	Error       *string        `json:"error"`
	FileID      *uuid.UUID     `json:"file_id"`
	Download    *files.Link    `json:"download"` // when completed; short-lived
	CreatedAt   time.Time      `json:"created_at"`
	CompletedAt *time.Time     `json:"completed_at"`

	caller Caller
}

const exportCols = `id, kind, format, params, status, row_count, error, file_id, created_at, completed_at, caller`

func scanExport(row pgx.Row) (ExportJob, error) {
	var j ExportJob
	var params, caller []byte
	err := row.Scan(&j.ID, &j.Kind, &j.Format, &params, &j.Status, &j.RowCount, &j.Error, &j.FileID, &j.CreatedAt,
		&j.CompletedAt, &caller)
	if err != nil {
		return j, err
	}
	if err := json.Unmarshal(params, &j.Params); err != nil {
		return j, err
	}
	return j, json.Unmarshal(caller, &j.caller)
}

func (s *Service) loadExport(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (ExportJob, error) {
	q := `SELECT ` + exportCols + ` FROM export_jobs WHERE id = $1 AND created_by = $2`
	if lock {
		q += ` FOR UPDATE`
	}
	j, err := scanExport(tx.QueryRow(ctx, q, id, tc(ctx).UserID))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, apperr.NotFound("Export not found.")
	}
	if err != nil || j.FileID == nil || j.Status != "completed" {
		return j, err
	}
	f, err := files.Get(ctx, tx, *j.FileID, false)
	if err != nil {
		return j, err
	}
	link := s.files.SignedURL(f)
	j.Download = &link
	return j, nil
}

type ExportInput struct {
	Kind   string         `json:"kind"`
	Format string         `json:"format"`
	Params map[string]any `json:"params"`
}

// CreateExport queues an export. Exports contain what the requester could
// see when asking (e.g. cost prices only with products.cost.view).
func (s *Service) CreateExport(ctx context.Context, in ExportInput, c Caller) (ExportJob, error) {
	k, ok := kinds[in.Kind]
	if !ok {
		return ExportJob{}, rowops.FieldErr("kind", "Use products, customers or price_list_items.")
	}
	if in.Format == "" {
		in.Format = "xlsx"
	}
	if in.Format != "csv" && in.Format != "xlsx" {
		return ExportJob{}, rowops.FieldErr("format", "Use csv or xlsx.")
	}
	if in.Params == nil {
		in.Params = map[string]any{}
	}
	var job ExportJob
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		params, err := k.options(ctx, tx, in.Params)
		if err != nil {
			return err
		}
		if v, ok := in.Params["include_archived"].(bool); ok && v {
			params["include_archived"] = true
		}
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO export_jobs (id, tenant_id, kind, format, params, caller, created_by)
			VALUES ($1, app_current_tenant(), $2, $3, $4, $5, $6)`, id, in.Kind, in.Format, params, c, tc(ctx).UserID); err != nil {
			return err
		}
		if err := recordAudit(ctx, tx, "export.created", "export_job", id,
			map[string]any{"kind": in.Kind, "format": in.Format, "params": params}); err != nil {
			return err
		}
		job, err = s.loadExport(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return job, err
	}
	if err := s.enqueue(ctx, "export_jobs", TaskExportRun, job.ID); err != nil {
		return job, err
	}
	return job, nil
}

// CreateReportExport queues a background report export (csv/xlsx) using the
// caller's captured branch scope and cost permissions.
func (s *Service) CreateReportExport(ctx context.Context, format string, params map[string]any, c Caller) (ExportJob, error) {
	if format == "" {
		format = "xlsx"
	}
	if format != "csv" && format != "xlsx" {
		return ExportJob{}, rowops.FieldErr("format", "Use csv or xlsx.")
	}
	if params == nil {
		params = map[string]any{}
	}
	var job ExportJob
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO export_jobs (id, tenant_id, kind, format, params, caller, created_by)
			VALUES ($1, app_current_tenant(), 'report', $2, $3, $4, $5)`, id, format, params, c, tc(ctx).UserID); err != nil {
			return err
		}
		if err := recordAudit(ctx, tx, "report.exported", "export_job", id,
			map[string]any{"kind": "report", "format": format, "params": params}); err != nil {
			return err
		}
		var err error
		job, err = s.loadExport(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return job, err
	}
	if err := s.enqueue(ctx, "export_jobs", TaskExportRun, job.ID); err != nil {
		return job, err
	}
	return job, nil
}

func (s *Service) Export(ctx context.Context, id uuid.UUID) (ExportJob, error) {
	var j ExportJob
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		j, err = s.loadExport(ctx, tx, id, false)
		return err
	})
	return j, err
}

var ExportListSpec = listq.Spec{
	Sorts:       map[string]string{"created_at": "created_at"},
	DefaultSort: "-created_at",
	IDColumn:    "id",
}

// Exports lists the current user's exports (without download links; fetch
// one export for a fresh link).
func (s *Service) Exports(ctx context.Context, p listq.Params) ([]ExportJob, listq.Meta, error) {
	var w listq.Where
	w.Add("created_by = ?", tc(ctx).UserID)
	out := []ExportJob{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM export_jobs `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `SELECT `+exportCols+` FROM export_jobs `+w.SQL()+` ORDER BY `+p.OrderBy()+
			` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ExportJob, error) { return scanExport(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) runExport(ctx context.Context, id uuid.UUID) error {
	var job ExportJob
	proceed := false
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		j, err := s.loadExport(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if j.Status != "queued" && j.Status != "running" {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE export_jobs SET status = 'running' WHERE id = $1`, id); err != nil {
			return err
		}
		job, proceed = j, true
		return nil
	})
	if isNotFound(err) || (err == nil && !proceed) {
		return nil
	}
	if err != nil {
		return err
	}
	// One transaction: the file row and the job completion commit together.
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var (
			sh  sheet.Sheet
			err error
		)
		if job.Kind == "report" {
			if s.reports == nil {
				return errors.New("dataio: report exporter not wired")
			}
			sh, err = s.reports.ExportReport(ctx, tx, job.Params, job.caller)
		} else {
			k := kinds[job.Kind]
			sh, err = k.export(ctx, tx, job.Params, job.caller)
		}
		if err != nil {
			var ae *apperr.Error
			if errors.As(err, &ae) && ae.Kind != apperr.KindInternal {
				_, e := tx.Exec(ctx, `UPDATE export_jobs SET status = 'failed', error = $2 WHERE id = $1`, id, ae.Message)
				return e
			}
			return err
		}
		data, ct, err := writeSheet(job.Format, sh)
		if err != nil {
			return err
		}
		name := job.Kind + "-" + time.Now().UTC().Format("20060102-150405") + "." + job.Format
		f, err := s.files.SaveGenerated(ctx, tx, files.KindExport, name, ct, data, tc(ctx).UserID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE export_jobs SET status = 'completed', file_id = $2, row_count = $3, completed_at = now()
			WHERE id = $1`, id, f.ID, len(sh.Rows))
		return err
	})
}
