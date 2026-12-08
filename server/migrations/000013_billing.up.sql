-- Billing core (Phase 5B, doc 05 §6): payment modes, invoices with their tax
-- snapshot, payments and their allocation to invoices, and the append-only
-- customer receivables ledger (C1). Retail checkout creates a finalised
-- invoice (A3); drafts, discards, cancellations, credit notes and refunds
-- arrive with advanced billing (Phase 7).

-- How shelf prices relate to tax, and the invoice round-off step (A9).
ALTER TABLE tenant_settings
  ADD COLUMN pricing_tax_mode text NOT NULL DEFAULT 'inclusive'
    CHECK (pricing_tax_mode IN ('inclusive', 'exclusive')),
  -- NULL = no rounding of the invoice total.
  ADD COLUMN round_off_step numeric(4,2) DEFAULT 1.00
    CHECK (round_off_step IN (0.05, 0.50, 1.00));

-- ─────────────────────────────── Payment modes ───────────────────────────────

CREATE TABLE payment_modes (
  id         uuid        NOT NULL PRIMARY KEY,
  tenant_id  uuid        NOT NULL REFERENCES tenants (id),
  name       text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
  type       text        NOT NULL CHECK (type IN ('cash', 'upi', 'card', 'bank', 'cheque', 'other')),
  active     boolean     NOT NULL DEFAULT true,
  position   smallint    NOT NULL DEFAULT 0 CHECK (position BETWEEN 0 AND 999),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  version    integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX payment_modes_name_uq ON payment_modes (tenant_id, lower(name));
CREATE TRIGGER payment_modes_updated_at BEFORE UPDATE ON payment_modes
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- The modes every business starts with. Registration calls this for new
-- tenants; existing tenants are seeded below.
CREATE FUNCTION seed_payment_modes(p_tenant uuid) RETURNS void LANGUAGE sql AS $$
  INSERT INTO payment_modes (id, tenant_id, name, type, position) VALUES
    (gen_random_uuid(), p_tenant, 'Cash', 'cash', 1),
    (gen_random_uuid(), p_tenant, 'UPI', 'upi', 2),
    (gen_random_uuid(), p_tenant, 'Card', 'card', 3),
    (gen_random_uuid(), p_tenant, 'Bank transfer', 'bank', 4),
    (gen_random_uuid(), p_tenant, 'Cheque', 'cheque', 5)
  ON CONFLICT DO NOTHING
$$;
REVOKE ALL ON FUNCTION seed_payment_modes(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION seed_payment_modes(uuid) TO nexus_app;

-- Seeded before RLS is enabled on the table.
SELECT seed_payment_modes(id) FROM tenants;

-- ─────────────────────────────── Invoices ───────────────────────────────

-- Amounts are snapshots taken when the invoice is finalised and never
-- re-computed (R4, R7). Overdue is computed from due_date and the amount due.
CREATE TABLE invoices (
  id                    uuid          NOT NULL PRIMARY KEY,
  tenant_id             uuid          NOT NULL REFERENCES tenants (id),
  doc_kind              text          NOT NULL CHECK (doc_kind IN ('tax_invoice', 'bill_of_supply')),
  channel               text          NOT NULL CHECK (channel IN ('retail', 'bulk')),
  -- NULL while a draft; set at finalisation under the series lock (R2).
  number                text          CHECK (char_length(number) <= 16),
  business_entity_id    uuid          NOT NULL,
  branch_id             uuid          NOT NULL,
  customer_id           uuid,
  -- Bill-to snapshot; a walk-in sale has only an optional name and phone.
  customer_name         text          NOT NULL DEFAULT '' CHECK (char_length(customer_name) <= 200),
  customer_phone        text          CHECK (customer_phone ~ '^\+?[0-9]{7,15}$'),
  customer_gstin        text,
  invoice_date          date          NOT NULL,
  due_date              date,
  -- Tax snapshot (R6, R7).
  supplier_gstin        text,
  supplier_state        text          NOT NULL CHECK (supplier_state ~ '^[0-9]{2}$'),
  supplier_regime       text          NOT NULL,
  place_of_supply_state text          NOT NULL CHECK (place_of_supply_state ~ '^[0-9]{2}$'),
  inter_state           boolean       NOT NULL,
  tax_rule_version      text          NOT NULL,
  tax_rule_rows         text[]        NOT NULL,
  tax_validation_status text          NOT NULL,
  tax_context           jsonb         NOT NULL,
  declaration           text          NOT NULL DEFAULT '',
  pricing_tax_mode      text          NOT NULL CHECK (pricing_tax_mode IN ('inclusive', 'exclusive')),
  -- Totals. subtotal = Σ taxable value; grand_total = subtotal + tax_total + round_off.
  subtotal              numeric(18,4) NOT NULL,
  cgst_total            numeric(18,4) NOT NULL DEFAULT 0,
  sgst_total            numeric(18,4) NOT NULL DEFAULT 0,
  igst_total            numeric(18,4) NOT NULL DEFAULT 0,
  cess_total            numeric(18,4) NOT NULL DEFAULT 0,
  tax_total             numeric(18,4) NOT NULL,
  round_off             numeric(18,4) NOT NULL DEFAULT 0,
  grand_total           numeric(18,4) NOT NULL CHECK (grand_total >= 0),
  amount_paid           numeric(18,4) NOT NULL DEFAULT 0,
  payment_status        text          NOT NULL DEFAULT 'unpaid' CHECK (payment_status IN ('unpaid', 'partial', 'paid')),
  status                text          NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'discarded', 'finalised', 'cancelled')),
  notes                 text          NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  created_by            uuid          NOT NULL REFERENCES users (id),
  finalised_by          uuid          REFERENCES users (id),
  finalised_at          timestamptz,
  created_at            timestamptz   NOT NULL DEFAULT now(),
  updated_at            timestamptz   NOT NULL DEFAULT now(),
  version               integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, number),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)          REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id)        REFERENCES customers (tenant_id, id),
  CHECK (status IN ('draft', 'discarded') OR number IS NOT NULL),
  CHECK ((status = 'finalised') <= (finalised_at IS NOT NULL)),
  CHECK (amount_paid >= 0 AND amount_paid <= grand_total),
  CHECK (payment_status = CASE WHEN amount_paid = 0 AND grand_total > 0 THEN 'unpaid'
                               WHEN amount_paid < grand_total THEN 'partial' ELSE 'paid' END),
  CHECK (grand_total = subtotal + tax_total + round_off),
  CHECK (tax_total = cgst_total + sgst_total + igst_total + cess_total)
);
CREATE INDEX invoices_list_ix ON invoices (tenant_id, invoice_date DESC, created_at DESC);
CREATE INDEX invoices_branch_ix ON invoices (tenant_id, branch_id, invoice_date DESC);
CREATE INDEX invoices_customer_ix ON invoices (tenant_id, customer_id, invoice_date DESC) WHERE customer_id IS NOT NULL;
CREATE INDEX invoices_due_ix ON invoices (tenant_id, payment_status, due_date) WHERE status = 'finalised';
CREATE TRIGGER invoices_updated_at BEFORE UPDATE ON invoices FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE invoice_items (
  id                  uuid          NOT NULL PRIMARY KEY,
  tenant_id           uuid          NOT NULL,
  invoice_id          uuid          NOT NULL,
  position            smallint      NOT NULL CHECK (position BETWEEN 0 AND 499),
  variant_id          uuid          NOT NULL,
  -- Item snapshot.
  sku                 text          NOT NULL,
  name                text          NOT NULL,
  hsn_code            text,
  unit_id             uuid          NOT NULL,
  unit_code           text          NOT NULL,
  qty                 numeric(18,4) NOT NULL CHECK (qty > 0),
  -- Price snapshot (R4): the price charged per unit, as shown on the shelf
  -- (tax-inclusive or not, per the invoice's pricing_tax_mode).
  unit_price          numeric(18,4) NOT NULL CHECK (unit_price >= 0),
  standard_price      numeric(18,4) NOT NULL,
  price_source        text          NOT NULL,
  price_source_ref_id uuid,
  -- Tax snapshot.
  tax_class_id        uuid,
  tax_rate            numeric(7,4)  NOT NULL,
  cess_rate           numeric(7,4)  NOT NULL DEFAULT 0,
  taxable_value       numeric(18,4) NOT NULL,
  cgst                numeric(18,4) NOT NULL DEFAULT 0,
  sgst                numeric(18,4) NOT NULL DEFAULT 0,
  igst                numeric(18,4) NOT NULL DEFAULT 0,
  cess                numeric(18,4) NOT NULL DEFAULT 0,
  tax_total           numeric(18,4) NOT NULL,
  line_total          numeric(18,4) NOT NULL,
  UNIQUE (tenant_id, invoice_id, position),
  FOREIGN KEY (tenant_id, invoice_id) REFERENCES invoices (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id) REFERENCES product_variants (tenant_id, id),
  CHECK (tax_total = cgst + sgst + igst + cess),
  CHECK (line_total = taxable_value + tax_total)
);
CREATE INDEX invoice_items_variant_ix ON invoice_items (tenant_id, variant_id);

-- ─────────────────────────────── Payments ───────────────────────────────

-- source 'pos_sale': a tender taken at checkout (no receipt number; the
-- invoice is the receipt). source 'receipt': money received from a customer
-- against their account, numbered from the payment_receipt series.
CREATE TABLE payments (
  id                 uuid          NOT NULL PRIMARY KEY,
  tenant_id          uuid          NOT NULL REFERENCES tenants (id),
  source             text          NOT NULL CHECK (source IN ('pos_sale', 'receipt')),
  number             text,
  business_entity_id uuid          NOT NULL,
  branch_id          uuid          NOT NULL,
  customer_id        uuid,
  payment_mode_id    uuid          NOT NULL,
  amount             numeric(18,4) NOT NULL CHECK (amount > 0),
  -- Cash handed over at the counter, when more than the amount (change = tendered - amount).
  tendered           numeric(18,4) CHECK (tendered >= amount),
  received_on        date          NOT NULL,
  reference          text          NOT NULL DEFAULT '' CHECK (char_length(reference) <= 100),
  notes              text          NOT NULL DEFAULT '' CHECK (char_length(notes) <= 500),
  unallocated_amount numeric(18,4) NOT NULL CHECK (unallocated_amount >= 0 AND unallocated_amount <= amount),
  status             text          NOT NULL DEFAULT 'recorded' CHECK (status IN ('recorded', 'cancelled')),
  created_by         uuid          NOT NULL REFERENCES users (id),
  created_at         timestamptz   NOT NULL DEFAULT now(),
  updated_at         timestamptz   NOT NULL DEFAULT now(),
  version            integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, number),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)          REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id)        REFERENCES customers (tenant_id, id),
  FOREIGN KEY (tenant_id, payment_mode_id)    REFERENCES payment_modes (tenant_id, id),
  CHECK ((source = 'receipt') = (number IS NOT NULL)),
  CHECK (source = 'pos_sale' OR customer_id IS NOT NULL),
  CHECK (source = 'receipt' OR unallocated_amount = 0)
);
CREATE INDEX payments_list_ix ON payments (tenant_id, received_on DESC, created_at DESC);
CREATE INDEX payments_customer_ix ON payments (tenant_id, customer_id, received_on DESC) WHERE customer_id IS NOT NULL;
CREATE TRIGGER payments_updated_at BEFORE UPDATE ON payments FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE payment_allocations (
  id         uuid          NOT NULL PRIMARY KEY,
  tenant_id  uuid          NOT NULL,
  payment_id uuid          NOT NULL,
  invoice_id uuid          NOT NULL,
  amount     numeric(18,4) NOT NULL CHECK (amount > 0),
  created_by uuid          NOT NULL REFERENCES users (id),
  created_at timestamptz   NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, payment_id, invoice_id),
  FOREIGN KEY (tenant_id, payment_id) REFERENCES payments (tenant_id, id),
  FOREIGN KEY (tenant_id, invoice_id) REFERENCES invoices (tenant_id, id)
);
CREATE INDEX payment_allocations_invoice_ix ON payment_allocations (tenant_id, invoice_id);

