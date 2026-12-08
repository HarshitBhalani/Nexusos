-- Guided tours (Phase 4E): which tours a user has finished or dismissed in a
-- business, so each one is offered once. The web app owns tour content; the
-- server only records the outcome per user and tenant.

CREATE TABLE user_tours (
  tenant_id  uuid        NOT NULL REFERENCES tenants (id),
  user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  tour_key   text        NOT NULL CHECK (tour_key ~ '^[a-z][a-z0-9_]{0,39}$'),
  status     text        NOT NULL CHECK (status IN ('completed', 'dismissed')),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, user_id, tour_key)
);
CREATE TRIGGER user_tours_updated_at BEFORE UPDATE ON user_tours
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE user_tours ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_tours FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON user_tours USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

GRANT SELECT, INSERT, UPDATE ON user_tours TO nexus_app;
