-- Group roles and extensions are cluster/database-wide and may be shared, so
-- they are intentionally left in place.
DROP TABLE IF EXISTS idempotency_keys;
DROP FUNCTION IF EXISTS audit_logs_ensure_partitions(integer);
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS outbox_events;
DROP FUNCTION IF EXISTS set_updated_at();
DROP FUNCTION IF EXISTS app_current_user();
DROP FUNCTION IF EXISTS app_current_tenant();
REVOKE SELECT ON schema_migrations FROM nexus_app, nexus_platform;
REVOKE USAGE ON SCHEMA public FROM nexus_app, nexus_platform;
