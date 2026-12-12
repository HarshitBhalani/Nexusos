-- Accounting periods, period locks, and financial year closing (Phase 8A, doc 05 §6).

ALTER TABLE financial_years
  ADD COLUMN closed_by   uuid REFERENCES users (id),
  ADD COLUMN closed_at   timestamptz,
  ADD COLUMN reopened_by uuid REFERENCES users (id),
  ADD COLUMN reopened_at timestamptz,
  ADD COLUMN version     integer NOT NULL DEFAULT 1;

CREATE TABLE accounting_periods (
  id            uuid        NOT NULL PRIMARY KEY,
  tenant_id     uuid        NOT NULL REFERENCES tenants (id),
  fy_id         uuid        NOT NULL,
  name          text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
  period_no     smallint    NOT NULL CHECK (period_no BETWEEN 1 AND 12),
  start_date    date        NOT NULL,
  end_date      date        NOT NULL CHECK (end_date >= start_date),
  status        text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'locked')),
  locked_by     uuid        REFERENCES users (id),
  locked_at     timestamptz,
  lock_reason   text        NOT NULL DEFAULT '' CHECK (char_length(lock_reason) <= 500),
  reopened_by   uuid        REFERENCES users (id),
  reopened_at   timestamptz,
  reopen_reason text        NOT NULL DEFAULT '' CHECK (char_length(reopen_reason) <= 500),
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  version       integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, fy_id, period_no),
  FOREIGN KEY (tenant_id, fy_id) REFERENCES financial_years (tenant_id, id),
  CONSTRAINT accounting_periods_no_overlap EXCLUDE USING gist (tenant_id WITH =, daterange(start_date, end_date, '[]') WITH &&)
);
CREATE INDEX accounting_periods_fy_ix ON accounting_periods (tenant_id, fy_id, period_no);
CREATE INDEX accounting_periods_locked_ix ON accounting_periods (tenant_id, start_date, end_date) WHERE status = 'locked';
CREATE TRIGGER accounting_periods_updated_at BEFORE UPDATE ON accounting_periods FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE fy_closings (
  id                  uuid          NOT NULL PRIMARY KEY,
  tenant_id           uuid          NOT NULL REFERENCES tenants (id),
  fy_id               uuid          NOT NULL,
  status              text          NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'completed', 'failed')),
  started_by          uuid          NOT NULL REFERENCES users (id),
  started_at          timestamptz   NOT NULL DEFAULT now(),
  completed_at        timestamptz,
  error               text          NOT NULL DEFAULT '',
  carry_forward_count integer       NOT NULL DEFAULT 0,
  total_receivables   numeric(18,4) NOT NULL DEFAULT 0,
  summary             jsonb         NOT NULL DEFAULT '{}',
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, fy_id) REFERENCES financial_years (tenant_id, id)
);
CREATE UNIQUE INDEX fy_closings_active_uq ON fy_closings (tenant_id, fy_id) WHERE status IN ('queued', 'running');
CREATE INDEX fy_closings_fy_ix ON fy_closings (tenant_id, fy_id, started_at DESC);

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['accounting_periods', 'fy_closings']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON accounting_periods, fy_closings TO nexus_app;
