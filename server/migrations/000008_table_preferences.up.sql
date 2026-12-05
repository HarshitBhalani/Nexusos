-- Per-user table settings (doc 03 "Tables"): column order, visibility and
-- width, and saved views. Tenant-scoped because saved views hold filters
-- that name tenant records (a category, a group).

CREATE TABLE table_preferences (
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  user_id     uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  table_key   text        NOT NULL CHECK (table_key ~ '^[a-z][a-z0-9_]{0,29}(\.[a-z][a-z0-9_]{0,29}){0,2}$'),
  columns     jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(columns) = 'array'),
  saved_views jsonb       NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(saved_views) = 'array'),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, user_id, table_key)
);
CREATE TRIGGER table_preferences_updated_at BEFORE UPDATE ON table_preferences
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE table_preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE table_preferences FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON table_preferences USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

GRANT SELECT, INSERT, UPDATE, DELETE ON table_preferences TO nexus_app;
