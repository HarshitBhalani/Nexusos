-- Self-onboarding (doc 08). The step list lives in code (internal/modules/onboarding);
-- a row appears when a step is first touched, so new steps need no backfill.

-- Optimistic locking for profile edits (PATCH /tenant).
ALTER TABLE tenants ADD COLUMN version integer NOT NULL DEFAULT 1;

CREATE TABLE onboarding_progress (
  tenant_id              uuid        PRIMARY KEY REFERENCES tenants (id),
  started_at             timestamptz NOT NULL DEFAULT now(),
  completed_at           timestamptz,
  completed_by           uuid        REFERENCES users (id),
  checklist_dismissed_at timestamptz,
  updated_at             timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER onboarding_progress_updated_at BEFORE UPDATE ON onboarding_progress
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE onboarding_steps (
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  step_key     text        NOT NULL CHECK (step_key ~ '^[a-z][a-z_]{1,39}$'),
  status       text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed', 'skipped')),
  -- Draft form values (autosave). Cleared when the step is completed.
  data         jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(data) = 'object'),
  completed_at timestamptz,
  updated_by   uuid        REFERENCES users (id),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, step_key)
);
CREATE TRIGGER onboarding_steps_updated_at BEFORE UPDATE ON onboarding_steps
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['onboarding_progress', 'onboarding_steps']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON onboarding_progress, onboarding_steps TO nexus_app;
