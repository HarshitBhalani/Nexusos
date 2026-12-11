DROP TABLE IF EXISTS invoice_orders;

ALTER TABLE invoice_items
  DROP COLUMN IF EXISTS dispatch_line_id,
  DROP COLUMN IF EXISTS order_item_id,
  DROP COLUMN IF EXISTS order_id;

ALTER TABLE invoices
  DROP CONSTRAINT IF EXISTS invoices_early_reason_ck,
  DROP COLUMN IF EXISTS early_reason,
  DROP COLUMN IF EXISTS is_early;

DROP TABLE IF EXISTS dispatch_lines;
DROP TABLE IF EXISTS dispatches;
