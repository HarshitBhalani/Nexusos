ALTER TABLE IF EXISTS customer_groups DROP CONSTRAINT IF EXISTS customer_groups_tenant_id_parent_customer_id_fkey;
DROP TABLE IF EXISTS customer_addresses;
DROP TABLE IF EXISTS customer_contacts;
DROP TABLE IF EXISTS customers;
DROP TABLE IF EXISTS customer_groups;
DROP TABLE IF EXISTS tenant_counters;
