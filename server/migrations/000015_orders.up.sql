-- Bulk orders (Phase 6A, doc 05 §5): order types, orders with price
-- snapshots (R4), status history, and soft stock reservations (A1, R1).
-- Retail sales stay invoices issued at checkout (5B); orders are the bulk
-- channel. Dispatch, handover, invoicing from orders (R9, R10), transfers
-- (R5) and quotations arrive in later Phase 6 steps.

-- ─────────────────────────────── Settings ───────────────────────────────

-- Reservations (A1, R1): enforcement is off by default and can be
-- overridden per branch; expiry = required-by + grace, or confirmation +
-- fallback when there is no required-by time.
ALTER TABLE tenant_settings
  ADD COLUMN reservation_enforcement    boolean NOT NULL DEFAULT false,
  ADD COLUMN reservation_grace_hours    integer NOT NULL DEFAULT 24 CHECK (reservation_grace_hours BETWEEN 0 AND 720),
  ADD COLUMN reservation_fallback_hours integer NOT NULL DEFAULT 72 CHECK (reservation_fallback_hours BETWEEN 1 AND 720);
ALTER TABLE branches
  ADD COLUMN reservation_enforcement boolean;

-- ─────────────────────────────── Order types ───────────────────────────────

-- Each type has two separate settings (R9): where stock is deducted (C2) and
-- the latest point its invoice may be issued. The legal default follows from
-- the deduction point: goods that move are invoiced at removal (dispatch),
-- goods collected at handover. A type may only invoice earlier (at order
-- confirmation), never later.
CREATE TABLE order_types (
  id                     uuid        NOT NULL PRIMARY KEY,
  tenant_id              uuid        NOT NULL REFERENCES tenants (id),
  key                    text        NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{1,29}$'),
  name                   text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
  is_system              boolean     NOT NULL DEFAULT false,
  stock_deduction_point  text        NOT NULL CHECK (stock_deduction_point IN ('dispatch', 'delivery', 'handover')),
  invoice_issuance_point text        NOT NULL CHECK (invoice_issuance_point IN ('order_confirm', 'dispatch', 'handover')),
  requires_delivery      boolean     NOT NULL,
  requires_customer      boolean     NOT NULL,
  active                 boolean     NOT NULL DEFAULT true,
  position               smallint    NOT NULL DEFAULT 0 CHECK (position BETWEEN 0 AND 999),
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now(),
  version                integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, key),
  CHECK (invoice_issuance_point = 'order_confirm' OR invoice_issuance_point =
         CASE WHEN stock_deduction_point = 'handover' THEN 'handover' ELSE 'dispatch' END),
  CHECK (requires_delivery = (stock_deduction_point <> 'handover'))
);
CREATE UNIQUE INDEX order_types_name_uq ON order_types (tenant_id, lower(name));
CREATE TRIGGER order_types_updated_at BEFORE UPDATE ON order_types
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- The types every business starts with (C2, R9). Registration calls this for
-- new tenants; existing tenants are seeded below.
CREATE FUNCTION seed_order_types(p_tenant uuid) RETURNS void LANGUAGE sql AS $$
  INSERT INTO order_types (id, tenant_id, key, name, is_system, stock_deduction_point, invoice_issuance_point,
                           requires_delivery, requires_customer, position) VALUES
    (gen_random_uuid(), p_tenant, 'dc',     'Delivery challan', true, 'delivery', 'dispatch', true,  true,  1),
    (gen_random_uuid(), p_tenant, 'cod',    'Cash on delivery', true, 'dispatch', 'dispatch', true,  true,  2),
    (gen_random_uuid(), p_tenant, 'pickup', 'Pickup',           true, 'handover', 'handover', false, true,  3),
    (gen_random_uuid(), p_tenant, 'walkin', 'Walk-in bulk',     true, 'handover', 'handover', false, false, 4)
  ON CONFLICT DO NOTHING
