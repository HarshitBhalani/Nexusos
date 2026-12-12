DROP INDEX IF EXISTS branches_name_trgm;
DROP INDEX IF EXISTS payments_reference_trgm;
DROP INDEX IF EXISTS payments_number_trgm;
DROP INDEX IF EXISTS invoices_customer_name_trgm;
DROP INDEX IF EXISTS invoices_number_trgm;
DROP INDEX IF EXISTS orders_customer_name_trgm;
DROP INDEX IF EXISTS orders_number_trgm;

DROP TABLE IF EXISTS recent_searches;
