DROP TABLE IF EXISTS delivery_returns;
DROP TABLE IF EXISTS delivery_stops;
DROP TABLE IF EXISTS delivery_runs;
DROP TABLE IF EXISTS driver_branches;
DROP TABLE IF EXISTS drivers;

DELETE FROM number_series WHERE doc_kind = 'delivery_run';
ALTER TABLE number_series DROP CONSTRAINT IF EXISTS number_series_doc_kind_check;
ALTER TABLE number_series ADD CONSTRAINT number_series_doc_kind_check
  CHECK (doc_kind IN ('tax_invoice', 'bill_of_supply', 'credit_note',
                      'payment_receipt', 'order', 'quotation', 'stock_document', 'dispatch'));

DELETE FROM files WHERE kind IN ('delivery_proof', 'delivery_signature');
ALTER TABLE files DROP CONSTRAINT IF EXISTS files_kind_check;
ALTER TABLE files ADD CONSTRAINT files_kind_check
  CHECK (kind IN ('product_image', 'import', 'export'));