$$;
REVOKE ALL ON FUNCTION seed_order_types(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION seed_order_types(uuid) TO nexus_app;

-- Seeded before RLS is enabled on the table.
SELECT seed_order_types(id) FROM tenants;

-- ─────────────────────────────── Orders ───────────────────────────────

-- A draft has no number; the number is allocated (gap-free, per business
-- entity and financial year) at confirmation. Totals are what the order
-- would be invoiced at with its stored prices; the invoice copies the line
-- prices exactly and never re-resolves them (R4).
CREATE TABLE orders (
  id                    uuid          NOT NULL PRIMARY KEY,
  tenant_id             uuid          NOT NULL REFERENCES tenants (id),
  number                text          CHECK (char_length(number) <= 16),
  order_type_id         uuid          NOT NULL,
  branch_id             uuid          NOT NULL,
  business_entity_id    uuid          NOT NULL,
  customer_id           uuid,
  -- Bill-to snapshot; walk-in bulk orders carry an optional name and phone.
  customer_name         text          NOT NULL DEFAULT '' CHECK (char_length(customer_name) <= 200),
  customer_phone        text          CHECK (customer_phone ~ '^\+?[0-9]{7,15}$'),
  -- Delivery address snapshot taken from the customer's addresses.
  ship_to               jsonb,
  -- The business date the order was taken; also its pricing date (R4).
  order_date            date          NOT NULL,
  required_by_at        timestamptz,
  status                text          NOT NULL DEFAULT 'draft'
    CHECK (status IN ('draft', 'confirmed', 'in_progress', 'ready', 'completed', 'cancelled')),
  -- Derived from dispatches (R3, R10); not_supplied until goods leave.
  supply_status         text          NOT NULL DEFAULT 'not_supplied'
    CHECK (supply_status IN ('not_supplied', 'in_transit', 'partially_supplied', 'supplied', 'delivery_failed', 'uncertain')),
  supply_status_changed_at timestamptz,
  -- Derived from order_items.invoiced_qty (R10).
  invoice_status        text          NOT NULL DEFAULT 'none' CHECK (invoice_status IN ('none', 'partial', 'full')),
  stock_posted_at       timestamptz,
  -- Tax estimate at the stored prices (R6).
  doc_kind              text          NOT NULL CHECK (doc_kind IN ('tax_invoice', 'bill_of_supply')),
  place_of_supply_state text          NOT NULL CHECK (place_of_supply_state ~ '^[0-9]{2}$'),
  inter_state           boolean       NOT NULL,
  pricing_tax_mode      text          NOT NULL CHECK (pricing_tax_mode IN ('inclusive', 'exclusive')),
  tax_rule_version      text          NOT NULL,
  discount_total        numeric(18,4) NOT NULL DEFAULT 0 CHECK (discount_total >= 0),
  subtotal              numeric(18,4) NOT NULL,
  cgst_total            numeric(18,4) NOT NULL,
  sgst_total            numeric(18,4) NOT NULL,
  igst_total            numeric(18,4) NOT NULL,
  cess_total            numeric(18,4) NOT NULL,
  tax_total             numeric(18,4) NOT NULL,
  round_off             numeric(18,4) NOT NULL,
  grand_total           numeric(18,4) NOT NULL CHECK (grand_total >= 0),
  notes                 text          NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  created_by            uuid          NOT NULL REFERENCES users (id),
  created_at            timestamptz   NOT NULL DEFAULT now(),
  updated_at            timestamptz   NOT NULL DEFAULT now(),
  confirmed_by          uuid          REFERENCES users (id),
  confirmed_at          timestamptz,
  cancelled_by          uuid          REFERENCES users (id),
  cancelled_at          timestamptz,
  cancel_reason         text          NOT NULL DEFAULT '' CHECK (char_length(cancel_reason) <= 500),
  version               integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, order_type_id) REFERENCES order_types (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)     REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id)   REFERENCES customers (tenant_id, id),
  CHECK ((status = 'draft') = (number IS NULL)),
  CHECK ((status = 'draft') = (confirmed_at IS NULL)),
  CHECK ((status = 'cancelled') = (cancelled_at IS NOT NULL)),
  CHECK (status <> 'cancelled' OR cancel_reason <> '')
);
CREATE UNIQUE INDEX orders_number_uq ON orders (tenant_id, business_entity_id, number) WHERE number IS NOT NULL;
CREATE INDEX orders_board_ix ON orders (tenant_id, branch_id, status, required_by_at);
CREATE INDEX orders_customer_ix ON orders (tenant_id, customer_id, created_at DESC);
CREATE INDEX orders_created_ix ON orders (tenant_id, created_at DESC);
CREATE TRIGGER orders_updated_at BEFORE UPDATE ON orders FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Only unused drafts may be deleted (A19); everything else is cancelled.
CREATE FUNCTION orders_delete_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status <> 'draft' THEN
    RAISE EXCEPTION 'only draft orders can be deleted' USING ERRCODE = 'check_violation';
  END IF;
  RETURN OLD;
