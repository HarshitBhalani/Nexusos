DROP INDEX IF EXISTS refunds_payment_ix;
DROP INDEX IF EXISTS refunds_customer_ix;
ALTER TABLE refunds DROP CONSTRAINT IF EXISTS refunds_source_chk;
ALTER TABLE refunds DROP CONSTRAINT IF EXISTS refunds_payment_fk;
ALTER TABLE refunds DROP CONSTRAINT IF EXISTS refunds_customer_fk;
DELETE FROM refunds WHERE credit_note_id IS NULL;
ALTER TABLE refunds
  DROP COLUMN IF EXISTS reason,
  DROP COLUMN IF EXISTS refund_date,
  DROP COLUMN IF EXISTS payment_id,
  DROP COLUMN IF EXISTS customer_id;
ALTER TABLE refunds ALTER COLUMN credit_note_id SET NOT NULL;

DROP INDEX IF EXISTS payment_allocations_pair_ix;
WITH merged AS (
  SELECT MIN(id::text)::uuid AS keep_id, tenant_id, payment_id, invoice_id, SUM(amount) AS total_amt
  FROM payment_allocations
  GROUP BY tenant_id, payment_id, invoice_id
  HAVING count(*) > 1
),
upd AS (
  UPDATE payment_allocations pa
  SET amount = m.total_amt
  FROM merged m
  WHERE pa.id = m.keep_id
  RETURNING pa.id
)
DELETE FROM payment_allocations pa
USING merged m
WHERE pa.tenant_id = m.tenant_id
  AND pa.payment_id = m.payment_id
  AND pa.invoice_id = m.invoice_id
  AND pa.id <> m.keep_id;
ALTER TABLE payment_allocations ADD CONSTRAINT payment_allocations_tenant_id_payment_id_invoice_id_key
  UNIQUE (tenant_id, payment_id, invoice_id);

DROP INDEX IF EXISTS payments_status_ix;
ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_cancelled_chk;
ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_reconciled_chk;
ALTER TABLE payments DROP CONSTRAINT IF EXISTS payments_status_check;
UPDATE payments SET status = 'recorded' WHERE status = 'reconciled';
ALTER TABLE payments
  DROP COLUMN IF EXISTS cancel_reason,
  DROP COLUMN IF EXISTS cancelled_at,
  DROP COLUMN IF EXISTS cancelled_by,
  DROP COLUMN IF EXISTS reconcile_reference,
  DROP COLUMN IF EXISTS reconciled_at,
  DROP COLUMN IF EXISTS reconciled_by;
ALTER TABLE payments ADD CONSTRAINT payments_status_check CHECK (status IN ('recorded', 'cancelled'));
