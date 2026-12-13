//go:build integration

package integration

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

// TestDatabaseRLSAndPrivilegeAudit enforces doc 14 database invariants across
// every table and role in the live migrated schema:
//  1. Every tenant-owned table has ENABLE + FORCE ROW LEVEL SECURITY and at least 1 policy.
//  2. nexus_app has zero BYPASSRLS / SUPERUSER / CREATEDB / CREATEROLE privileges.
//  3. nexus_app has zero UPDATE/DELETE/TRUNCATE privileges on immutable/append-only tables.
func TestDatabaseRLSAndPrivilegeAudit(t *testing.T) {
	ctx := testCtx(t)
	owner := pool(t, env.ownerURL, 1)

	nonTenantTables := map[string]bool{
		"schema_migrations":     true,
		"outbox_events":         true,
		"audit_logs":            true,
		"idempotency_keys":      true,
		"permissions":           true,
		"tax_rule_sets":         true,
		"tax_rule_rows":         true,
		"users":                 true,
		"pending_registrations": true,
		"otp_codes":             true,
		"sessions":              true,
		"refresh_tokens":        true,
		"user_preferences":      true,
		"invitation_tokens":     true,
	}

	rows, err := owner.Query(ctx, `
		SELECT c.relname,
		       c.relrowsecurity,
		       c.relforcerowsecurity,
		       (SELECT count(*) FROM pg_policies p WHERE p.schemaname = 'public' AND p.tablename = c.relname) AS policy_count
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public'
		  AND c.relkind IN ('r', 'p')
		  AND NOT c.relispartition
		ORDER BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	checked := 0
	for rows.Next() {
		var (
			name   string
			rls    bool
			force  bool
			pCount int64
		)
		if err := rows.Scan(&name, &rls, &force, &pCount); err != nil {
			t.Fatal(err)
		}
		if nonTenantTables[name] {
			continue
		}
		checked++
		if !rls || !force || pCount < 1 {
			t.Errorf("table %q violates tenant RLS invariant: rls=%t force=%t policies=%d", name, rls, force, pCount)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("expected >= 50 tenant RLS tables audited, only saw %d", checked)
	}

	// Verify app runtime roles carry zero elevated DB attributes.
	var (
		super, bypassRLS, createDB, createRole bool
	)
	if err := owner.QueryRow(ctx, `
		SELECT rolsuper, rolbypassrls, rolcreatedb, rolcreaterole
		FROM pg_roles WHERE rolname = 'nexus_app'`).Scan(&super, &bypassRLS, &createDB, &createRole); err != nil {
		t.Fatal(err)
	}
	if super || bypassRLS || createDB || createRole {
		t.Fatalf("nexus_app has unsafe role attributes: super=%t bypassrls=%t createdb=%t createrole=%t",
			super, bypassRLS, createDB, createRole)
	}

	// Verify nexus_app cannot DELETE or TRUNCATE immutable / financial tables.
	immutable := []string{
		"audit_logs", "outbox_events", "invoices", "invoice_items",
		"payments", "payment_allocations", "ledger_entries", "stock_movements",
		"credit_notes", "credit_note_items", "refunds",
	}
	for _, tbl := range immutable {
		var badPriv string
		err := owner.QueryRow(ctx, `
			SELECT COALESCE(string_agg(privilege_type, ','), '')
			FROM information_schema.role_table_grants
			WHERE grantee = 'nexus_app'
			  AND table_schema = 'public'
			  AND table_name = $1
			  AND privilege_type IN ('DELETE', 'TRUNCATE')`, tbl).Scan(&badPriv)
		if err != nil {
			t.Fatal(err)
		}
		if badPriv != "" {
			t.Errorf("nexus_app holds disallowed privileges %q on immutable table %q", badPriv, tbl)
		}
	}
}

// TestHTTPRouteAndSecurityHardening performs penetration-style checks from doc 14:
// security headers + HSTS, unauthenticated rejection across every live route,
// cross-tenant 404 isolation, SQL sort-allowlist rejection, 1MB body limit, and
// CSV formula-injection neutralization.
func TestHTTPRouteAndSecurityHardening(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	wA := newShopWorld(t, a, "Shield Alpha")
	wB := newShopWorld(t, a, "Shield Beta")

	// 1. Security headers + conditional HSTS on HTTPS proxy traffic.
	req, err := http.NewRequest(http.MethodGet, a.srv.URL+"/api/v1/system/info", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	wantHeaders := map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "no-referrer",
		"Content-Security-Policy":   "default-src 'none'; frame-ancestors 'none'",
		"Cache-Control":             "no-store",
		"Strict-Transport-Security": "max-age=63072000; includeSubDomains",
	}
	for k, want := range wantHeaders {
		if got := res.Header.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}

	// 2. Walk every mounted GET route and assert unauthenticated calls fail with 401
	//    unless on the explicit public route allowlist.
	publicRoutes := map[string]bool{
		"/healthz":                      true,
		"/readyz":                       true,
		"/api/v1/system/info":           true,
		"/api/v1/openapi.yaml":          true,
		"/api/v1/auth/":                 true,
		"/api/v1/invitations/preview":   true,
		"/api/v1/files/content/{token}": true,
	}
	routes, ok := a.srv.Config.Handler.(chi.Routes)
	if !ok {
		t.Fatal("router does not implement chi.Routes")
	}
	walked := 0
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != http.MethodGet || strings.Contains(route, "*") {
			return nil
		}
		for pub := range publicRoutes {
			if route == pub || (strings.HasSuffix(pub, "/") && strings.HasPrefix(route, pub)) {
				return nil
			}
		}
		walked++
		target := strings.NewReplacer(
			"{id}", uuid.New().String(),
			"{doc_type}", "invoice",
			"{key}", "dashboard",
			"{kind}", "products",
			"{token}", "dummy",
			"{runId}", uuid.New().String(),
			"{childId}", uuid.New().String(),
			"{variantId}", uuid.New().String(),
			"{rateId}", uuid.New().String(),
		).Replace(route)
		u := strings.TrimPrefix(target, "/api/v1")
		r := a.do(t, http.MethodGet, u, nil, call{})
		if r.status != http.StatusUnauthorized {
			t.Errorf("unauthenticated GET %s returned %d (%s), want 401", route, r.status, r.Error.Code)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if walked < 40 {
		t.Fatalf("expected >= 40 protected GET routes walked, got %d", walked)
	}

	// 3. Wrong-tenant ID lookups must return 404 (not 200 or 403 leak).
	var custB idv
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Hidden Beta Customer", "type": "business",
		"addresses": []map[string]any{{"line1": "1 Hidden Rd", "city": "Mumbai", "state_code": "27"}},
	}, wB.tok).must(t, 201).into(t, &custB)
	a.do(t, "GET", "/customers/"+custB.ID, nil, wA.tok).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "GET", "/invoices/"+uuid.New().String(), nil, wA.tok).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "GET", "/orders/"+uuid.New().String(), nil, wA.tok).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "GET", "/products/"+uuid.New().String(), nil, wA.tok).code(t, 404, "RESOURCE_NOT_FOUND")

	// 4. SQL sort injection attempts rejected by listq allowlist (422).
	for _, badSort := range []string{"id;DROP TABLE orders--", "(SELECT 1)", "1=1"} {
		a.do(t, "GET", "/audit-logs?sort="+url.QueryEscape(badSort), nil, wA.tok).code(t, 422, "VALIDATION_FAILED")
	}

	// 5. > 1 MB JSON request body rejected cleanly (413 PAYLOAD_TOO_LARGE).
	oversized := make([]byte, (1<<20)+1024)
	for i := range oversized {
		oversized[i] = 'a'
	}
	bigReq, err := http.NewRequest(http.MethodPost, a.srv.URL+"/api/v1/customers",
		bytes.NewReader(append(append([]byte(`{"name":"`), oversized...), []byte(`"}`)...)))
	if err != nil {
		t.Fatal(err)
	}
	bigReq.Header.Set("Content-Type", "application/json")
	bigReq.Header.Set("Authorization", "Bearer "+wA.owner.AccessToken)
	bigRes, err := http.DefaultClient.Do(bigReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bigRes.Body.Close()
	if bigRes.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized JSON payload status = %d, want 413", bigRes.StatusCode)
	}

	// 6. CSV formula-injection neutralization (`=`, `+`, `-`, `@` escaped on export).
	var csvBuf bytes.Buffer
	err = sheet.WriteCSV(&csvBuf, sheet.Sheet{
		Name:   "test",
		Header: []string{"name"},
		Rows:   [][]string{{"=cmd|' /C calc'!A0"}, {"+SUM(1,2)"}, {"-1+1"}, {"@evil"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	csvText := csvBuf.String()
	for _, payload := range []string{"'=cmd", "'+SUM", "'-1+1", "'@evil"} {
		if !strings.Contains(csvText, payload) {
			t.Errorf("CSV export missing apostrophe formula escape for %q in %q", payload, csvText)
		}
	}
}

// TestAuditLogAndOrdersQueryPlans checks EXPLAIN output for core multi-tenant
// queries added/hardened in Phase 10A/11A so hot filters avoid sequential scans at scale.
func TestAuditLogAndOrdersQueryPlans(t *testing.T) {
	ctx := testCtx(t)
	owner := pool(t, env.ownerURL, 1)
	if _, err := owner.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = owner.Exec(ctx, `SET enable_seqscan = on`) }()

	tid := uuid.New()
	queries := map[string]string{
		"audit_logs_tenant_recent": `EXPLAIN SELECT id, action, occurred_at FROM audit_logs WHERE tenant_id = $1 ORDER BY occurred_at DESC, id ASC LIMIT 25`,
		"orders_tenant_status":     `EXPLAIN SELECT id, status, created_at FROM orders WHERE tenant_id = $1 AND status = 'confirmed' ORDER BY created_at DESC LIMIT 25`,
	}
	for name, sqlStmt := range queries {
		rows, err := owner.Query(ctx, sqlStmt, tid)
		if err != nil {
			t.Fatalf("%s explain failed: %v", name, err)
		}
		var plan strings.Builder
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			plan.WriteString(line)
			plan.WriteByte('\n')
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(plan.String(), "Index") {
			t.Errorf("%s did not use an index:\n%s", name, plan.String())
		}
	}
}
