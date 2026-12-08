-- Inventory (Phase 5A, doc 05 §4). Stock changes only through stock
-- movements, which are append-only; a balance row is the running sum of its
-- movements (tested invariant). Reservations arrive with orders (Phase 6);
-- `reserved` stays 0 until then and `available = on_hand - reserved`.

-- Negative stock policy (A2): tenant default, optional branch override.
ALTER TABLE tenant_settings
  ADD COLUMN negative_stock_policy text NOT NULL DEFAULT 'warn'
    CHECK (negative_stock_policy IN ('allow', 'warn', 'block'));
ALTER TABLE branches
  ADD COLUMN negative_stock_policy text
    CHECK (negative_stock_policy IN ('allow', 'warn', 'block'));

CREATE TABLE stock_balances (
  tenant_id     uuid          NOT NULL REFERENCES tenants (id),
  branch_id     uuid          NOT NULL,
  variant_id    uuid          NOT NULL,
  on_hand       numeric(18,4) NOT NULL DEFAULT 0,
  reserved      numeric(18,4) NOT NULL DEFAULT 0 CHECK (reserved >= 0),
  -- Low stock when available <= reorder_level (NULL = no alert).
  reorder_level numeric(18,4) CHECK (reorder_level >= 0),
  updated_at    timestamptz   NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, branch_id, variant_id),
  FOREIGN KEY (tenant_id, branch_id)  REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id) REFERENCES product_variants (tenant_id, id)
);
CREATE INDEX stock_balances_variant_ix ON stock_balances (tenant_id, variant_id);
CREATE TRIGGER stock_balances_updated_at BEFORE UPDATE ON stock_balances
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Stock documents: opening stock, adjustments, damage, production, transfers
-- between branches and stock requests. Drafts have no number; the number is
-- allocated (gap-free, per business entity and financial year) when the
-- document is posted, dispatched or submitted.
CREATE TABLE stock_documents (
  id              uuid        NOT NULL PRIMARY KEY,
  tenant_id       uuid        NOT NULL REFERENCES tenants (id),
  type            text        NOT NULL CHECK (type IN ('opening', 'adjustment', 'damage', 'production', 'transfer', 'request')),
  number          text,
  -- The numbering entity: the business entity of branch_id.
  business_entity_id uuid     NOT NULL,
  -- branch_id is the document's own branch (for a transfer, the source; for
  -- a request, the branch asking). to_branch_id: see the column comment.
  branch_id       uuid        NOT NULL,
  to_branch_id    uuid,
  document_date   date        NOT NULL,
  status          text        NOT NULL DEFAULT 'draft'
                  CHECK (status IN ('draft', 'posted', 'in_transit', 'received', 'submitted', 'fulfilled', 'rejected', 'cancelled')),
  reason          text        NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500),
  notes           text        NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  -- Why a request was rejected.
  decision_note   text        NOT NULL DEFAULT '' CHECK (char_length(decision_note) <= 500),
  -- A transfer created to fulfil a request points back at it.
  request_id      uuid,
  created_by      uuid        NOT NULL REFERENCES users (id),
  -- When the document left draft: posted, dispatched (transfer) or submitted (request).
  posted_by       uuid        REFERENCES users (id),
  posted_at       timestamptz,
  received_by     uuid        REFERENCES users (id),
  received_at     timestamptz,
  decided_by      uuid        REFERENCES users (id),
  decided_at      timestamptz,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  version         integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, number),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)    REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, to_branch_id) REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, request_id)   REFERENCES stock_documents (tenant_id, id),
  -- Transfers and requests involve two different branches; nothing else does.
  CHECK ((type IN ('transfer', 'request')) = (to_branch_id IS NOT NULL)),
  CHECK (to_branch_id IS NULL OR to_branch_id <> branch_id),
  CHECK (request_id IS NULL OR type = 'transfer'),
  CHECK (status = 'draft' OR number IS NOT NULL)
);
COMMENT ON COLUMN stock_documents.to_branch_id IS
  'transfer: destination branch. request: the branch asked to supply the stock (branch_id is the requesting branch).';
