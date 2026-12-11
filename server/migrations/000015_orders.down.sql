DROP POLICY IF EXISTS platform_reservation_expiry ON stock_balances;
REVOKE SELECT, UPDATE ON stock_balances FROM nexus_platform;
-- Reservations go away with their table; balances drop what they held.
UPDATE stock_balances SET reserved = 0 WHERE reserved <> 0;
DROP FUNCTION IF EXISTS expire_stock_reservations(integer);
DROP TABLE IF EXISTS stock_reservations;
DROP TABLE IF EXISTS order_status_history;
DROP TABLE IF EXISTS order_items;
DROP TABLE IF EXISTS orders;
DROP FUNCTION IF EXISTS orders_delete_guard();
DROP FUNCTION IF EXISTS seed_order_types(uuid);
DROP TABLE IF EXISTS order_types;
ALTER TABLE branches DROP COLUMN IF EXISTS reservation_enforcement;
ALTER TABLE tenant_settings
  DROP COLUMN IF EXISTS reservation_fallback_hours,
  DROP COLUMN IF EXISTS reservation_grace_hours,
  DROP COLUMN IF EXISTS reservation_enforcement;
