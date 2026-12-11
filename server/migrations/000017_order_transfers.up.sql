-- Branch order transfers (Phase 6C, doc 05 §5, R3/R5): request, accept,
-- reject and cancel transfers between branches, keeping full history.

CREATE TABLE order_transfers (
  id             uuid        NOT NULL PRIMARY KEY,
  tenant_id      uuid        NOT NULL REFERENCES tenants (id),
  order_id       uuid        NOT NULL,
  from_branch_id uuid        NOT NULL,
  to_branch_id   uuid        NOT NULL,
  status         text        NOT NULL DEFAULT 'requested'
    CHECK (status IN ('requested', 'accepted', 'rejected', 'cancelled')),
  reason         text        NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500),
  decision_note  text        NOT NULL DEFAULT '' CHECK (char_length(decision_note) <= 500),
  requested_by   uuid        NOT NULL REFERENCES users (id),
  requested_at   timestamptz NOT NULL DEFAULT now(),
  decided_by     uuid        REFERENCES users (id),
  decided_at     timestamptz,
  updated_at     timestamptz NOT NULL DEFAULT now(),
  version        integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, order_id)       REFERENCES orders (tenant_id, id),
  FOREIGN KEY (tenant_id, from_branch_id) REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, to_branch_id)   REFERENCES branches (tenant_id, id),
  CHECK (from_branch_id <> to_branch_id),
  CHECK ((status = 'requested') = (decided_at IS NULL)),
  CHECK (status <> 'rejected' OR decision_note <> '')
);

-- At most one pending transfer request per order (R5).
CREATE UNIQUE INDEX order_transfers_pending_uq ON order_transfers (tenant_id, order_id) WHERE status = 'requested';
CREATE INDEX order_transfers_from_ix  ON order_transfers (tenant_id, from_branch_id, status, requested_at DESC);
CREATE INDEX order_transfers_to_ix    ON order_transfers (tenant_id, to_branch_id, status, requested_at DESC);
CREATE INDEX order_transfers_order_ix ON order_transfers (tenant_id, order_id, requested_at DESC);
CREATE TRIGGER order_transfers_updated_at BEFORE UPDATE ON order_transfers FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE order_transfers ENABLE ROW LEVEL SECURITY;
ALTER TABLE order_transfers FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON order_transfers USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

-- Transfer history is never deleted.
GRANT SELECT, INSERT, UPDATE ON order_transfers TO nexus_app;
