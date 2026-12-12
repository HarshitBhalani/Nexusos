// Package dataio runs imports and exports of master data (doc 08 §Imports,
// doc 10). An import is a job: upload a file → validate in the worker (every
// row is checked and stored with its errors and the action it would take) →
// preview → commit in the worker, row by row, through the same services the
// API uses, so every business rule, audit entry and permission applies.
// Commit is resumable: it only processes rows still `valid`, and re-checks
// whether each record exists right before writing it.
package dataio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/modules/catalog"
	"github.com/nexusos/nexusos/server/internal/modules/customers"
	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// Task types (doc 04: module:action).
const (
	TaskImportValidate = "import:validate"
	TaskImportCommit   = "import:commit"
	TaskExportRun      = "export:run"
)

// Task is the payload of every dataio task. The worker runs it as the
// requesting user inside that user's tenant, under RLS.
type Task struct {
	TenantID uuid.UUID `json:"tenant_id"`
	UserID   uuid.UUID `json:"user_id"`
	JobID    uuid.UUID `json:"job_id"`
}

// Queue sends tasks to the worker.
type Queue interface {
	Enqueue(ctx context.Context, taskType string, t Task) error
}

// ReportExporter renders a report sheet for background export jobs.
type ReportExporter interface {
	ExportReport(ctx context.Context, tx pgx.Tx, params map[string]any, c Caller) (sheet.Sheet, error)
}

// Caller is what the requester was allowed to do when the job was created.
// It is stored on the job; the worker applies it.
type Caller struct {
	CanSeeCost       bool        `json:"can_see_cost"`
	CanApprove       bool        `json:"can_approve"`
	RestrictBranches bool        `json:"restrict_branches,omitempty"`
	BranchIDs        []uuid.UUID `json:"branch_ids,omitempty"`
}

type Service struct {
	tx        *database.TxManager
	files     *files.Service
	catalog   *catalog.Service
	customers *customers.Service
	pricing   *pricing.Service
	reports   ReportExporter
	queue     Queue
}

func NewService(tx *database.TxManager, f *files.Service, cat *catalog.Service, cust *customers.Service,
	pr *pricing.Service, q Queue) *Service {
	return &Service{tx: tx, files: f, catalog: cat, customers: cust, pricing: pr, queue: q}
}

// SetQueue replaces the queue (tests run tasks inline).
func (s *Service) SetQueue(q Queue) { s.queue = q }

// SetReportExporter wires the report runner into the export worker.
func (s *Service) SetReportExporter(r ReportExporter) { s.reports = r }

func tc(ctx context.Context) tenancy.Context { return rowops.Tenancy(ctx) }

// enqueue sends a task after the job row is committed. If the queue is down
// the job is marked failed so it never sits in `queued` forever.
func (s *Service) enqueue(ctx context.Context, table, taskType string, jobID uuid.UUID) error {
	t := tc(ctx)
	err := s.queue.Enqueue(ctx, taskType, Task{TenantID: t.TenantID, UserID: t.UserID, JobID: jobID})
	if err == nil {
		return nil
	}
	_ = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `UPDATE `+table+` SET status = 'failed', error = 'The job could not be queued. Start it again.' WHERE id = $1`, jobID)
		return e
	})
	return apperr.New(apperr.KindUnavailable, "SERVICE_UNAVAILABLE", "Background processing is unavailable. Try again shortly.").WithCause(err)
}

// ───────────────────────────── Import jobs ─────────────────────────────

