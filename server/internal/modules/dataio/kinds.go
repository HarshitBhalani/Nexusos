package dataio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

// column describes one column of a kind's template and export.
type column struct {
	Key      string
	Header   string
	Required bool // required when creating
	Numeric  bool // written as a number in XLSX
	CostOnly bool // only with products.cost.view
	Export   bool // export-only: accepted on import and ignored
	Help     string
}

// parsed is the result of checking one row: what to do and the input for it.
type parsed struct {
	errs   httpx.FieldErrors
	match  *uuid.UUID // existing record this row matches (update)
	key    string     // natural key for in-file duplicate detection ("" = none)
	keyCol string
	input  any // kind-specific, consumed by apply
}

// outcome of applying a row.
type outcome struct {
	status  string // committed | skipped | failed
	target  *uuid.UUID
	message string
	errs    map[string]string
}

// kind is one importable/exportable entity.
type kind interface {
	columns(c Caller) []column
	// options validates and normalises job options.
	options(ctx context.Context, tx pgx.Tx, in map[string]any) (map[string]any, error)
	// lookups loads reference data (units, groups…) once per run.
	lookups(ctx context.Context, tx pgx.Tx, job ImportJob) (any, error)
	// parse checks a row; existing records are looked up in tx.
	parse(ctx context.Context, tx pgx.Tx, lk any, job ImportJob, data map[string]string) parsed
	// apply writes a parsed row through the owning module's service.
	apply(ctx context.Context, s *Service, job ImportJob, p parsed) outcome
	// export writes the rows for an export job.
	export(ctx context.Context, tx pgx.Tx, params map[string]any, c Caller) (sheet.Sheet, error)
}

var kinds = map[string]kind{
	"products":         productsKind{},
	"customers":        customersKind{},
	"price_list_items": priceItemsKind{},
}

// mapHeader matches file headers to column keys. Unknown or repeated
// columns, missing required columns and columns the requester may not use
// fail the whole file: a misspelt header must never be silently dropped.
func mapHeader(header []string, cols []column, all []column) (map[int]string, error) {
	known := map[string]column{}
	for _, c := range cols {
		known[c.Key] = c
	}
	restricted := map[string]bool{}
	for _, c := range all {
		if _, ok := known[c.Key]; !ok {
			restricted[c.Key] = true
		}
	}
	idx := map[int]string{}
	seen := map[string]bool{}
	var unknown []string
	for i, h := range header {
		k := sheet.NormalizeHeader(h)
		if k == "" {
			return nil, &sheet.Error{Msg: fmt.Sprintf("Column %s has no header.", sheet.ColName(i))}
		}
		if restricted[k] {
			return nil, &sheet.Error{Msg: fmt.Sprintf("You don't have permission to import the %q column. Remove it and upload again.", h)}
		}
		if _, ok := known[k]; !ok {
			unknown = append(unknown, h)
			continue
		}
		if seen[k] {
			return nil, &sheet.Error{Msg: fmt.Sprintf("The column %q appears twice.", h)}
		}
		seen[k] = true
		idx[i] = k
	}
	if len(unknown) > 0 {
		return nil, &sheet.Error{Msg: "Unknown columns: " + strings.Join(unknown, ", ") + ". Use the template's headers."}
	}
	var missing []string
	for _, c := range cols {
		if c.Required && !seen[c.Key] {
			missing = append(missing, c.Header)
		}
	}
	if len(missing) > 0 {
		return nil, &sheet.Error{Msg: "Missing required columns: " + strings.Join(missing, ", ") + "."}
	}
	return idx, nil
}

func allColumns(k kind) []column { return k.columns(Caller{CanSeeCost: true, CanApprove: true}) }

// ───────────────────────────── Validate ─────────────────────────────

