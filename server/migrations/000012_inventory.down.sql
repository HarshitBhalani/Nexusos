DROP TABLE IF EXISTS stock_movements;
DROP TABLE IF EXISTS stock_document_lines;
DROP TABLE IF EXISTS stock_documents;
DROP FUNCTION IF EXISTS stock_documents_guard_delete();
DROP TABLE IF EXISTS stock_balances;
ALTER TABLE branches DROP COLUMN IF EXISTS negative_stock_policy;
ALTER TABLE tenant_settings DROP COLUMN IF EXISTS negative_stock_policy;
