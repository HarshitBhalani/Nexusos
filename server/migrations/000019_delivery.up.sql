-- Delivery runs, drivers, stops, proof/signature files, COD collection and
-- returns (Phase 6E, doc 05 §5).

-- Allow delivery proof & signature images in files, and delivery_run in number_series.
ALTER TABLE files DROP CONSTRAINT files_kind_check;
ALTER TABLE files ADD CONSTRAINT files_kind_check
  CHECK (kind IN ('product_image', 'import', 'export', 'delivery_proof', 'delivery_signature'));

ALTER TABLE number_series DROP CONSTRAINT number_series_doc_kind_check;
ALTER TABLE number_series ADD CONSTRAINT number_series_doc_kind_check
  CHECK (doc_kind IN ('tax_invoice', 'bill_of_supply', 'credit_note',
                      'payment_receipt', 'order', 'quotation', 'stock_document', 'dispatch', 'delivery_run'));

CREATE TABLE drivers (
  id             uuid        NOT NULL PRIMARY KEY,
  tenant_id      uuid        NOT NULL REFERENCES tenants (id),
  membership_id  uuid,
  name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
  phone          text        NOT NULL CHECK (phone ~ '^\+?[0-9]{7,15}$'),
  vehicle_number text        NOT NULL DEFAULT '' CHECK (char_length(vehicle_number) <= 30),
  active         boolean     NOT NULL DEFAULT true,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  version        integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, membership_id) REFERENCES memberships (tenant_id, id)
);
CREATE UNIQUE INDEX drivers_membership_uq ON drivers (tenant_id, membership_id) WHERE membership_id IS NOT NULL;
CREATE INDEX drivers_list_ix ON drivers (tenant_id, active, lower(name));
CREATE TRIGGER drivers_updated_at BEFORE UPDATE ON drivers FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE driver_branches (
  tenant_id uuid NOT NULL,
  driver_id uuid NOT NULL,
  branch_id uuid NOT NULL,
  PRIMARY KEY (tenant_id, driver_id, branch_id),
  FOREIGN KEY (tenant_id, driver_id) REFERENCES drivers (tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, branch_id) REFERENCES branches (tenant_id, id)
);

CREATE TABLE delivery_runs (
  id                 uuid        NOT NULL PRIMARY KEY,
  tenant_id          uuid        NOT NULL REFERENCES tenants (id),
  number             text        NOT NULL CHECK (char_length(number) <= 16),
  business_entity_id uuid        NOT NULL,
  branch_id          uuid        NOT NULL,
  driver_id          uuid        NOT NULL,
  run_date           date        NOT NULL,
  status             text        NOT NULL DEFAULT 'planned'
    CHECK (status IN ('planned', 'in_progress', 'completed', 'cancelled')),
  notes              text        NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  created_by         uuid        NOT NULL REFERENCES users (id),
  started_at         timestamptz,
  completed_at       timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now(),
  version            integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, number),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)          REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, driver_id)          REFERENCES drivers (tenant_id, id)
);
CREATE INDEX delivery_runs_list_ix ON delivery_runs (tenant_id, branch_id, run_date DESC, created_at DESC);
CREATE INDEX delivery_runs_driver_ix ON delivery_runs (tenant_id, driver_id, run_date DESC);
CREATE TRIGGER delivery_runs_updated_at BEFORE UPDATE ON delivery_runs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE delivery_stops (
  id                  uuid          NOT NULL PRIMARY KEY,
  tenant_id           uuid          NOT NULL,
  run_id              uuid          NOT NULL,
  dispatch_id         uuid          NOT NULL,
  sequence            integer       NOT NULL CHECK (sequence >= 1),
  status              text          NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'out', 'delivered', 'failed', 'returned')),
  proof_file_id       uuid,
  signature_file_id   uuid,
  cod_expected        numeric(18,4) NOT NULL DEFAULT 0 CHECK (cod_expected >= 0),
  cod_collected       numeric(18,4) NOT NULL DEFAULT 0 CHECK (cod_collected >= 0),
  cod_payment_mode_id uuid,
  cod_payment_id      uuid,
  notes               text          NOT NULL DEFAULT '' CHECK (char_length(notes) <= 500),
  failure_reason      text          NOT NULL DEFAULT '' CHECK (char_length(failure_reason) <= 500),
  out_at              timestamptz,
  delivered_at        timestamptz,
  updated_at          timestamptz   NOT NULL DEFAULT now(),
  version             integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, run_id)              REFERENCES delivery_runs (tenant_id, id),
  FOREIGN KEY (tenant_id, dispatch_id)         REFERENCES dispatches (tenant_id, id),
  FOREIGN KEY (tenant_id, proof_file_id)       REFERENCES files (tenant_id, id),
  FOREIGN KEY (tenant_id, signature_file_id)   REFERENCES files (tenant_id, id),
  FOREIGN KEY (tenant_id, cod_payment_mode_id) REFERENCES payment_modes (tenant_id, id),
  FOREIGN KEY (tenant_id, cod_payment_id)      REFERENCES payments (tenant_id, id),
  CHECK (status <> 'failed' OR failure_reason <> '')
);
ALTER TABLE delivery_stops ADD CONSTRAINT delivery_stops_seq_uq UNIQUE (run_id, sequence) DEFERRABLE INITIALLY DEFERRED;
-- A dispatch can belong to at most one non-failed stop at a time.
CREATE UNIQUE INDEX delivery_stops_active_dispatch_uq ON delivery_stops (tenant_id, dispatch_id)
  WHERE status IN ('pending', 'out', 'delivered');
CREATE INDEX delivery_stops_run_ix ON delivery_stops (tenant_id, run_id, sequence);
CREATE TRIGGER delivery_stops_updated_at BEFORE UPDATE ON delivery_stops FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE delivery_returns (
  id         uuid          NOT NULL PRIMARY KEY,
  tenant_id  uuid          NOT NULL,
  stop_id    uuid          NOT NULL,
  variant_id uuid          NOT NULL,
  qty        numeric(18,4) NOT NULL CHECK (qty > 0),
  reason     text          NOT NULL CHECK (reason IN ('returned', 'damaged')),
  created_at timestamptz   NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, stop_id)    REFERENCES delivery_stops (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id) REFERENCES product_variants (tenant_id, id)
);
CREATE INDEX delivery_returns_stop_ix ON delivery_returns (tenant_id, stop_id);

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['drivers', 'driver_branches', 'delivery_runs', 'delivery_stops', 'delivery_returns']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON drivers, delivery_runs, delivery_stops TO nexus_app;
GRANT SELECT, INSERT, DELETE ON driver_branches TO nexus_app;
GRANT SELECT, INSERT ON delivery_returns TO nexus_app;