CREATE INDEX stock_documents_list_ix ON stock_documents (tenant_id, type, status, created_at DESC);
-- One open fulfilment per request.
CREATE UNIQUE INDEX stock_documents_request_uq ON stock_documents (tenant_id, request_id)
  WHERE request_id IS NOT NULL AND status <> 'cancelled';
CREATE TRIGGER stock_documents_updated_at BEFORE UPDATE ON stock_documents
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Only unposted drafts may be deleted; everything else is history.
CREATE FUNCTION stock_documents_guard_delete() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status <> 'draft' THEN
    RAISE EXCEPTION 'stock document % is %, only drafts can be deleted', OLD.id, OLD.status
      USING ERRCODE = 'restrict_violation';
  END IF;
  RETURN OLD;
END
$$;
CREATE TRIGGER stock_documents_guard_delete BEFORE DELETE ON stock_documents
  FOR EACH ROW EXECUTE FUNCTION stock_documents_guard_delete();

CREATE TABLE stock_document_lines (
  id          uuid          NOT NULL PRIMARY KEY,
  tenant_id   uuid          NOT NULL,
  document_id uuid          NOT NULL,
  position    smallint      NOT NULL CHECK (position BETWEEN 0 AND 499),
  variant_id  uuid          NOT NULL,
  qty         numeric(18,4) NOT NULL CHECK (qty > 0),
  -- in = adds stock at the document's branch, out = removes it. Transfers
  -- and requests are always 'out' from the source's point of view.
  direction   text          NOT NULL CHECK (direction IN ('in', 'out')),
  note        text          NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
  UNIQUE (tenant_id, document_id, position),
  FOREIGN KEY (tenant_id, document_id) REFERENCES stock_documents (tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, variant_id)  REFERENCES product_variants (tenant_id, id)
);

-- Append-only ledger. The app role may insert and read, never change or delete.
CREATE TABLE stock_movements (
  id            uuid          NOT NULL PRIMARY KEY,
  tenant_id     uuid          NOT NULL REFERENCES tenants (id),
  branch_id     uuid          NOT NULL,
  variant_id    uuid          NOT NULL,
  qty           numeric(18,4) NOT NULL CHECK (qty <> 0),
  movement_type text          NOT NULL CHECK (movement_type IN ('opening', 'sale', 'sale_return', 'dispatch', 'delivery',
                              'handover', 'adjustment', 'transfer_out', 'transfer_in', 'damage', 'production_in', 'production_out')),
  source_type   text          NOT NULL CHECK (source_type ~ '^[a-z_]{1,40}$'),
  source_id     uuid          NOT NULL,
  -- Balance after this movement, for the movement history.
  balance_after numeric(18,4) NOT NULL,
  occurred_at   timestamptz   NOT NULL DEFAULT now(),
  posted_by     uuid          REFERENCES users (id),
  FOREIGN KEY (tenant_id, branch_id)  REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id) REFERENCES product_variants (tenant_id, id)
);
CREATE INDEX stock_movements_history_ix ON stock_movements (tenant_id, branch_id, variant_id, occurred_at DESC);
CREATE INDEX stock_movements_source_ix ON stock_movements (tenant_id, source_type, source_id);
CREATE INDEX stock_movements_time_ix ON stock_movements (tenant_id, occurred_at DESC);

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['stock_balances', 'stock_documents', 'stock_document_lines', 'stock_movements']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON stock_balances, stock_documents TO nexus_app;
-- Unposted drafts of stock documents may be deleted (A19); their lines go with them.
GRANT DELETE ON stock_documents TO nexus_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON stock_document_lines TO nexus_app;
GRANT SELECT, INSERT ON stock_movements TO nexus_app;
