-- Payment reconciliation, cancellation, dynamic allocation and standalone
-- customer refunds (Phase 7B, doc 05 §6).

-- ── 1. Payments: reconciliation & cancellation metadata ──────────────────────

ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_status_check;
ALTER TABLE payments
  ADD COLUMN reconciled_by       uuid REFERENCES users (id),
  ADD COLUMN reconciled_at       timestamptz,
  ADD COLUMN reconcile_reference text NOT NULL DEFAULT '' CHECK (char_length(reconcile_reference) <= 100),
  ADD COLUMN cancelled_by        uuid REFERENCES users (id),
  ADD COLUMN cancelled_at        timestamptz,
  ADD COLUMN cancel_reason       text NOT NULL DEFAULT '' CHECK (char_length(cancel_reason) <= 500);

ALTER TABLE payments
  ADD CONSTRAINT payments_status_check CHECK (status IN ('recorded', 'reconciled', 'cancelled')),
  ADD CONSTRAINT payments_reconciled_chk CHECK (status <> 'reconciled' OR reconciled_at IS NOT NULL),
  ADD CONSTRAINT payments_cancelled_chk  CHECK (status <> 'cancelled' OR (cancelled_at IS NOT NULL AND char_length(cancel_reason) >= 1));

CREATE INDEX payments_status_ix ON payments (tenant_id, status, received_on DESC);

-- ── 2. Payment allocations: allow multiple append-only allocations per pair ──

DO $$
DECLARE c text;
BEGIN
  SELECT conname INTO c
  FROM pg_constraint
  WHERE conrelid = 'payment_allocations'::regclass AND contype = 'u';
  IF c IS NOT NULL THEN
    EXECUTE format('ALTER TABLE payment_allocations DROP CONSTRAINT %I', c);
  END IF;
END
$$;

CREATE INDEX payment_allocations_pair_ix
  ON payment_allocations (tenant_id, payment_id, invoice_id);

-- ── 3. Refunds: allow standalone customer / payment-advance refunds ──────────

ALTER TABLE refunds ALTER COLUMN credit_note_id DROP NOT NULL;
ALTER TABLE refunds
  ADD COLUMN customer_id uuid,
  ADD COLUMN payment_id  uuid,
  ADD COLUMN refund_date date NOT NULL DEFAULT CURRENT_DATE,
  ADD COLUMN reason      text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500);

ALTER TABLE refunds
  ADD CONSTRAINT refunds_customer_fk FOREIGN KEY (tenant_id, customer_id) REFERENCES customers (tenant_id, id),
  ADD CONSTRAINT refunds_payment_fk  FOREIGN KEY (tenant_id, payment_id)  REFERENCES payments (tenant_id, id),
  ADD CONSTRAINT refunds_source_chk  CHECK (credit_note_id IS NOT NULL OR (customer_id IS NOT NULL AND char_length(reason) >= 1));

CREATE INDEX refunds_customer_ix ON refunds (tenant_id, customer_id, created_at DESC) WHERE customer_id IS NOT NULL;
CREATE INDEX refunds_payment_ix  ON refunds (tenant_id, payment_id) WHERE payment_id IS NOT NULL;
