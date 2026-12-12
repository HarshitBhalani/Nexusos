package reports

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/modules/dataio"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

const dateLayout = time.DateOnly
const maxExportRows = 10000

type Service struct {
	tx   *database.TxManager
	data *dataio.Service
}

func NewService(tx *database.TxManager, data *dataio.Service) *Service {
	return &Service{tx: tx, data: data}
}

type ReportResult struct {
	Report Definition       `json:"report"`
	Rows   []map[string]any `json:"rows"`
	Totals map[string]any   `json:"totals"`
}

type Filter struct {
	BranchID      *uuid.UUID
	CustomerID    *uuid.UUID
	GroupID       *uuid.UUID
	PaymentModeID *uuid.UUID
	From, To      *time.Time
	Channel       string
	DocKind       string
	Status        string
	SupplyStatus  string
	OverdueOnly   bool
	LowStockOnly  bool
	LateOnly      bool
	Q             string
}

type branchScope struct {
	restrict bool
	ids      []uuid.UUID
	seeCost  bool
}

func scopeFromContext(ctx context.Context, perm string, requestedBranch *uuid.UUID) (branchScope, error) {
	a, ok := access.From(ctx)
	if !ok {
		return branchScope{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to view this report.")
	}
	sc := branchScope{seeCost: a.Perms.Has(permissions.ProductCostView)}
	if !a.Perms.AllBranches() {
		sc.restrict = true
		for _, s := range a.Perms.BranchIDs() {
			if id, err := uuid.Parse(s); err == nil {
				sc.ids = append(sc.ids, id)
			}
		}
	}
	if requestedBranch != nil && !a.Perms.HasInBranch(perm, requestedBranch.String()) {
		return sc, apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to that branch.")
	}
	return sc, nil
}

func scopeFromCaller(c dataio.Caller) branchScope {
	return branchScope{
		restrict: c.RestrictBranches,
		ids:      c.BranchIDs,
		seeCost:  c.CanSeeCost,
	}
}

func (s *Service) Catalogue(ctx context.Context) []Definition {
	a, ok := access.From(ctx)
	if !ok {
		return []Definition{}
	}
	canCost := a.Perms.Has(permissions.ProductCostView)
	out := make([]Definition, 0, len(allDefinitions))
	for _, d := range allDefinitions {
		if !a.Perms.Has(d.Permission) {
			continue
		}
		if d.Key == "stock_valuation" {
			d.Columns = stockColumns(canCost, d.Columns)
		}
		out = append(out, d)
	}
	return out
}

func (s *Service) Run(ctx context.Context, key string, f Filter, sortRaw string, page, pageSize int) (ReportResult, listq.Meta, error) {
	def, ok := findDefinition(key)
	if !ok {
		return ReportResult{}, listq.Meta{}, apperr.NotFound("Report not found.")
	}
	a, hasAccess := access.From(ctx)
	if !hasAccess || !a.Perms.Has(def.Permission) {
		return ReportResult{}, listq.Meta{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to view this report.")
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		errs := httpx.FieldErrors{}
		errs.Add("from", "Start date must be on or before end date.")
		return ReportResult{}, listq.Meta{}, errs.Err()
	}
	scope, err := scopeFromContext(ctx, def.Permission, f.BranchID)
	if err != nil {
		return ReportResult{}, listq.Meta{}, err
	}
	if def.Key == "stock_valuation" {
		def.Columns = stockColumns(scope.seeCost, def.Columns)
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 25
	}
	if pageSize > 200 {
		pageSize = 200
	}

	var res ReportResult
	var total int
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		res, total, err = execReport(ctx, tx, def, f, sortRaw, pageSize, (page-1)*pageSize, scope)
		return err
	})
	meta := listq.Meta{
		Page:       page,
		PageSize:   pageSize,
		Total:      total,
		TotalPages: max(1, (total+pageSize-1)/pageSize),
	}
	return res, meta, err
}

