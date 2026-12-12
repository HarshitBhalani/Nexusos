// Package search provides read-only permission- and branch-scoped global search
// (Ctrl/Cmd+K) across customers, products, orders, invoices, payments, team
// members and branches, plus per-user recent searches.
package search

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const (
	TypeCustomers = "customers"
	TypeProducts  = "products"
	TypeOrders    = "orders"
	TypeInvoices  = "invoices"
	TypePayments  = "payments"
	TypeTeam      = "team"
	TypeBranches  = "branches"
)

var AllTypes = []string{
	TypeCustomers,
	TypeProducts,
	TypeOrders,
	TypeInvoices,
	TypePayments,
	TypeTeam,
	TypeBranches,
}

type Hit struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Status   string `json:"status,omitempty"`
	Link     string `json:"link"`
	rank     int
}

type SearchResult struct {
	Query string   `json:"query"`
	Types []string `json:"types"`
	Hits  []Hit    `json:"hits"`
}

type RecentSearch struct {
	ID         uuid.UUID  `json:"id"`
	Query      string     `json:"query"`
	Types      []string   `json:"types"`
	EntityType string     `json:"entity_type,omitempty"`
	EntityID   *uuid.UUID `json:"entity_id,omitempty"`
	Label      string     `json:"label,omitempty"`
	Link       string     `json:"link,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type RecentSearchInput struct {
	Query      string     `json:"query"`
	Types      []string   `json:"types"`
	EntityType string     `json:"entity_type"`
	EntityID   *uuid.UUID `json:"entity_id"`
	Label      string     `json:"label"`
	Link       string     `json:"link"`
}

type Service struct {
	tx *database.TxManager
}

func NewService(tx *database.TxManager) *Service {
	return &Service{tx: tx}
}

func parseTypes(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return slices.Clone(AllTypes), nil
	}
	parts := strings.Split(raw, ",")
	seen := map[string]bool{}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(strings.ToLower(p))
		if t == "" {
			continue
		}
		if !slices.Contains(AllTypes, t) {
			return nil, rowops.FieldErr("types", fmt.Sprintf("Unknown search type %q.", t))
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return slices.Clone(AllTypes), nil
	}
	return out, nil
}

type branchScope struct {
	restrict bool
	ids      []uuid.UUID
}

func scopeForPerm(a access.Access, perm string) (allowed bool, sc branchScope) {
	if !a.Perms.Has(perm) {
		return false, branchScope{}
	}
	if a.Perms.AllBranches() {
		return true, branchScope{restrict: false}
	}
	for _, s := range a.Perms.BranchIDs() {
		if a.Perms.HasInBranch(perm, s) {
			if id, err := uuid.Parse(s); err == nil {
				sc.ids = append(sc.ids, id)
			}
		}
	}
	sc.restrict = true
	return len(sc.ids) > 0, sc
}

func (s *Service) Search(ctx context.Context, rawQ, rawTypes string, limit int) (SearchResult, error) {
	q := strings.TrimSpace(rawQ)
	requestedTypes, err := parseTypes(rawTypes)
	if err != nil {
		return SearchResult{}, err
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	a, hasAccess := access.From(ctx)
	if !hasAccess {
		return SearchResult{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "Access context required.")
	}

	out := SearchResult{Query: q, Types: []string{}, Hits: []Hit{}}
	if q == "" {
		return out, nil
	}

	like := listq.LikePattern(q)
	prefix := q + "%"
	perType := max(5, (limit+1)/2)

	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		for _, typ := range requestedTypes {
			var (
				hits []Hit
				qErr error
			)
			switch typ {
			case TypeCustomers:
				if !a.Perms.Has(permissions.CustomerView) {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchCustomers(ctx, tx, q, prefix, like, perType)
			case TypeProducts:
				if !a.Perms.Has(permissions.ProductView) {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchProducts(ctx, tx, q, prefix, like, perType)
			case TypeOrders:
				ok, sc := scopeForPerm(a, permissions.OrderView)
				if !ok {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchOrders(ctx, tx, q, prefix, like, sc, perType)
			case TypeInvoices:
				ok, sc := scopeForPerm(a, permissions.InvoiceView)
				if !ok {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchInvoices(ctx, tx, q, prefix, like, sc, perType)
			case TypePayments:
				ok, sc := scopeForPerm(a, permissions.PaymentView)
				if !ok {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchPayments(ctx, tx, q, prefix, like, sc, perType)
			case TypeTeam:
				if !a.Perms.Has(permissions.TeamMemberView) {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchTeam(ctx, tx, q, prefix, like, perType)
			case TypeBranches:
				ok, sc := scopeForPerm(a, permissions.OrgBranchView)
				if !ok {
					continue
				}
				out.Types = append(out.Types, typ)
				hits, qErr = searchBranches(ctx, tx, q, prefix, like, sc, perType)
			}
			if qErr != nil {
				return qErr
			}
			out.Hits = append(out.Hits, hits...)
		}
		return nil
	})
	if err != nil {
		return SearchResult{}, err
	}

	sort.SliceStable(out.Hits, func(i, j int) bool {
		if out.Hits[i].rank != out.Hits[j].rank {
			return out.Hits[i].rank < out.Hits[j].rank
		}
		return out.Hits[i].Title < out.Hits[j].Title
	})
	if len(out.Hits) > limit {
		out.Hits = out.Hits[:limit]
	}
	return out, nil
}

func searchCustomers(ctx context.Context, tx pgx.Tx, exact, prefix, like string, limit int) ([]Hit, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, name, code, COALESCE(phone, ''), COALESCE(gstin, ''), status,
			CASE
				WHEN lower(code) = lower($1) OR lower(COALESCE(phone,'')) = lower($1) OR lower(COALESCE(gstin,'')) = lower($1) THEN 0
				WHEN name ILIKE $2 OR code ILIKE $2 THEN 1
				ELSE 2
			END AS rnk
		FROM customers
		WHERE archived_at IS NULL
		  AND (name ILIKE $3 OR code ILIKE $3 OR COALESCE(phone, '') ILIKE $3 OR COALESCE(gstin, '') ILIKE $3)
		ORDER BY rnk ASC, name ASC
		LIMIT $4`, exact, prefix, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var name, code, phone, gstin, st string
		var rnk int
		if err := rows.Scan(&id, &name, &code, &phone, &gstin, &st, &rnk); err != nil {
			return nil, err
		}
		sub := code
		if phone != "" {
			sub += " · " + phone
		}
		if gstin != "" {
			sub += " · " + gstin
		}
		hits = append(hits, Hit{
			Type: TypeCustomers, ID: id.String(), Title: name, Subtitle: sub,
			Status: st, Link: "/customers/" + id.String(), rank: rnk,
		})
	}
	return hits, rows.Err()
}