type ImportJob struct {
	ID              uuid.UUID      `json:"id"`
	Kind            string         `json:"kind"`
	FileID          uuid.UUID      `json:"file_id"`
	Filename        string         `json:"filename"`
	Options         map[string]any `json:"options"`
	Status          string         `json:"status"`
	Mode            *string        `json:"mode"`
	TotalRows       int            `json:"total_rows"`
	ErrorRows       int            `json:"error_rows"`
	CreateRows      int            `json:"create_rows"`
	UpdateRows      int            `json:"update_rows"`
	CommittedRows   int            `json:"committed_rows"`
	SkippedRows     int            `json:"skipped_rows"`
	FailedRows      int            `json:"failed_rows"`
	Error           *string        `json:"error"`
	CreatedAt       time.Time      `json:"created_at"`
	ValidatedAt     *time.Time     `json:"validated_at"`
	CommitStartedAt *time.Time     `json:"commit_started_at"`
	CompletedAt     *time.Time     `json:"completed_at"`

	createdBy uuid.UUID
	caller    Caller
}

const jobCols = `j.id, j.kind, j.file_id, f.filename, j.options, j.status, j.mode, j.total_rows, j.error_rows,
	j.create_rows, j.update_rows, j.committed_rows, j.skipped_rows, j.failed_rows, j.error, j.created_at,
	j.validated_at, j.commit_started_at, j.completed_at, j.created_by, j.caller`

const jobFrom = ` FROM import_jobs j JOIN files f ON f.tenant_id = j.tenant_id AND f.id = j.file_id `

func scanJob(row pgx.Row) (ImportJob, error) {
	var j ImportJob
	var opts, caller []byte
	err := row.Scan(&j.ID, &j.Kind, &j.FileID, &j.Filename, &opts, &j.Status, &j.Mode, &j.TotalRows, &j.ErrorRows,
		&j.CreateRows, &j.UpdateRows, &j.CommittedRows, &j.SkippedRows, &j.FailedRows, &j.Error, &j.CreatedAt,
		&j.ValidatedAt, &j.CommitStartedAt, &j.CompletedAt, &j.createdBy, &caller)
	if err != nil {
		return j, err
	}
	if err := json.Unmarshal(opts, &j.Options); err != nil {
		return j, err
	}
	return j, json.Unmarshal(caller, &j.caller)
}

// loadJob returns a job of the current user (jobs are private to their
// requester, like their files).
func loadJob(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (ImportJob, error) {
	q := `SELECT ` + jobCols + jobFrom + `WHERE j.id = $1 AND j.created_by = $2`
	if lock {
		q += ` FOR UPDATE OF j`
	}
	j, err := scanJob(tx.QueryRow(ctx, q, id, tc(ctx).UserID))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, apperr.NotFound("Import not found.")
	}
	return j, err
}

type ImportInput struct {
	Kind    string         `json:"kind"`
	FileID  uuid.UUID      `json:"file_id"`
	Options map[string]any `json:"options"`
}

