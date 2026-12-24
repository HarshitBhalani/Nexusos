//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/platform/database"
)

type auditLogItemDTO struct {
	ID         uuid.UUID       `json:"id"`
	TenantID   *uuid.UUID      `json:"tenant_id"`
	ActorType  string          `json:"actor_type"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	ActorName  *string         `json:"actor_name"`
	ActorEmail *string         `json:"actor_email"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   *uuid.UUID      `json:"entity_id"`
	After      json.RawMessage `json:"after"`
	Reason     *string         `json:"reason"`
	OccurredAt time.Time       `json:"occurred_at"`
}

type platformTenantDTO struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	Slug              string    `json:"slug"`
	Status            string    `json:"status"`
	OwnerEmail        string    `json:"owner_email"`
	BranchCount       int64     `json:"branch_count"`
	ActiveMemberCount int64     `json:"active_member_count"`
	CompletedSteps    int64     `json:"completed_steps"`
	TotalSteps        int       `json:"total_steps"`
	SuspendedReason   *string   `json:"suspended_reason"`
	Version           int       `json:"version"`
}

type supportGrantDTO struct {
	ID              uuid.UUID  `json:"id"`
	TenantID        uuid.UUID  `json:"tenant_id"`
	TenantName      string     `json:"tenant_name"`
	PlatformUserID  uuid.UUID  `json:"platform_user_id"`
	Reason          string     `json:"reason"`
	Scope           string     `json:"scope"`
	DurationHours   int        `json:"duration_hours"`
	Status          string     `json:"status"`
	EffectiveStatus string     `json:"effective_status"`
	ExpiresAt       *time.Time `json:"expires_at"`
	Version         int        `json:"version"`
}

func makePlatformAdmin(t *testing.T, a *app, prefix string) (session, call) {
	t.Helper()
	ctx := testCtx(t)
	s := a.signUp(t, uniqueEmail(prefix), prefix+" Co")
	if _, err := pool(t, env.ownerURL, 1).Exec(ctx,
		`UPDATE users SET is_platform_admin = true WHERE id = $1`, s.User.ID); err != nil {
		t.Fatal(err)
	}
	return s, call{token: s.AccessToken}
}

func TestAuditLogsViewerAndIsolation(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	wA := newShopWorld(t, a, "Audit Alpha")
	wB := newShopWorld(t, a, "Audit Beta")

	cashier := call{token: staffTokenIn(t, a, wA.owner, "cashier", wA.b1)}
	a.do(t, "GET", "/audit-logs", nil, cashier).code(t, 403, "FORBIDDEN")

	var custA idv
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Alpha Customer One", "type": "business",
		"addresses": []map[string]any{{"line1": "10 Fort St", "city": "Mumbai", "state_code": "27"}},
	}, wA.tok).must(t, 201).into(t, &custA)

	var custB idv
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Beta Customer Secret", "type": "business",
		"addresses": []map[string]any{{"line1": "20 Fort St", "city": "Mumbai", "state_code": "27"}},
	}, wB.tok).must(t, 201).into(t, &custB)

	today := time.Now().UTC().Format("2006-01-02")
	var logs []auditLogItemDTO
	r := a.do(t, "GET", "/audit-logs?entity_type=customer&entity_id="+custA.ID+"&from="+today+"&to="+today, nil, wA.tok).must(t, 200)
	r.into(t, &logs)
	if len(logs) == 0 || logs[0].EntityType != "customer" || logs[0].ActorName == nil || *logs[0].ActorName == "" {
		t.Fatalf("expected populated customer audit logs for tenant A, got %+v", logs)
	}
	for _, entry := range logs {
		if entry.TenantID == nil || *entry.TenantID != wA.owner.Tenant.ID {
			t.Fatalf("leaked audit entry outside tenant A: %+v", entry)
		}
		if entry.EntityID != nil && entry.EntityID.String() == custB.ID {
			t.Fatalf("leaked tenant B entity in tenant A audit viewer")
		}
	}

	// Actor filter by owner email works and query q works.
	var actorLogs []auditLogItemDTO
	a.do(t, "GET", "/audit-logs?actor="+wA.owner.User.Email+"&action=customer.created", nil, wA.tok).must(t, 200).into(t, &actorLogs)
	if len(actorLogs) == 0 {
		t.Fatalf("expected actor-filtered logs for %s", wA.owner.User.Email)
	}
}