END
$$;
CREATE TRIGGER orders_delete_guard BEFORE DELETE ON orders FOR EACH ROW EXECUTE FUNCTION orders_delete_guard();

-- Lines carry the price snapshot (R4) and the tax estimate. dispatched_qty
-- and invoiced_qty never exceed the ordered quantity (R10).
CREATE TABLE order_items (
  id                  uuid          NOT NULL PRIMARY KEY,
  tenant_id           uuid          NOT NULL REFERENCES tenants (id),
  order_id            uuid          NOT NULL,
  position            smallint      NOT NULL CHECK (position >= 0),
  variant_id          uuid          NOT NULL,
  sku                 text          NOT NULL,
  name                text          NOT NULL,
  hsn_code            text,
  unit_id             uuid          NOT NULL,
  unit_code           text          NOT NULL,
  qty                 numeric(18,4) NOT NULL CHECK (qty > 0),
  unit_price          numeric(18,4) NOT NULL CHECK (unit_price >= 0),
  standard_price      numeric(18,4) NOT NULL CHECK (standard_price >= 0),
  price_source        text          NOT NULL,
  price_source_ref_id uuid,
  price_overridden    boolean       NOT NULL DEFAULT false,
  -- How the line discount was given; the amount is what it came to.
  discount_percent    numeric(9,4)  CHECK (discount_percent > 0 AND discount_percent <= 100),
  discount            numeric(18,4) NOT NULL DEFAULT 0 CHECK (discount >= 0),
  pricing_context     jsonb         NOT NULL,
  tax_class_id        uuid,
  tax_rate            numeric(9,4)  NOT NULL,
  cess_rate           numeric(9,4)  NOT NULL,
  taxable_value       numeric(18,4) NOT NULL,
  cgst                numeric(18,4) NOT NULL,
  sgst                numeric(18,4) NOT NULL,
  igst                numeric(18,4) NOT NULL,
  cess                numeric(18,4) NOT NULL,
  tax_total           numeric(18,4) NOT NULL,
  line_total          numeric(18,4) NOT NULL,
  dispatched_qty      numeric(18,4) NOT NULL DEFAULT 0,
  invoiced_qty        numeric(18,4) NOT NULL DEFAULT 0,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, order_id)   REFERENCES orders (tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, variant_id) REFERENCES product_variants (tenant_id, id),
  CHECK (dispatched_qty >= 0 AND dispatched_qty <= qty),
  CHECK (invoiced_qty >= 0 AND invoiced_qty <= qty)
);
-- Deferred so lines can be renumbered inside one transaction.
ALTER TABLE order_items ADD CONSTRAINT order_items_position_uq UNIQUE (order_id, position) DEFERRABLE INITIALLY DEFERRED;
CREATE INDEX order_items_order_ix ON order_items (tenant_id, order_id);

CREATE TABLE order_status_history (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  order_id    uuid        NOT NULL,
  from_status text,
  to_status   text        NOT NULL,
  actor_id    uuid        REFERENCES users (id),
  reason      text        NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500),
  at          timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, order_id) REFERENCES orders (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX order_status_history_ix ON order_status_history (tenant_id, order_id, at);

-- ─────────────────────────────── Reservations ───────────────────────────────

-- Soft reservations (A1, R1). stock_balances.reserved is the sum of active
-- reservations per branch and variant (tested invariant), changed in the same
-- transaction under the balance row lock.
CREATE TABLE stock_reservations (
  id              uuid          NOT NULL PRIMARY KEY,
  tenant_id       uuid          NOT NULL REFERENCES tenants (id),
  branch_id       uuid          NOT NULL,
  variant_id      uuid          NOT NULL,
  order_id        uuid          NOT NULL,
  order_item_id   uuid          NOT NULL,
  qty             numeric(18,4) NOT NULL CHECK (qty > 0),
  status          text          NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'released', 'consumed', 'expired')),
  expires_at      timestamptz   NOT NULL,
  created_at      timestamptz   NOT NULL DEFAULT now(),
  updated_at      timestamptz   NOT NULL DEFAULT now(),
  released_at     timestamptz,
  released_reason text          CHECK (released_reason IN ('expired', 'cancelled', 'line_removed', 'transferred')),
  FOREIGN KEY (tenant_id, branch_id)     REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id)    REFERENCES product_variants (tenant_id, id),
  FOREIGN KEY (tenant_id, order_id)      REFERENCES orders (tenant_id, id),
  CHECK ((status IN ('released', 'expired')) = (released_at IS NOT NULL AND released_reason IS NOT NULL)),
  CHECK ((status = 'expired') = (released_reason IS NOT DISTINCT FROM 'expired'))
);
-- One active reservation per order line and branch (R1).
CREATE UNIQUE INDEX stock_reservations_active_uq ON stock_reservations (tenant_id, order_item_id, branch_id)
  WHERE status = 'active';