// CreateImport records the job and queues validation. The handler has
// checked the kind's permission.
func (s *Service) CreateImport(ctx context.Context, in ImportInput, c Caller) (ImportJob, error) {
	k, ok := kinds[in.Kind]
	if !ok {
		return ImportJob{}, rowops.FieldErr("kind", "Use products, customers or price_list_items.")
	}
	if in.Options == nil {
		in.Options = map[string]any{}
	}
	var job ImportJob
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		f, err := files.ReadyFile(ctx, tx, in.FileID, files.KindImport, "file_id")
		if err != nil {
			return err
		}
		if f.CreatedBy == nil || *f.CreatedBy != tc(ctx).UserID {
			return rowops.FieldErr("file_id", "No such file.")
		}
		opts, err := k.options(ctx, tx, in.Options)
		if err != nil {
			return err
		}
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO import_jobs (id, tenant_id, kind, file_id, options, caller, created_by)
			VALUES ($1, app_current_tenant(), $2, $3, $4, $5, $6)`, id, in.Kind, in.FileID, opts, c, tc(ctx).UserID); err != nil {
			return err
		}
		if err := rowops.Record(ctx, tx, "import.created", "import_job", id, nil,
			map[string]any{"kind": in.Kind, "file_id": in.FileID, "options": opts}); err != nil {
			return err
		}
		job, err = loadJob(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return job, err
	}
	if err := s.enqueue(ctx, "import_jobs", TaskImportValidate, job.ID); err != nil {
		return job, err
	}
	return job, nil
}

func (s *Service) Import(ctx context.Context, id uuid.UUID) (ImportJob, error) {
	var j ImportJob
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		j, err = loadJob(ctx, tx, id, false)
		return err
	})
	return j, err
}

var JobListSpec = listq.Spec{
	Sorts:       map[string]string{"created_at": "j.created_at"},
	DefaultSort: "-created_at",
	IDColumn:    "j.id",
}

// Imports lists the current user's import jobs, newest first.
func (s *Service) Imports(ctx context.Context, p listq.Params, kind string) ([]ImportJob, listq.Meta, error) {
	var w listq.Where
	w.Add("j.created_by = ?", tc(ctx).UserID)
	if kind != "" {
		w.Add("j.kind = ?", kind)
	}
	out := []ImportJob{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM import_jobs j `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `SELECT `+jobCols+jobFrom+w.SQL()+` ORDER BY `+p.OrderBy()+
			` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ImportJob, error) { return scanJob(r) })
		return err
	})
	return out, p.Meta(total), err
}

// ImportRow is one row of the file as validated (and, later, committed).
type ImportRow struct {
	RowNo    int               `json:"row_no"`
	Data     map[string]string `json:"data"`
	Errors   map[string]string `json:"errors"`
	Status   string            `json:"status"`
	Action   *string           `json:"action"`
	TargetID *uuid.UUID        `json:"target_id"`
	Message  *string           `json:"message"`
}

var RowListSpec = listq.Spec{
	Sorts:       map[string]string{"row_no": "r.row_no"},
	DefaultSort: "row_no",
	IDColumn:    "r.id",
}

var rowStatuses = map[string]bool{"valid": true, "error": true, "committed": true, "skipped": true, "failed": true}

func (s *Service) Rows(ctx context.Context, jobID uuid.UUID, p listq.Params, status []string) ([]ImportRow, listq.Meta, error) {
	for _, st := range status {
		if !rowStatuses[st] {
			return nil, listq.Meta{}, rowops.FieldErr("status", "Use valid, error, committed, skipped or failed.")
		}
	}
	var w listq.Where
	w.Add("r.job_id = ?", jobID)
	if len(status) > 0 {
		w.Add("r.status = ANY(?)", status)
	}
	out := []ImportRow{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if _, err := loadJob(ctx, tx, jobID, false); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM import_rows r `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `SELECT r.row_no, r.data, r.errors, r.status, r.action, r.target_id, r.message
			FROM import_rows r `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ImportRow, error) {
			var ir ImportRow
			err := r.Scan(&ir.RowNo, &ir.Data, &ir.Errors, &ir.Status, &ir.Action, &ir.TargetID, &ir.Message)
			return ir, err
		})
		return err
	})
	return out, p.Meta(total), err
}

type CommitInput struct {
	Mode string `json:"mode"`
}

