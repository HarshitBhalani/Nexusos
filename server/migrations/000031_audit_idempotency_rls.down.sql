DROP POLICY IF EXISTS platform_cleanup ON idempotency_keys;
DROP POLICY IF EXISTS owner_isolation ON idempotency_keys;
ALTER TABLE idempotency_keys NO FORCE ROW LEVEL SECURITY;
ALTER TABLE idempotency_keys DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS platform_jobs ON audit_logs;
DROP POLICY IF EXISTS append ON audit_logs;
DROP POLICY IF EXISTS platform_admin_read ON audit_logs;
DROP POLICY IF EXISTS tenant_isolation ON audit_logs;
ALTER TABLE audit_logs NO FORCE ROW LEVEL SECURITY;
ALTER TABLE audit_logs DISABLE ROW LEVEL SECURITY;