CREATE INDEX stock_reservations_expiry_ix ON stock_reservations (expires_at) WHERE status = 'active';
CREATE INDEX stock_reservations_order_ix ON stock_reservations (tenant_id, order_id);
CREATE INDEX stock_reservations_balance_ix ON stock_reservations (tenant_id, branch_id, variant_id) WHERE status = 'active';
CREATE TRIGGER stock_reservations_updated_at BEFORE UPDATE ON stock_reservations
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Releases reservations past their expiry across tenants (R1). The worker
-- calls it as nexus_platform, which the two policies below let see and update
-- reservations and balances of every tenant (and nothing else). It releases
-- only the reservation, never the order. Rows are taken with SKIP LOCKED and
-- balances are changed in (tenant, branch, variant) order, the order stock
-- postings lock them in, so it can't deadlock with them; a retry finds
-- nothing left.
CREATE FUNCTION expire_stock_reservations(p_limit integer) RETURNS integer
  LANGUAGE plpgsql SET search_path = public
  AS $$
DECLARE
  r       record;
  done    integer := 0;
BEGIN
  IF p_limit < 1 OR p_limit > 10000 THEN
    RAISE EXCEPTION 'p_limit must be between 1 and 10000';
  END IF;
  FOR r IN
    SELECT id, tenant_id, branch_id, variant_id, order_id, order_item_id, qty, expires_at
    FROM stock_reservations
    WHERE status = 'active' AND expires_at <= now()
    ORDER BY tenant_id, branch_id, variant_id, id
    LIMIT p_limit
    FOR UPDATE SKIP LOCKED
  LOOP
    UPDATE stock_balances SET reserved = reserved - r.qty
      WHERE tenant_id = r.tenant_id AND branch_id = r.branch_id AND variant_id = r.variant_id;
    UPDATE stock_reservations SET status = 'expired', released_at = now(), released_reason = 'expired'
      WHERE id = r.id;
    INSERT INTO audit_logs (id, tenant_id, actor_type, action, entity_type, entity_id, before, after)
    VALUES (gen_random_uuid(), r.tenant_id, 'system', 'order.reservation_expired', 'order', r.order_id,
            jsonb_build_object('status', 'active'),
            jsonb_build_object('status', 'expired', 'order_item_id', r.order_item_id, 'variant_id', r.variant_id,
                               'branch_id', r.branch_id, 'qty', r.qty, 'expires_at', r.expires_at));
    done := done + 1;
  END LOOP;
  RETURN done;
END
$$;
REVOKE ALL ON FUNCTION expire_stock_reservations(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION expire_stock_reservations(integer) TO nexus_platform;

-- ─────────────────────────────── Isolation and grants ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['order_types', 'orders', 'order_items', 'order_status_history', 'stock_reservations']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

CREATE POLICY platform_reservation_expiry ON stock_reservations TO nexus_platform USING (true) WITH CHECK (true);
CREATE POLICY platform_reservation_expiry ON stock_balances TO nexus_platform USING (true) WITH CHECK (true);
GRANT SELECT, UPDATE ON stock_reservations, stock_balances TO nexus_platform;

GRANT SELECT, INSERT, UPDATE ON order_types, stock_reservations TO nexus_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON orders, order_items TO nexus_app;
GRANT SELECT, INSERT ON order_status_history TO nexus_app;
-- Deleting a draft order cascades to its history rows.
GRANT DELETE ON order_status_history TO nexus_app;
