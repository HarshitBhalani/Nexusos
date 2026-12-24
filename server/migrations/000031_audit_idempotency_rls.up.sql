-- audit_logs and idempotency_keys hold tenant data (before/after snapshots,
-- response bodies) and were the only tenant tables without row-level
-- security. Reads are now isolated in the database, not only by filters.

-- audit_logs: a tenant reads its own rows; a platform admin reads platform
-- rows (no tenant, or written by platform staff) and nothing else. Rows can be
-- appended from any scope (registration and login run before a tenant scope
-- exists) but never for another tenant than the one in scope.
ALTER TABLE audit_logs ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_logs FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON audit_logs FOR SELECT TO nexus_app
  USING (tenant_id = app_current_tenant());
CREATE POLICY platform_admin_read ON audit_logs FOR SELECT TO nexus_app
  USING (app_is_platform_admin()
         AND (tenant_id IS NULL OR actor_type IN ('platform_admin', 'platform_support')));
CREATE POLICY append ON audit_logs FOR INSERT TO nexus_app
  WITH CHECK (tenant_id IS NULL OR app_current_tenant() IS NULL OR tenant_id = app_current_tenant());
-- Background jobs (expiry, partitions) work across tenants.
CREATE POLICY platform_jobs ON audit_logs TO nexus_platform USING (true) WITH CHECK (true);

-- idempotency_keys: a key is only ever seen by the tenant and user that made it.
ALTER TABLE idempotency_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE idempotency_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY owner_isolation ON idempotency_keys TO nexus_app
  USING (tenant_id IS NOT DISTINCT FROM app_current_tenant() AND user_id IS NOT DISTINCT FROM app_current_user())
  WITH CHECK (tenant_id IS NOT DISTINCT FROM app_current_tenant() AND user_id IS NOT DISTINCT FROM app_current_user());
-- The cleanup job removes expired keys of every tenant.
CREATE POLICY platform_cleanup ON idempotency_keys TO nexus_platform USING (true);