func (s *Service) runValidate(ctx context.Context, id uuid.UUID) error {
	var job ImportJob
	proceed := false
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		j, err := loadJob(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if j.Status != "queued" && j.Status != "validating" { // validating: a previous attempt died
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE import_jobs SET status = 'validating' WHERE id = $1`, id); err != nil {
			return err
		}
		job, proceed = j, true
		return nil
	})
	if err != nil || !proceed {
		return ignoreNotFound(err)
	}
	k := kinds[job.Kind]

	var data []byte
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		f, err := files.Get(ctx, tx, job.FileID, false)
		if err != nil {
			return err
		}
		data, err = s.files.ReadAll(ctx, f)
		return err
	})
	if err != nil {
		return err
	}
	format, err := sheet.Detect(head(data))
	var tbl sheet.Table
	if err == nil {
		tbl, err = sheet.Read(data, format, sheet.DefaultLimits)
	}
	var colIdx map[int]string
	if err == nil {
		colIdx, err = mapHeader(tbl.Header, k.columns(job.caller), allColumns(k))
	}
	if err == nil && len(tbl.Rows) == 0 {
		err = &sheet.Error{Msg: "The file has a header but no rows."}
	}
	var se *sheet.Error
	if errors.As(err, &se) {
		return s.failJob(ctx, "import_jobs", id, se.Msg)
	}
	if err != nil {
		return err
	}

	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		lk, err := k.lookups(ctx, tx, job)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM import_rows WHERE job_id = $1`, id); err != nil {
			return err
		}
		b := newRowBatch(id)
		firstSeen := map[string]int{}
		creates, updates, errs := 0, 0, 0
		for _, r := range tbl.Rows {
			d := map[string]string{}
			for i, key := range colIdx {
				if v := r.Values[i]; v != "" {
					d[key] = v
				}
			}
			p := k.parse(ctx, tx, lk, job, d)
			if p.key != "" {
				if line, dup := firstSeen[p.key]; dup {
					p.errs.Add(p.keyCol, fmt.Sprintf("Repeats row %d.", line))
				} else {
					firstSeen[p.key] = r.Line
				}
			}
			status, action := "valid", "create"
			if p.match != nil {
				action = "update"
			}
			if len(p.errs) > 0 {
				status = "error"
				errs++
			} else if p.match != nil {
				updates++
			} else {
				creates++
			}
			if err := b.add(r.Line, d, p.errs, status, action, p.match); err != nil {
				return err
			}
			if b.full() {
				if err := b.flush(ctx, tx); err != nil {
					return err
				}
			}
		}
		if err := b.flush(ctx, tx); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE import_jobs SET status = 'validated', validated_at = now(), total_rows = $2,
			error_rows = $3, create_rows = $4, update_rows = $5 WHERE id = $1`, id, len(tbl.Rows), errs, creates, updates)
		return err
	})
}

func head(b []byte) []byte {
	if len(b) > 4096 {
		return b[:4096]
	}
	return b
}

func ignoreNotFound(err error) error {
	if isNotFound(err) {
		return nil // job deleted or not this user's: nothing to do
	}
	return err
}

// rowBatch inserts import rows in multi-row statements.
type rowBatch struct {
	job               uuid.UUID
	nos               []int
	data, errs        [][]byte
	statuses, actions []string
	targets           []*uuid.UUID
}

func newRowBatch(job uuid.UUID) *rowBatch { return &rowBatch{job: job} }

func (b *rowBatch) add(no int, d map[string]string, e httpx.FieldErrors, status, action string, target *uuid.UUID) error {
	dj, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if e == nil {
		e = httpx.FieldErrors{}
	}
	ej, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b.nos = append(b.nos, no)
	b.data = append(b.data, dj)
	b.errs = append(b.errs, ej)
	b.statuses = append(b.statuses, status)
	if status == "error" {
		action = ""
		target = nil
	}
	b.actions = append(b.actions, action)
	b.targets = append(b.targets, target)
	return nil
}

func (b *rowBatch) full() bool { return len(b.nos) >= 1000 }

func (b *rowBatch) flush(ctx context.Context, tx pgx.Tx) error {
	if len(b.nos) == 0 {
		return nil
	}
	data := make([]string, len(b.data))
	errs := make([]string, len(b.errs))
	for i := range b.data {
		data[i], errs[i] = string(b.data[i]), string(b.errs[i])
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO import_rows (tenant_id, job_id, row_no, data, errors, status, action, target_id)
		SELECT app_current_tenant(), $1, u.no, u.data::jsonb, u.errs::jsonb, u.status, NULLIF(u.action, ''), u.target
		FROM unnest($2::int[], $3::text[], $4::text[], $5::text[], $6::text[], $7::uuid[])
		     AS u(no, data, errs, status, action, target)`,
		b.job, b.nos, data, errs, b.statuses, b.actions, b.targets)
	*b = rowBatch{job: b.job}
	return err
}

