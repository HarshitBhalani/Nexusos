-- Phase 11A: Composite indexes from hot-query & EXPLAIN review (doc 12 / doc 14).

-- Audit viewer default pagination, action filter, and platform audit feed.
CREATE INDEX audit_logs_tenant_occurred_idx
  ON audit_logs (tenant_id, occurred_at DESC, id);

CREATE INDEX audit_logs_tenant_action_idx
  ON audit_logs (tenant_id, action, occurred_at DESC);

CREATE INDEX audit_logs_platform_idx
  ON audit_logs (occurred_at DESC, id)
  WHERE tenant_id IS NULL OR actor_type IN ('platform_admin', 'platform_support');

-- Hot lookup on live support-grant verification (LoadSupportGrant / TenantAuditLogs).
CREATE INDEX support_access_active_idx
  ON support_access_grants (tenant_id, platform_user_id, expires_at DESC)
  WHERE status = 'approved' AND revoked_at IS NULL;

-- Tenant-wide order status board / open-order filter without branch filter.
CREATE INDEX orders_tenant_status_created_idx
  ON orders (tenant_id, status, created_at DESC);
