DROP TABLE IF EXISTS price_list_items;
DROP TABLE IF EXISTS price_list_branches;
DROP TABLE IF EXISTS price_lists;
DROP TABLE IF EXISTS customer_prices;
DROP TABLE IF EXISTS price_group_items;
ALTER TABLE IF EXISTS customers DROP COLUMN IF EXISTS price_group_id;
DROP TABLE IF EXISTS price_groups;
