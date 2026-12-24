ALTER TABLE ledger_entries DROP CONSTRAINT IF EXISTS ledger_entries_doc_type_check;
DELETE FROM ledger_entries WHERE doc_type IN ('credit_note', 'refund');
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_doc_type_check CHECK (doc_type IN ('invoice', 'payment'));
DROP TABLE IF EXISTS refunds;
DROP TABLE IF EXISTS credit_note_items;
DROP TABLE IF EXISTS credit_notes;
ALTER TABLE invoice_items DROP CONSTRAINT IF EXISTS invoice_items_tenant_id_uq;
ALTER TABLE invoice_items DROP CONSTRAINT IF EXISTS invoice_items_returned_ck;
ALTER TABLE invoice_items DROP COLUMN IF EXISTS returned_qty;
ALTER TABLE invoice_items DROP COLUMN IF EXISTS price_overridden;
ALTER TABLE invoice_items DROP COLUMN IF EXISTS discount;
ALTER TABLE payments DROP COLUMN IF EXISTS pos_session_id;
ALTER TABLE invoices DROP CONSTRAINT IF EXISTS invoices_settlement_ck;
ALTER TABLE invoices DROP CONSTRAINT IF EXISTS invoices_payment_status_ck;
ALTER TABLE invoices DROP COLUMN IF EXISTS counter_updated_at;
ALTER TABLE invoices DROP COLUMN IF EXISTS counter_status;
ALTER TABLE invoices DROP COLUMN IF EXISTS amount_credited;
ALTER TABLE invoices DROP COLUMN IF EXISTS discount_total;
ALTER TABLE invoices DROP COLUMN IF EXISTS pos_session_id;
-- Credits are gone with amount_credited: restate payment status from payments alone.
UPDATE invoices SET payment_status = CASE WHEN amount_paid = 0 AND grand_total > 0 THEN 'unpaid'
                                          WHEN amount_paid < grand_total THEN 'partial' ELSE 'paid' END;
ALTER TABLE invoices
  ADD CHECK (amount_paid >= 0 AND amount_paid <= grand_total),
  ADD CHECK (payment_status = CASE WHEN amount_paid = 0 AND grand_total > 0 THEN 'unpaid'
                                   WHEN amount_paid < grand_total THEN 'partial' ELSE 'paid' END);
DROP TABLE IF EXISTS pos_sessions;
