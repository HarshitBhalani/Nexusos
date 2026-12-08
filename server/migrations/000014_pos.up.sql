-- Point of sale (Phase 5C): cash sessions, line discounts and price
-- overrides, returns through credit notes and refunds, and the counter board.
-- A retail sale is never cancelled (R3); it is corrected with a credit note.

-- ─────────────────────────────── Sessions ───────────────────────────────

-- A cashier's shift at a branch: opened with a cash float, closed with the
-- counted cash. Expected cash = float + cash taken − cash refunded.
CREATE TABLE pos_sessions (
  id              uuid          NOT NULL PRIMARY KEY,
  tenant_id       uuid          NOT NULL REFERENCES tenants (id),
  branch_id       uuid          NOT NULL,
  opened_by       uuid          NOT NULL REFERENCES users (id),
  opened_at       timestamptz   NOT NULL DEFAULT now(),
  opening_float   numeric(18,4) NOT NULL CHECK (opening_float >= 0),
  status          text          NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
  closed_by       uuid          REFERENCES users (id),
  closed_at       timestamptz,
  expected_cash   numeric(18,4),
  counted_cash    numeric(18,4) CHECK (counted_cash >= 0),
  cash_difference numeric(18,4),
  closing_note    text          NOT NULL DEFAULT '' CHECK (char_length(closing_note) <= 500),
  version         integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id) REFERENCES branches (tenant_id, id),
  CHECK ((status = 'closed') = (closed_at IS NOT NULL)),
  CHECK (status = 'open' OR (counted_cash IS NOT NULL AND expected_cash IS NOT NULL
                             AND cash_difference = counted_cash - expected_cash))
);
-- One open session per cashier per branch.
CREATE UNIQUE INDEX pos_sessions_open_uq ON pos_sessions (tenant_id, branch_id, opened_by) WHERE status = 'open';
CREATE INDEX pos_sessions_list_ix ON pos_sessions (tenant_id, branch_id, opened_at DESC);

-- ─────────────────────────────── Invoices ───────────────────────────────

ALTER TABLE invoices
  ADD COLUMN pos_session_id     uuid,
  ADD COLUMN discount_total     numeric(18,4) NOT NULL DEFAULT 0 CHECK (discount_total >= 0),
  -- Credit notes applied against what was still due on the invoice.
  ADD COLUMN amount_credited    numeric(18,4) NOT NULL DEFAULT 0,
  -- Counter board: NULL = not on the board.
  ADD COLUMN counter_status     text CHECK (counter_status IN ('preparing', 'ready', 'handed_over')),
  ADD COLUMN counter_updated_at timestamptz,
  ADD FOREIGN KEY (tenant_id, pos_session_id) REFERENCES pos_sessions (tenant_id, id);

-- Re-state the settlement checks to count credit notes as well as payments.
DO $$
DECLARE c record;
BEGIN
  FOR c IN SELECT conname FROM pg_constraint
           WHERE conrelid = 'invoices'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%amount_paid%'
  LOOP
    EXECUTE format('ALTER TABLE invoices DROP CONSTRAINT %I', c.conname);
  END LOOP;
END
$$;
ALTER TABLE invoices
  ADD CONSTRAINT invoices_settlement_ck
    CHECK (amount_paid >= 0 AND amount_credited >= 0 AND amount_paid + amount_credited <= grand_total),
  ADD CONSTRAINT invoices_payment_status_ck
    CHECK (payment_status = CASE WHEN amount_paid + amount_credited = 0 AND grand_total > 0 THEN 'unpaid'
                                 WHEN amount_paid + amount_credited < grand_total THEN 'partial' ELSE 'paid' END);
CREATE INDEX invoices_session_ix ON invoices (tenant_id, pos_session_id) WHERE pos_session_id IS NOT NULL;
CREATE INDEX invoices_counter_ix ON invoices (tenant_id, branch_id, counter_status)
  WHERE counter_status IN ('preparing', 'ready');

ALTER TABLE invoice_items
  -- Discount on the line, taken off its gross before tax is worked out.
  ADD COLUMN discount         numeric(18,4) NOT NULL DEFAULT 0 CHECK (discount >= 0),
  ADD COLUMN price_overridden boolean       NOT NULL DEFAULT false,
  ADD COLUMN returned_qty     numeric(18,4) NOT NULL DEFAULT 0;
ALTER TABLE invoice_items ADD CONSTRAINT invoice_items_returned_ck CHECK (returned_qty >= 0 AND returned_qty <= qty);
-- Lines are immutable except for how much of them has come back.
GRANT UPDATE (returned_qty) ON invoice_items TO nexus_app;

ALTER TABLE payments
  ADD COLUMN pos_session_id uuid,
  ADD FOREIGN KEY (tenant_id, pos_session_id) REFERENCES pos_sessions (tenant_id, id);
CREATE INDEX payments_session_ix ON payments (tenant_id, pos_session_id) WHERE pos_session_id IS NOT NULL;

-- ─────────────────────────────── Credit notes ───────────────────────────────