-- ─────────────────────────────── Receivables ───────────────────────────────

-- Append-only AR sub-ledger (C1). A customer's outstanding is their
-- opening_balance plus Σ(debit − credit); customer_balances caches that sum
-- and is updated in the same transaction as each entry (tested invariant).
-- A group's balance is the sum over its members (A6), never its own entries.
CREATE TABLE ledger_entries (
  id          uuid          NOT NULL PRIMARY KEY,
  tenant_id   uuid          NOT NULL REFERENCES tenants (id),
  customer_id uuid          NOT NULL,
  branch_id   uuid          NOT NULL,
  entry_date  date          NOT NULL,
  doc_type    text          NOT NULL CHECK (doc_type IN ('invoice', 'payment')),
  doc_id      uuid          NOT NULL,
  doc_number  text          NOT NULL DEFAULT '',
  debit       numeric(18,4) NOT NULL DEFAULT 0 CHECK (debit >= 0),
  credit      numeric(18,4) NOT NULL DEFAULT 0 CHECK (credit >= 0),
  created_by  uuid          REFERENCES users (id),
  created_at  timestamptz   NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, customer_id) REFERENCES customers (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)   REFERENCES branches (tenant_id, id),
  CHECK ((debit > 0) <> (credit > 0))
);
CREATE INDEX ledger_entries_customer_ix ON ledger_entries (tenant_id, customer_id, entry_date, created_at, id);
CREATE INDEX ledger_entries_doc_ix ON ledger_entries (tenant_id, doc_type, doc_id);

CREATE TABLE customer_balances (
  tenant_id   uuid          NOT NULL REFERENCES tenants (id),
  customer_id uuid          NOT NULL,
  -- Σ(debit − credit) of the customer's ledger entries (opening balance excluded).
  balance     numeric(18,4) NOT NULL DEFAULT 0,
  updated_at  timestamptz   NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, customer_id),
  FOREIGN KEY (tenant_id, customer_id) REFERENCES customers (tenant_id, id)
);
CREATE TRIGGER customer_balances_updated_at BEFORE UPDATE ON customer_balances
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Security ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['payment_modes', 'invoices', 'invoice_items', 'payments', 'payment_allocations',
                           'ledger_entries', 'customer_balances']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

-- Financial documents are never deleted (A19): no DELETE grants. Invoice
-- lines and allocations are immutable once written; the ledger is append-only.
GRANT SELECT, INSERT, UPDATE ON payment_modes, invoices, payments, customer_balances TO nexus_app;
GRANT SELECT, INSERT ON invoice_items, payment_allocations, ledger_entries TO nexus_app;
