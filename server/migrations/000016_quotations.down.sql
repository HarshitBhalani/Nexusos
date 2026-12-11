DROP POLICY IF EXISTS platform_quotation_expiry ON quotation_status_history;
DROP POLICY IF EXISTS platform_quotation_expiry ON quotations;
REVOKE INSERT ON quotation_status_history FROM nexus_platform;
REVOKE SELECT, UPDATE ON quotations FROM nexus_platform;

REVOKE ALL ON FUNCTION expire_quotations(integer) FROM PUBLIC;
DROP FUNCTION IF EXISTS expire_quotations(integer);

DROP INDEX IF EXISTS orders_quotation_uq;
ALTER TABLE orders DROP COLUMN IF EXISTS quotation_id;

DROP TABLE IF EXISTS quotation_status_history;
DROP TABLE IF EXISTS quotation_items;
DROP TABLE IF EXISTS quotations;
DROP FUNCTION IF EXISTS quotations_delete_guard();