-- Issued at once (numbered from the credit_note series). Its total is applied
-- to what is still due on the invoice, then refunded, then (for a customer)
-- kept on account: grand_total = applied_to_invoice + refunded + kept_on_account.
CREATE TABLE credit_notes (
  id                 uuid          NOT NULL PRIMARY KEY,
  tenant_id          uuid          NOT NULL REFERENCES tenants (id),
  number             text          NOT NULL CHECK (char_length(number) <= 16),
  business_entity_id uuid          NOT NULL,
  branch_id          uuid          NOT NULL,
  invoice_id         uuid          NOT NULL,
  customer_id        uuid,
  pos_session_id     uuid,
  credit_date        date          NOT NULL,
  reason             text          NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
  subtotal           numeric(18,4) NOT NULL,
  cgst_total         numeric(18,4) NOT NULL DEFAULT 0,
  sgst_total         numeric(18,4) NOT NULL DEFAULT 0,
  igst_total         numeric(18,4) NOT NULL DEFAULT 0,
  cess_total         numeric(18,4) NOT NULL DEFAULT 0,
  tax_total          numeric(18,4) NOT NULL,
  round_off          numeric(18,4) NOT NULL DEFAULT 0,
  grand_total        numeric(18,4) NOT NULL CHECK (grand_total >= 0),
  applied_to_invoice numeric(18,4) NOT NULL CHECK (applied_to_invoice >= 0),
  refunded           numeric(18,4) NOT NULL CHECK (refunded >= 0),
  kept_on_account    numeric(18,4) NOT NULL CHECK (kept_on_account >= 0),
  status             text          NOT NULL DEFAULT 'issued' CHECK (status IN ('issued')),
  created_by         uuid          NOT NULL REFERENCES users (id),
  created_at         timestamptz   NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, number),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)          REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, invoice_id)         REFERENCES invoices (tenant_id, id),
  FOREIGN KEY (tenant_id, customer_id)        REFERENCES customers (tenant_id, id),
  FOREIGN KEY (tenant_id, pos_session_id)     REFERENCES pos_sessions (tenant_id, id),
  CHECK (grand_total = subtotal + tax_total + round_off),
  CHECK (tax_total = cgst_total + sgst_total + igst_total + cess_total),
  CHECK (grand_total = applied_to_invoice + refunded + kept_on_account),
  CHECK (customer_id IS NOT NULL OR kept_on_account = 0)
);
CREATE INDEX credit_notes_list_ix ON credit_notes (tenant_id, credit_date DESC, created_at DESC);
CREATE INDEX credit_notes_invoice_ix ON credit_notes (tenant_id, invoice_id);

ALTER TABLE invoice_items ADD CONSTRAINT invoice_items_tenant_id_uq UNIQUE (tenant_id, id);

CREATE TABLE credit_note_items (
  id              uuid          NOT NULL PRIMARY KEY,
  tenant_id       uuid          NOT NULL,
  credit_note_id  uuid          NOT NULL,
  invoice_item_id uuid          NOT NULL,
  position        smallint      NOT NULL CHECK (position BETWEEN 0 AND 499),
  variant_id      uuid          NOT NULL,
  qty             numeric(18,4) NOT NULL CHECK (qty > 0),
  -- Whether the goods went back on the shelf (a sale_return movement) or were written off.
  restock         boolean       NOT NULL,
  taxable_value   numeric(18,4) NOT NULL,
  cgst            numeric(18,4) NOT NULL DEFAULT 0,
  sgst            numeric(18,4) NOT NULL DEFAULT 0,
  igst            numeric(18,4) NOT NULL DEFAULT 0,
  cess            numeric(18,4) NOT NULL DEFAULT 0,
  tax_total       numeric(18,4) NOT NULL,
  line_total      numeric(18,4) NOT NULL,
  UNIQUE (tenant_id, credit_note_id, position),
  FOREIGN KEY (tenant_id, credit_note_id)  REFERENCES credit_notes (tenant_id, id),
  FOREIGN KEY (tenant_id, invoice_item_id) REFERENCES invoice_items (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id)      REFERENCES product_variants (tenant_id, id),
  CHECK (tax_total = cgst + sgst + igst + cess),
  CHECK (line_total = taxable_value + tax_total)
);
CREATE INDEX credit_note_items_item_ix ON credit_note_items (tenant_id, invoice_item_id);

-- Money paid back to the customer for a credit note.
CREATE TABLE refunds (
  id              uuid          NOT NULL PRIMARY KEY,
  tenant_id       uuid          NOT NULL REFERENCES tenants (id),
  credit_note_id  uuid          NOT NULL,
  branch_id       uuid          NOT NULL,
  pos_session_id  uuid,
  payment_mode_id uuid          NOT NULL,
  amount          numeric(18,4) NOT NULL CHECK (amount > 0),
  reference       text          NOT NULL DEFAULT '' CHECK (char_length(reference) <= 100),
  created_by      uuid          NOT NULL REFERENCES users (id),
  created_at      timestamptz   NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, credit_note_id)  REFERENCES credit_notes (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)       REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, pos_session_id)  REFERENCES pos_sessions (tenant_id, id),
  FOREIGN KEY (tenant_id, payment_mode_id) REFERENCES payment_modes (tenant_id, id)
);
CREATE INDEX refunds_session_ix ON refunds (tenant_id, pos_session_id) WHERE pos_session_id IS NOT NULL;
CREATE INDEX refunds_credit_note_ix ON refunds (tenant_id, credit_note_id);

-- The ledger records credit notes (credit) and refunds paid out (debit).
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_doc_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_doc_type_check
  CHECK (doc_type IN ('invoice', 'payment', 'credit_note', 'refund'));

-- ─────────────────────────────── Security ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['pos_sessions', 'credit_notes', 'credit_note_items', 'refunds']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON pos_sessions TO nexus_app;
GRANT SELECT, INSERT ON credit_notes, credit_note_items, refunds TO nexus_app;
