DROP TABLE IF EXISTS invoice_cancellations;

ALTER TABLE invoices
  DROP COLUMN IF EXISTS discard_reason,
  DROP COLUMN IF EXISTS discarded_at,
  DROP COLUMN IF EXISTS discarded_by;

DELETE FROM ledger_entries WHERE doc_type IN ('invoice_reversal', 'payment_reversal');
ALTER TABLE ledger_entries DROP CONSTRAINT IF EXISTS ledger_entries_doc_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_doc_type_check
  CHECK (doc_type IN ('invoice', 'payment', 'credit_note', 'refund'));
