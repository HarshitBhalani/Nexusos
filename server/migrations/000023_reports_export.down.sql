DELETE FROM export_jobs WHERE kind = 'report';
ALTER TABLE export_jobs DROP CONSTRAINT IF EXISTS export_jobs_kind_check;
ALTER TABLE export_jobs ADD CONSTRAINT export_jobs_kind_check
  CHECK (kind IN ('products', 'customers', 'price_list_items'));