func (s *Service) Export(ctx context.Context, key, format string, rawParams map[string]string) (dataio.ExportJob, error) {
	def, ok := findDefinition(key)
	if !ok {
		return dataio.ExportJob{}, apperr.NotFound("Report not found.")
	}
	a, hasAccess := access.From(ctx)
	if !hasAccess || !a.Perms.Has(permissions.ReportExport) || !a.Perms.Has(def.Permission) {
		return dataio.ExportJob{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to export this report.")
	}
	f, err := filterFromMap(rawParams)
	if err != nil {
		return dataio.ExportJob{}, err
	}
	scope, err := scopeFromContext(ctx, def.Permission, f.BranchID)
	if err != nil {
		return dataio.ExportJob{}, err
	}
	caller := dataio.Caller{
		CanSeeCost:       scope.seeCost,
		RestrictBranches: scope.restrict,
		BranchIDs:        scope.ids,
	}
	params := map[string]any{"report_key": key}
	for k, v := range rawParams {
		if strings.TrimSpace(v) != "" {
			params[k] = strings.TrimSpace(v)
		}
	}
	return s.data.CreateReportExport(ctx, format, params, caller)
}

func (s *Service) ExportReport(ctx context.Context, tx pgx.Tx, params map[string]any, caller dataio.Caller) (sheet.Sheet, error) {
	key, _ := params["report_key"].(string)
	def, ok := findDefinition(key)
	if !ok {
		return sheet.Sheet{}, apperr.NotFound("Report not found.")
	}
	strParams := make(map[string]string, len(params))
	for k, v := range params {
		if k == "report_key" {
			continue
		}
		if sv, ok := v.(string); ok {
			strParams[k] = sv
		}
	}
	f, err := filterFromMap(strParams)
	if err != nil {
		return sheet.Sheet{}, err
	}
	scope := scopeFromCaller(caller)
	if def.Key == "stock_valuation" {
		def.Columns = stockColumns(scope.seeCost, def.Columns)
	}
	res, _, err := execReport(ctx, tx, def, f, "", maxExportRows, 0, scope)
	if err != nil {
		return sheet.Sheet{}, err
	}

	headers := make([]string, len(res.Report.Columns))
	numeric := make([]bool, len(res.Report.Columns))
	for i, c := range res.Report.Columns {
		headers[i] = c.Label
		numeric[i] = c.Type == "money" || c.Type == "number" || c.Type == "integer"
	}
	rows := make([][]string, 0, len(res.Rows)+1)
	for _, r := range res.Rows {
		row := make([]string, len(res.Report.Columns))
		for i, c := range res.Report.Columns {
			if val, exists := r[c.Key]; exists && val != nil {
				row[i] = fmt.Sprint(val)
			}
		}
		rows = append(rows, row)
	}
	return sheet.Sheet{
		Name:    def.Name,
		Header:  headers,
		Rows:    rows,
		Numeric: numeric,
	}, nil
}

func filterFromMap(m map[string]string) (Filter, error) {
	errs := httpx.FieldErrors{}
	var f Filter
	parseUUID := func(key string) *uuid.UUID {
		v := strings.TrimSpace(m[key])
		if v == "" {
			return nil
		}
		u, err := uuid.Parse(v)
		if err != nil {
			errs.Add(key, "Choose a valid id.")
			return nil
		}
		return &u
	}
	parseDate := func(key string) *time.Time {
		v := strings.TrimSpace(m[key])
		if v == "" {
			return nil
		}
		d, err := time.Parse(dateLayout, v)
		if err != nil {
			errs.Add(key, "Use a date like 2026-04-01.")
			return nil
		}
		return &d
	}
	f.BranchID = parseUUID("branch_id")
	f.CustomerID = parseUUID("customer_id")
	f.GroupID = parseUUID("group_id")
	f.PaymentModeID = parseUUID("payment_mode_id")
	f.From = parseDate("from")
	f.To = parseDate("to")
	f.Channel = strings.TrimSpace(m["channel"])
	f.DocKind = strings.TrimSpace(m["doc_kind"])
	f.Status = strings.TrimSpace(m["status"])
	f.SupplyStatus = strings.TrimSpace(m["supply_status"])
	f.OverdueOnly = m["overdue_only"] == "true"
	f.LowStockOnly = m["low_stock_only"] == "true"
	f.LateOnly = m["late"] == "true"
	f.Q = strings.TrimSpace(m["q"])
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		errs.Add("from", "Start date must be on or before end date.")
	}
	return f, errs.Err()
}