func TestPlatformAdminDirectorySuspendOnboardingAndHealth(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	tag := uuid.NewString()[:8]
	wA := newShopWorld(t, a, "MehtaDist "+tag)
	wB := a.signUp(t, uniqueEmail("bharat-ob-"+tag), "BharatOb "+tag)

	// Non-admin caller must be denied on every /platform/* endpoint.
	a.do(t, "GET", "/platform/tenants", nil, wA.tok).code(t, 403, "FORBIDDEN")
	a.do(t, "GET", "/platform/onboarding", nil, wA.tok).code(t, 403, "FORBIDDEN")
	a.do(t, "GET", "/platform/health", nil, wA.tok).code(t, 403, "FORBIDDEN")
	a.do(t, "POST", "/platform/tenants/"+wA.owner.Tenant.ID.String()+"/suspend", map[string]any{
		"reason": "unauthorized attempt",
	}, wA.tok).code(t, 403, "FORBIDDEN")

	_, adminTok := makePlatformAdmin(t, a, "platadmin")

	// Verify /me surfaces is_platform_admin = true.
	var me struct {
		User struct {
			IsPlatformAdmin bool `json:"is_platform_admin"`
		} `json:"user"`
	}
	a.do(t, "GET", "/me", nil, adminTok).must(t, 200).into(t, &me)
	if !me.User.IsPlatformAdmin {
		t.Fatal("expected /me user.is_platform_admin=true")
	}

	// Tenants directory includes counts and metadata without business rows.
	var dir []platformTenantDTO
	a.do(t, "GET", "/platform/tenants?q="+wA.owner.Tenant.Slug, nil, adminTok).must(t, 200).into(t, &dir)
	if len(dir) != 1 || dir[0].ID != wA.owner.Tenant.ID || dir[0].BranchCount < 1 || dir[0].ActiveMemberCount < 1 {
		t.Fatalf("unexpected platform tenants directory result: %+v", dir)
	}

	// Onboarding pipeline tracks onboarding tenants.
	var ob struct {
		Summary struct {
			TotalTenants int64 `json:"total_tenants"`
			InOnboarding int64 `json:"in_onboarding"`
		} `json:"summary"`
		Items []platformTenantDTO `json:"items"`
	}
	a.do(t, "GET", "/platform/onboarding?q="+wB.Tenant.Slug, nil, adminTok).must(t, 200).into(t, &ob)
	if ob.Summary.InOnboarding < 1 || len(ob.Items) != 1 || ob.Items[0].ID != wB.Tenant.ID {
		t.Fatalf("expected onboarding tenant Bharat, got %+v", ob)
	}

	// Tenant A works before suspension (populates Redis access cache).
	a.do(t, "GET", "/branches", nil, wA.tok).must(t, 200)

	// Suspend requires reason >= 5 chars.
	a.do(t, "POST", "/platform/tenants/"+wA.owner.Tenant.ID.String()+"/suspend", map[string]any{
		"reason": "bad",
	}, adminTok).code(t, 422, "VALIDATION_FAILED")

	// Suspend Tenant A; Redis access cache must invalidate immediately.
	var detail struct {
		platformTenantDTO
		RecentPlatformAudit []auditLogItemDTO `json:"recent_platform_audit"`
	}
	a.do(t, "POST", "/platform/tenants/"+wA.owner.Tenant.ID.String()+"/suspend", map[string]any{
		"reason":  "Non-payment review hold",
		"version": dir[0].Version,
	}, adminTok).must(t, 200).into(t, &detail)
	if detail.Status != "suspended" || detail.SuspendedReason == nil || *detail.SuspendedReason != "Non-payment review hold" {
		t.Fatalf("unexpected suspended tenant detail: %+v", detail)
	}
	a.do(t, "GET", "/branches", nil, wA.tok).code(t, 403, "TENANT_SUSPENDED")

	// Platform audit log shows platform_admin suspension without exposing tenant's internal 'user' logs.
	var pAudit []auditLogItemDTO
	a.do(t, "GET", "/platform/audit-logs?tenant_id="+wA.owner.Tenant.ID.String(), nil, adminTok).must(t, 200).into(t, &pAudit)
	if len(pAudit) == 0 || pAudit[0].ActorType != "platform_admin" || pAudit[0].Action != "tenant.suspended" {
		t.Fatalf("unexpected platform audit logs: %+v", pAudit)
	}

	// Resume Tenant A restores access immediately.
	a.do(t, "POST", "/platform/tenants/"+wA.owner.Tenant.ID.String()+"/resume", map[string]any{
		"reason":  "Cleared by billing review",
		"version": detail.Version,
	}, adminTok).must(t, 200)
	a.do(t, "GET", "/branches", nil, wA.tok).must(t, 200)

	// Health endpoint returns DB + Redis + runtime status.
	var health struct {
		Status   string `json:"status"`
		Database struct {
			Status  string `json:"status"`
			Details struct {
				TenantsTotal int64 `json:"tenants_total"`
			} `json:"details"`
		} `json:"database"`
		Redis struct {
			Status string `json:"status"`
		} `json:"redis"`
	}
	a.do(t, "GET", "/platform/health", nil, adminTok).must(t, 200).into(t, &health)
	if health.Status != "healthy" || health.Database.Status != "ok" || health.Redis.Status != "ok" {
		t.Fatalf("unexpected platform health: %+v", health)
	}
	// Counters run in the admin's platform scope, so they see real tenants.
	if health.Database.Details.TenantsTotal < 1 {
		t.Fatalf("tenants_total %d, want >= 1", health.Database.Details.TenantsTotal)
	}
}