func searchProducts(ctx context.Context, tx pgx.Tx, exact, prefix, like string, limit int) ([]Hit, error) {
	rows, err := tx.Query(ctx, `
		SELECT p.id, p.name, p.status,
			string_agg(DISTINCT pv.sku, ', ' ORDER BY pv.sku) AS skus,
			MIN(CASE
				WHEN lower(pv.sku) = lower($1) OR lower(COALESCE(pv.barcode,'')) = lower($1) THEN 0
				WHEN p.name ILIKE $2 OR pv.sku ILIKE $2 THEN 1
				ELSE 2
			END) AS rnk
		FROM products p
		JOIN product_variants pv ON pv.product_id = p.id
		WHERE p.archived_at IS NULL AND pv.archived_at IS NULL
		  AND (p.name ILIKE $3 OR pv.sku ILIKE $3 OR COALESCE(pv.barcode,'') ILIKE $3 OR pv.name ILIKE $3)
		GROUP BY p.id, p.name, p.status
		ORDER BY rnk ASC, p.name ASC
		LIMIT $4`, exact, prefix, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var name, st, skus string
		var rnk int
		if err := rows.Scan(&id, &name, &st, &skus, &rnk); err != nil {
			return nil, err
		}
		hits = append(hits, Hit{
			Type: TypeProducts, ID: id.String(), Title: name, Subtitle: skus,
			Status: st, Link: "/catalog/products/" + id.String(), rank: rnk,
		})
	}
	return hits, rows.Err()
}

