-- Dispatches, handover and order-to-invoice traceability (Phase 6D, doc 05 §5–6,
-- C2, R9, R10): partial dispatch, consolidated dispatch invoicing, early
-- invoicing, supply status, and stock posting at the type's deduction point.

CREATE TABLE dispatches (
  id                    uuid        NOT NULL PRIMARY KEY,
  tenant_id             uuid        NOT NULL REFERENCES tenants (id),
  number                text        NOT NULL CHECK (char_length(number) <= 16),
  branch_id             uuid        NOT NULL,
  business_entity_id    uuid        NOT NULL,
  customer_id           uuid        NOT NULL,
  place_of_supply_state text        NOT NULL CHECK (place_of_supply_state ~ '^[0-9]{2}$'),
  supply_status         text        NOT NULL DEFAULT 'in_transit'
    CHECK (supply_status IN ('in_transit', 'supplied', 'delivery_failed', 'uncertain')),
  stock_posted_at       timestamptz,
  invoice_id            uuid,
  notes                 text        NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  dispatched_by         uuid        NOT NULL REFERENCES users (id),
  dispatched_at         timestamptz NOT NULL DEFAULT now(),
  delivered_by          uuid        REFERENCES users (id),
  delivered_at          timestamptz,
  created_at            timestamptz NOT NULL DEFAULT now(),
  updated_at            timestamptz NOT NULL DEFAULT now(),
  version               integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, number),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)          REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id)        REFERENCES customers (tenant_id, id),
  FOREIGN KEY (tenant_id, invoice_id)         REFERENCES invoices (tenant_id, id)
);
CREATE INDEX dispatches_branch_ix ON dispatches (tenant_id, branch_id, dispatched_at DESC);
CREATE INDEX dispatches_customer_ix ON dispatches (tenant_id, customer_id, dispatched_at DESC);
CREATE TRIGGER dispatches_updated_at BEFORE UPDATE ON dispatches FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE dispatch_lines (
  id            uuid          NOT NULL PRIMARY KEY,
  tenant_id     uuid          NOT NULL,
  dispatch_id   uuid          NOT NULL,
  order_id      uuid          NOT NULL,
  order_item_id uuid          NOT NULL,
  variant_id    uuid          NOT NULL,
  qty           numeric(18,4) NOT NULL CHECK (qty > 0),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, dispatch_id, order_item_id),
  FOREIGN KEY (tenant_id, dispatch_id)   REFERENCES dispatches (tenant_id, id),
  FOREIGN KEY (tenant_id, order_id)      REFERENCES orders (tenant_id, id),
  FOREIGN KEY (tenant_id, order_item_id) REFERENCES order_items (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id)    REFERENCES product_variants (tenant_id, id)
);
CREATE INDEX dispatch_lines_order_ix ON dispatch_lines (tenant_id, order_id);
CREATE INDEX dispatch_lines_item_ix ON dispatch_lines (tenant_id, order_item_id);

-- Invoice traceability back to bulk orders and dispatches (R10).
ALTER TABLE invoices
  ADD COLUMN is_early     boolean NOT NULL DEFAULT false,
  ADD COLUMN early_reason text    NOT NULL DEFAULT '' CHECK (char_length(early_reason) <= 500),
  ADD CONSTRAINT invoices_early_reason_ck CHECK (NOT is_early OR early_reason <> '');

ALTER TABLE invoice_items
  ADD COLUMN order_id         uuid,
  ADD COLUMN order_item_id    uuid,
  ADD COLUMN dispatch_line_id uuid,
  ADD FOREIGN KEY (tenant_id, order_id)         REFERENCES orders (tenant_id, id),
  ADD FOREIGN KEY (tenant_id, order_item_id)    REFERENCES order_items (tenant_id, id),
  ADD FOREIGN KEY (tenant_id, dispatch_line_id) REFERENCES dispatch_lines (tenant_id, id);
CREATE INDEX invoice_items_order_ix ON invoice_items (tenant_id, order_item_id) WHERE order_item_id IS NOT NULL;

CREATE TABLE invoice_orders (
  tenant_id  uuid    NOT NULL,
  invoice_id uuid    NOT NULL,
  order_id   uuid    NOT NULL,
  active     boolean NOT NULL DEFAULT true,
  PRIMARY KEY (tenant_id, invoice_id, order_id),
  FOREIGN KEY (tenant_id, invoice_id) REFERENCES invoices (tenant_id, id),
  FOREIGN KEY (tenant_id, order_id)   REFERENCES orders (tenant_id, id)
);
CREATE INDEX invoice_orders_order_ix ON invoice_orders (tenant_id, order_id) WHERE active;

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['dispatches', 'dispatch_lines', 'invoice_orders']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON dispatches, invoice_orders TO nexus_app;
GRANT SELECT, INSERT ON dispatch_lines TO nexus_app;