func TestPlatformSupportAccessGrantsAndEnforcement(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Kiran Support Shop")
	admin, adminTok := makePlatformAdmin(t, a, "supportop")

	var cust idv
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Confidential Buyer Pvt Ltd", "type": "business",
		"addresses": []map[string]any{{"line1": "55 Marine Drive", "city": "Mumbai", "state_code": "27"}},
	}, w.tok).must(t, 201).into(t, &cust)

	tid := w.owner.Tenant.ID.String()

	// Exit test A13 (1): without an approved grant, platform admin CANNOT read tenant data or audit logs.
	a.do(t, "GET", "/platform/tenants/"+tid+"/audit-logs", nil, adminTok).code(t, 403, "SUPPORT_ACCESS_REQUIRED")
	a.do(t, "GET", "/customers", nil, call{
		token:   adminTok.token,
		headers: map[string]string{"X-Support-Grant-ID": uuid.New().String()},
	}).code(t, 403, "SUPPORT_ACCESS_DENIED")

	// Request a read-only 2-hour support grant.
	var grant supportGrantDTO
	a.do(t, "POST", "/platform/support-access", map[string]any{
		"tenant_id":      tid,
		"reason":         "Investigate GST invoice rounding report",
		"scope":          "read",
		"duration_hours": 2,
	}, adminTok).must(t, 201).into(t, &grant)
	if grant.Status != "requested" || grant.Scope != "read" || grant.DurationHours != 2 {
		t.Fatalf("unexpected created grant: %+v", grant)
	}

	// The requester cannot approve their own grant even in SQL: in their own
	// (platform) scope the row is read-only.
	func() {
		ctx := testCtx(t)
		tx, err := pool(t, env.appURL, 1).Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := database.SetScope(ctx, tx, uuid.Nil, admin.User.ID); err != nil {
			t.Fatal(err)
		}
		var seen int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM support_access_grants WHERE id = $1`, grant.ID).Scan(&seen); err != nil || seen != 1 {
			t.Fatalf("requester should see own grant: %d %v", seen, err)
		}
		tag, err := tx.Exec(ctx, `UPDATE support_access_grants SET status = 'approved', approved_at = now(),
			expires_at = now() + interval '1 hour' WHERE id = $1`, grant.ID)
		if err != nil || tag.RowsAffected() != 0 {
			t.Fatalf("requester self-approved in SQL: rows=%d err=%v", tag.RowsAffected(), err)
		}
	}()

	// Duplicate pending request is blocked.
	a.do(t, "POST", "/platform/support-access", map[string]any{
		"tenant_id": tid, "reason": "Duplicate request should fail",
	}, adminTok).code(t, 409, "SUPPORT_ACCESS_EXISTS")

	// Pending grant STILL blocks access.
	a.do(t, "GET", "/platform/tenants/"+tid+"/audit-logs", nil, adminTok).code(t, 403, "SUPPORT_ACCESS_REQUIRED")
	supCall := call{token: adminTok.token, headers: map[string]string{"X-Support-Grant-ID": grant.ID.String()}}
	a.do(t, "GET", "/customers", nil, supCall).code(t, 403, "SUPPORT_ACCESS_DENIED")

	// Tenant owner sees and approves the grant.
	var tenantGrants []supportGrantDTO
	a.do(t, "GET", "/support-access?status=requested", nil, w.tok).must(t, 200).into(t, &tenantGrants)
	if len(tenantGrants) != 1 || tenantGrants[0].ID != grant.ID {
		t.Fatalf("expected requested grant in tenant list, got %+v", tenantGrants)
	}
	a.do(t, "POST", "/support-access/"+grant.ID.String()+"/approve", map[string]any{
		"note": "Approved for GST ticket",
	}, w.tok).must(t, 200).into(t, &grant)
	if grant.Status != "approved" || grant.ExpiresAt == nil {
		t.Fatalf("expected approved grant with expires_at, got %+v", grant)
	}

	// With approved read grant, reads succeed AND every support action is audited with actor_type='platform_support'.
	var supCustomers []struct {
		ID string `json:"id"`
	}
	a.do(t, "GET", "/customers", nil, supCall).must(t, 200).into(t, &supCustomers)
	if len(supCustomers) == 0 {
		t.Fatal("expected approved support read to return tenant customers")
	}
	var supAudit []auditLogItemDTO
	a.do(t, "GET", "/platform/tenants/"+tid+"/audit-logs", nil, adminTok).must(t, 200).into(t, &supAudit)

	var seenSupportReq, seenSupportAudit bool
	for _, e := range supAudit {
		if e.ActorType == "platform_support" && e.Action == "support.request" {
			seenSupportReq = true
		}
		if e.ActorType == "platform_support" && e.Action == "support.audit_logs.viewed" {
			seenSupportAudit = true
		}
	}
	if !seenSupportReq || !seenSupportAudit {
		t.Fatalf("expected platform_support audit rows, got %+v", supAudit)
	}

	// Read-only grant blocks writes.
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Unauthorized Mutation", "type": "business",
		"addresses": []map[string]any{{"line1": "1 Test Rd", "city": "Mumbai", "state_code": "27"}},
	}, supCall).code(t, 403, "SUPPORT_READ_ONLY")

	// Tenant owner revokes the grant: access closes immediately.
	a.do(t, "POST", "/support-access/"+grant.ID.String()+"/revoke", map[string]any{
		"reason": "Ticket resolved",
	}, w.tok).must(t, 200)
	a.do(t, "GET", "/customers", nil, supCall).code(t, 403, "SUPPORT_ACCESS_DENIED")
	a.do(t, "GET", "/platform/tenants/"+tid+"/audit-logs", nil, adminTok).code(t, 403, "SUPPORT_ACCESS_REQUIRED")

	// Expiry enforcement + write grant audit test.
	var writeGrant supportGrantDTO
	a.do(t, "POST", "/platform/support-access", map[string]any{
		"tenant_id": tid, "reason": "Fix customer address formatting", "scope": "write", "duration_hours": 1,
	}, adminTok).must(t, 201).into(t, &writeGrant)
	a.do(t, "POST", "/support-access/"+writeGrant.ID.String()+"/approve", nil, w.tok).must(t, 200)

	writeCall := call{token: adminTok.token, headers: map[string]string{"X-Support-Grant-ID": writeGrant.ID.String()}}
	// Support session cannot self-approve/revoke grants.
	a.do(t, "POST", "/support-access/"+writeGrant.ID.String()+"/revoke", nil, writeCall).code(t, 403, "FORBIDDEN")

	var createdBySupport idv
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Support Added Contact", "type": "business",
		"addresses": []map[string]any{{"line1": "2 Support St", "city": "Mumbai", "state_code": "27"}},
	}, writeCall).must(t, http.StatusCreated).into(t, &createdBySupport)

	// Verify customer.created under write grant recorded actor_type = 'platform_support'.
	var createdLogs []auditLogItemDTO
	a.do(t, "GET", "/audit-logs?entity_type=customer&entity_id="+createdBySupport.ID, nil, w.tok).must(t, 200).into(t, &createdLogs)
	if len(createdLogs) == 0 || createdLogs[0].ActorType != "platform_support" {
		t.Fatalf("expected actor_type=platform_support on support write audit row, got %+v", createdLogs)
	}

	// A write grant is not owner access: who works in the tenant stays with the tenant.
	a.do(t, "POST", "/team/invitations", map[string]any{"email": uniqueEmail("support-invite"), "role_ids": []string{}},
		writeCall).must(t, 403)

	// Modules that write audit rows directly also attribute them to support.
	type branchRow struct {
		ID               string `json:"id"`
		BusinessEntityID string `json:"business_entity_id"`
		Name             string `json:"name"`
		Code             string `json:"code"`
		Version          int    `json:"version"`
	}
	var branches []branchRow
	a.do(t, "GET", "/branches", nil, writeCall).must(t, 200).into(t, &branches)
	var b1 branchRow
	for _, br := range branches {
		if br.ID == w.b1 {
			b1 = br
		}
	}
	a.do(t, "PATCH", "/branches/"+w.b1, map[string]any{
		"business_entity_id": b1.BusinessEntityID, "name": b1.Name + " (fixed)", "code": b1.Code, "version": b1.Version,
	}, writeCall).must(t, 200)
	var branchLogs []auditLogItemDTO
	a.do(t, "GET", "/audit-logs?entity_type=branch&entity_id="+w.b1, nil, w.tok).must(t, 200).into(t, &branchLogs)
	if len(branchLogs) == 0 || branchLogs[0].Action != "branch.updated" || branchLogs[0].ActorType != "platform_support" {
		t.Fatalf("expected branch.updated by platform_support first, got %+v", branchLogs)
	}

	// Expire the write grant in DB and confirm immediate denial.
	if _, err := pool(t, env.ownerURL, 1).Exec(testCtx(t),
		`UPDATE support_access_grants SET expires_at = now() - interval '1 minute' WHERE id = $1`, writeGrant.ID); err != nil {
		t.Fatal(err)
	}
	a.do(t, "GET", "/customers", nil, writeCall).code(t, 403, "SUPPORT_ACCESS_DENIED")
	a.do(t, "GET", "/platform/tenants/"+tid+"/audit-logs", nil, adminTok).code(t, 403, "SUPPORT_ACCESS_REQUIRED")

	// Reject flow also blocks access.
	var rejGrant supportGrantDTO
	a.do(t, "POST", "/platform/support-access", map[string]any{
		"tenant_id": tid, "reason": "Check follow-up configuration", "scope": "read", "duration_hours": 1,
	}, adminTok).must(t, 201).into(t, &rejGrant)
	a.do(t, "POST", "/support-access/"+rejGrant.ID.String()+"/reject", map[string]any{
		"reason": "Not needed right now",
	}, w.tok).must(t, 200)
	a.do(t, "GET", "/customers", nil, call{
		token:   adminTok.token,
		headers: map[string]string{"X-Support-Grant-ID": rejGrant.ID.String()},
	}).code(t, 403, "SUPPORT_ACCESS_DENIED")
}