// ───────────────────────────── Commit ─────────────────────────────

func (s *Service) runCommit(ctx context.Context, id uuid.UUID) error {
	var job ImportJob
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		job, err = loadJob(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return ignoreNotFound(err)
	}
	if job.Status != "committing" {
		return nil
	}
	k := kinds[job.Kind]
	var lk any
	if err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		lk, err = k.lookups(ctx, tx, job)
		return err
	}); err != nil {
		return err
	}

	for {
		type pending struct {
			id   uuid.UUID
			data map[string]string
		}
		var batch []pending
		err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT id, data FROM import_rows WHERE job_id = $1 AND status = 'valid'
				ORDER BY row_no LIMIT 200`, id)
			if err != nil {
				return err
			}
			batch, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (pending, error) {
				var p pending
				err := r.Scan(&p.id, &p.data)
				return p, err
			})
			return err
		})
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for _, row := range batch {
			var p parsed
			if err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
				p = k.parse(ctx, tx, lk, job, row.data) // re-checked now: data may have changed since validation
				return nil
			}); err != nil {
				return err
			}
			var out outcome
			switch {
			case len(p.errs) > 0:
				out = outcome{status: "failed", message: "The row is no longer valid.", errs: p.errs}
			case p.match != nil && *job.Mode == "skip_duplicates":
				out = outcome{status: "skipped", target: p.match, message: "A matching record exists."}
			default:
				out = k.apply(ctx, s, job, p)
			}
			if out.errs == nil {
				out.errs = map[string]string{}
			}
			errsJSON, _ := json.Marshal(out.errs)
			if err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `UPDATE import_rows SET status = $2, target_id = $3, message = NULLIF($4, ''),
					errors = CASE WHEN $2 = 'failed' THEN $5::jsonb ELSE errors END WHERE id = $1`,
					row.id, out.status, out.target, out.message, string(errsJSON))
				return err
			}); err != nil {
				return err
			}
		}
	}

	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE import_jobs j SET status = 'completed', completed_at = now(),
			       committed_rows = c.committed, skipped_rows = c.skipped, failed_rows = c.failed
			FROM (SELECT count(*) FILTER (WHERE status = 'committed') AS committed,
			             count(*) FILTER (WHERE status = 'skipped') AS skipped,
			             count(*) FILTER (WHERE status = 'failed') AS failed
			      FROM import_rows WHERE job_id = $1) c
			WHERE j.id = $1 AND j.status = 'committing'`, id)
		if err != nil {
			return err
		}
		var counts map[string]int
		if err := tx.QueryRow(ctx, `SELECT jsonb_build_object('committed', committed_rows, 'skipped', skipped_rows,
			'failed', failed_rows) FROM import_jobs WHERE id = $1`, id).Scan(&counts); err != nil {
			return err
		}
		return recordAudit(ctx, tx, "import.completed", "import_job", id, counts)
	})
}

// ───────────────────────────── Templates ─────────────────────────────

// Template returns a header-only file for a kind; XLSX adds an
// Instructions sheet describing each column.
func Template(kindName, format string, c Caller) ([]byte, string, error) {
	k, ok := kinds[kindName]
	if !ok {
		return nil, "", errNotFoundKind()
	}
	var header []string
	var help [][]string
	for _, col := range k.columns(c) {
		if col.Export {
			continue
		}
		header = append(header, col.Header)
		req := ""
		if col.Required {
			req = "Required"
		}
		help = append(help, []string{col.Header, req, col.Help})
	}
	sort.SliceStable(help, func(i, j int) bool { return help[i][1] > help[j][1] })
	return writeSheet(format, sheet.Sheet{Name: kindName, Header: header},
		sheet.Sheet{Name: "Instructions", Header: []string{"Column", "Required", "How to fill it"}, Rows: help})
}