// Commit starts writing the valid rows. Repeating it with the same mode while
// committing or after completion returns the job unchanged.
func (s *Service) Commit(ctx context.Context, id uuid.UUID, in CommitInput, canUpdate bool) (ImportJob, error) {
	if in.Mode != "skip_duplicates" && in.Mode != "update_existing" {
		return ImportJob{}, rowops.FieldErr("mode", "Use skip_duplicates or update_existing.")
	}
	var job ImportJob
	start := false
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		j, err := loadJob(ctx, tx, id, true)
		if err != nil {
			return err
		}
		switch j.Status {
		case "committing", "completed":
			if j.Mode == nil || *j.Mode != in.Mode {
				return apperr.Conflict("INVALID_STATE", "This import is already being committed with another mode.")
			}
			job = j
			return nil
		case "validated":
		default:
			return apperr.Conflict("INVALID_STATE", "Only a validated import can be committed.").
				WithDetails(map[string]any{"status": j.Status})
		}
		if in.Mode == "update_existing" && !canUpdate {
			return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to update existing records.")
		}
		if j.CreateRows+j.UpdateRows == 0 {
			return apperr.Validation("NOTHING_TO_COMMIT", "The file has no valid rows.")
		}
		if _, err := tx.Exec(ctx, `UPDATE import_jobs SET status = 'committing', mode = $2, commit_started_at = now()
			WHERE id = $1`, id, in.Mode); err != nil {
			return err
		}
		if err := rowops.Record(ctx, tx, "import.commit_started", "import_job", id, nil, map[string]any{"mode": in.Mode}); err != nil {
			return err
		}
		start = true
		job, err = loadJob(ctx, tx, id, false)
		return err
	})
	if err != nil || !start {
		return job, err
	}
	if err := s.enqueue(ctx, "import_jobs", TaskImportCommit, id); err != nil {
		return job, err
	}
	return job, nil
}

// ───────────────────────────── Worker entry ─────────────────────────────

// Run executes a task as its requester. Unknown or finished jobs are no-ops,
// so redelivered tasks are harmless.
func (s *Service) Run(ctx context.Context, taskType string, t Task) error {
	if t.TenantID == uuid.Nil || t.UserID == uuid.Nil || t.JobID == uuid.Nil {
		return fmt.Errorf("dataio: incomplete task %+v", t)
	}
	ctx = tenancy.With(ctx, tenancy.Context{TenantID: t.TenantID, UserID: t.UserID})
	switch taskType {
	case TaskImportValidate:
		return s.runValidate(ctx, t.JobID)
	case TaskImportCommit:
		return s.runCommit(ctx, t.JobID)
	case TaskExportRun:
		return s.runExport(ctx, t.JobID)
	}
	return fmt.Errorf("dataio: unknown task %q", taskType)
}

// failJob records a problem with the file as a whole.
func (s *Service) failJob(ctx context.Context, table string, id uuid.UUID, msg string) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE `+table+` SET status = 'failed', error = $2 WHERE id = $1`, id, msg)
		return err
	})
}

// userMessage turns an error from a service into a row message.
func userMessage(err error) (string, map[string]string) {
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Kind == apperr.KindInternal {
		return "Unexpected error; the row was not saved.", nil
	}
	fields := map[string]string{}
	if f, ok := ae.Details["fields"].(map[string]any); ok {
		for k, v := range f {
			fields[k] = fmt.Sprint(v)
		}
	}
	return ae.Message, fields
}

// BulkEnqueuer is the platform queue (jobs.AsynqEnqueuer).
type BulkEnqueuer interface {
	EnqueueBulk(ctx context.Context, taskType string, payload any, taskID string) error
}

type bulkQueue struct{ e BulkEnqueuer }

func (q bulkQueue) Enqueue(ctx context.Context, taskType string, t Task) error {
	return q.e.EnqueueBulk(ctx, taskType, t, taskType+":"+t.JobID.String())
}

// QueueFrom adapts the platform queue.
func QueueFrom(e BulkEnqueuer) Queue { return bulkQueue{e} }

// Abandon marks a job failed after its task exhausted its retries, so it
// never stays "validating", "committing" or "running". Rows already
// committed stay committed and are listed with their status.
func (s *Service) Abandon(ctx context.Context, taskType string, t Task) error {
	ctx = tenancy.With(ctx, tenancy.Context{TenantID: t.TenantID, UserID: t.UserID})
	table := "import_jobs"
	if taskType == TaskExportRun {
		table = "export_jobs"
	}
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE `+table+` SET status = 'failed',
			error = 'Processing failed repeatedly. Rows already saved are listed; start a new import for the rest.'
			WHERE id = $1 AND status IN ('queued', 'validating', 'committing', 'running')`, t.JobID)
		return err
	})
}