func searchOrders(ctx context.Context, tx pgx.Tx, exact, prefix, like string, sc branchScope, limit int) ([]Hit, error) {
	args := []any{exact, prefix, like}
	branchSQL := ""
	if sc.restrict {
		args = append(args, sc.ids)
		branchSQL = fmt.Sprintf(" AND o.branch_id = ANY($%d)", len(args))
	}
	args = append(args, limit)
	rows, err := tx.Query(ctx, `
		SELECT o.id, COALESCE(o.number, 'Draft'), o.customer_name, b.code, o.grand_total::text, o.status,
			CASE
				WHEN lower(COALESCE(o.number,'')) = lower($1) THEN 0
				WHEN COALESCE(o.number,'') ILIKE $2 OR o.customer_name ILIKE $2 THEN 1
				ELSE 2
			END AS rnk
		FROM orders o
		JOIN branches b ON b.id = o.branch_id
		WHERE (COALESCE(o.number, '') ILIKE $3 OR o.customer_name ILIKE $3 OR COALESCE(o.customer_phone, '') ILIKE $3)`+branchSQL+`
		ORDER BY rnk ASC, o.created_at DESC
		LIMIT `+fmt.Sprintf("$%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var num, cust, bCode, total, st string
		var rnk int
		if err := rows.Scan(&id, &num, &cust, &bCode, &total, &st, &rnk); err != nil {
			return nil, err
		}
		title := num
		if cust != "" {
			title += " · " + cust
		}
		hits = append(hits, Hit{
			Type: TypeOrders, ID: id.String(), Title: title,
			Subtitle: fmt.Sprintf("%s · ₹%s", bCode, money.FormatDB(total)),
			Status:   st, Link: "/orders/" + id.String(), rank: rnk,
		})
	}
	return hits, rows.Err()
}

func searchInvoices(ctx context.Context, tx pgx.Tx, exact, prefix, like string, sc branchScope, limit int) ([]Hit, error) {
	args := []any{exact, prefix, like}
	branchSQL := ""
	if sc.restrict {
		args = append(args, sc.ids)
		branchSQL = fmt.Sprintf(" AND i.branch_id = ANY($%d)", len(args))
	}
	args = append(args, limit)
	rows, err := tx.Query(ctx, `
		SELECT i.id, COALESCE(i.number, 'DRAFT-' || substr(i.id::text, 1, 8)), i.customer_name, b.code, i.grand_total::text, i.status,
			CASE
				WHEN lower(COALESCE(i.number, '')) = lower($1) THEN 0
				WHEN COALESCE(i.number, '') ILIKE $2 OR i.customer_name ILIKE $2 THEN 1
				ELSE 2
			END AS rnk
		FROM invoices i
		JOIN branches b ON b.id = i.branch_id
		WHERE (COALESCE(i.number, '') ILIKE $3 OR i.customer_name ILIKE $3 OR COALESCE(i.customer_gstin, '') ILIKE $3)`+branchSQL+`
		ORDER BY rnk ASC, i.created_at DESC
		LIMIT `+fmt.Sprintf("$%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var num, cust, bCode, total, st string
		var rnk int
		if err := rows.Scan(&id, &num, &cust, &bCode, &total, &st, &rnk); err != nil {
			return nil, err
		}
		title := num
		if cust != "" {
			title += " · " + cust
		}
		hits = append(hits, Hit{
			Type: TypeInvoices, ID: id.String(), Title: title,
			Subtitle: fmt.Sprintf("%s · ₹%s", bCode, money.FormatDB(total)),
			Status:   st, Link: "/billing/invoices/" + id.String(), rank: rnk,
		})
	}
	return hits, rows.Err()
}

func searchPayments(ctx context.Context, tx pgx.Tx, exact, prefix, like string, sc branchScope, limit int) ([]Hit, error) {
	args := []any{exact, prefix, like}
	branchSQL := ""
	if sc.restrict {
		args = append(args, sc.ids)
		branchSQL = fmt.Sprintf(" AND pay.branch_id = ANY($%d)", len(args))
	}
	args = append(args, limit)
	rows, err := tx.Query(ctx, `
		SELECT pay.id, COALESCE(pay.number, 'Counter'), COALESCE(c.name, 'Walk-in'),
			pay.reference, pay.amount::text, pay.status,
			CASE
				WHEN lower(COALESCE(pay.number,'')) = lower($1) OR lower(pay.reference) = lower($1) THEN 0
				WHEN COALESCE(pay.number,'') ILIKE $2 OR COALESCE(c.name,'') ILIKE $2 THEN 1
				ELSE 2
			END AS rnk
		FROM payments pay
		LEFT JOIN customers c ON c.id = pay.customer_id
		WHERE (COALESCE(pay.number, '') ILIKE $3 OR pay.reference ILIKE $3 OR COALESCE(c.name, '') ILIKE $3)`+branchSQL+`
		ORDER BY rnk ASC, pay.received_on DESC, pay.created_at DESC
		LIMIT `+fmt.Sprintf("$%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var num, cust, ref, amt, st string
		var rnk int
		if err := rows.Scan(&id, &num, &cust, &ref, &amt, &st, &rnk); err != nil {
			return nil, err
		}
		sub := fmt.Sprintf("₹%s", money.FormatDB(amt))
		if ref != "" {
			sub += " · Ref " + ref
		}
		hits = append(hits, Hit{
			Type: TypePayments, ID: id.String(), Title: num + " · " + cust,
			Subtitle: sub, Status: st, Link: "/billing/payments/" + id.String(), rank: rnk,
		})
	}
	return hits, rows.Err()
}

func searchTeam(ctx context.Context, tx pgx.Tx, exact, prefix, like string, limit int) ([]Hit, error) {
	rows, err := tx.Query(ctx, `
		SELECT m.id, u.name, u.email::text, COALESCE(u.phone, ''), m.status,
			CASE
				WHEN lower(u.email::text) = lower($1) OR lower(COALESCE(u.phone,'')) = lower($1) THEN 0
				WHEN u.name ILIKE $2 OR u.email::text ILIKE $2 THEN 1
				ELSE 2
			END AS rnk
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE (u.name ILIKE $3 OR u.email::text ILIKE $3 OR COALESCE(u.phone, '') ILIKE $3)
		ORDER BY rnk ASC, u.name ASC
		LIMIT $4`, exact, prefix, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var name, email, phone, st string
		var rnk int
		if err := rows.Scan(&id, &name, &email, &phone, &st, &rnk); err != nil {
			return nil, err
		}
		sub := email
		if phone != "" {
			sub += " · " + phone
		}
		hits = append(hits, Hit{
			Type: TypeTeam, ID: id.String(), Title: name, Subtitle: sub,
			Status: st, Link: "/settings/team", rank: rnk,
		})
	}
	return hits, rows.Err()
}

func searchBranches(ctx context.Context, tx pgx.Tx, exact, prefix, like string, sc branchScope, limit int) ([]Hit, error) {
	args := []any{exact, prefix, like}
	branchSQL := ""
	if sc.restrict {
		args = append(args, sc.ids)
		branchSQL = fmt.Sprintf(" AND b.id = ANY($%d)", len(args))
	}
	args = append(args, limit)
	rows, err := tx.Query(ctx, `
		SELECT b.id, b.name, b.code, b.status,
			CASE
				WHEN lower(b.code) = lower($1) THEN 0
				WHEN b.name ILIKE $2 OR b.code ILIKE $2 THEN 1
				ELSE 2
			END AS rnk
		FROM branches b
		WHERE b.archived_at IS NULL
		  AND (b.name ILIKE $3 OR b.code ILIKE $3)`+branchSQL+`
		ORDER BY rnk ASC, b.name ASC
		LIMIT `+fmt.Sprintf("$%d", len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var id uuid.UUID
		var name, code, st string
		var rnk int
		if err := rows.Scan(&id, &name, &code, &st, &rnk); err != nil {
			return nil, err
		}
		hits = append(hits, Hit{
			Type: TypeBranches, ID: id.String(), Title: name, Subtitle: code,
			Status: st, Link: "/settings/branches", rank: rnk,
		})
	}
	return hits, rows.Err()
}

func (s *Service) Recent(ctx context.Context) ([]RecentSearch, error) {
	out := []RecentSearch{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, query, types, entity_type, entity_id, label, link, created_at
			FROM recent_searches
			WHERE user_id = $1
			ORDER BY created_at DESC
			LIMIT 15`, rowops.Tenancy(ctx).UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r RecentSearch
			if err := rows.Scan(&r.ID, &r.Query, &r.Types, &r.EntityType, &r.EntityID, &r.Label, &r.Link, &r.CreatedAt); err != nil {
				return err
			}
			if r.Types == nil {
				r.Types = []string{}
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) AddRecent(ctx context.Context, in RecentSearchInput) (RecentSearch, error) {
	f := httpx.FieldErrors{}
	q := strings.TrimSpace(in.Query)
	if len([]rune(q)) < 1 || len([]rune(q)) > 120 {
		f.Add("query", "Use 1–120 characters.")
	}
	for i, typ := range in.Types {
		if !slices.Contains(AllTypes, typ) {
			f.Add(fmt.Sprintf("types[%d]", i), "Unknown search type.")
		}
	}
	et := strings.TrimSpace(in.EntityType)
	if et != "" && !slices.Contains(AllTypes, et) {
		f.Add("entity_type", "Unknown entity type.")
	}
	if len([]rune(strings.TrimSpace(in.Label))) > 200 {
		f.Add("label", "Use at most 200 characters.")
	}
	if len([]rune(strings.TrimSpace(in.Link))) > 300 {
		f.Add("link", "Use at most 300 characters.")
	}
	if err := f.Err(); err != nil {
		return RecentSearch{}, err
	}
	types := in.Types
	if types == nil {
		types = []string{}
	}

	var out RecentSearch
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		if err := tx.QueryRow(ctx, `
			INSERT INTO recent_searches (id, tenant_id, user_id, query, types, entity_type, entity_id, label, link, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
			ON CONFLICT (tenant_id, user_id, lower(query)) DO UPDATE
			SET query = EXCLUDED.query,
			    types = EXCLUDED.types,
			    entity_type = EXCLUDED.entity_type,
			    entity_id = EXCLUDED.entity_id,
			    label = EXCLUDED.label,
			    link = EXCLUDED.link,
			    created_at = now()
			RETURNING id, query, types, entity_type, entity_id, label, link, created_at`,
			uuid.Must(uuid.NewV7()), t.TenantID, t.UserID, q, types, et, in.EntityID,
			strings.TrimSpace(in.Label), strings.TrimSpace(in.Link)).
			Scan(&out.ID, &out.Query, &out.Types, &out.EntityType, &out.EntityID, &out.Label, &out.Link, &out.CreatedAt); err != nil {
			return err
		}
		if out.Types == nil {
			out.Types = []string{}
		}
		// Keep at most the 20 most recent rows per user.
		_, err := tx.Exec(ctx, `
			DELETE FROM recent_searches
			WHERE user_id = $1 AND id NOT IN (
				SELECT id FROM recent_searches WHERE user_id = $1 ORDER BY created_at DESC LIMIT 20
			)`, t.UserID)
		return err
	})
	return out, err
}

func (s *Service) DeleteRecent(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM recent_searches WHERE id = $1 AND user_id = $2`,
			id, rowops.Tenancy(ctx).UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("Recent search not found.")
		}
		return nil
	})
}

func (s *Service) ClearRecent(ctx context.Context) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM recent_searches WHERE user_id = $1`, rowops.Tenancy(ctx).UserID)
		return err
	})
}
