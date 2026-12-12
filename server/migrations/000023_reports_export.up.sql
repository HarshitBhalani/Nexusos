-- Allow report exports through export_jobs (Phase 8B, doc 10).

ALTER TABLE export_jobs DROP CONSTRAINT IF EXISTS export_jobs_kind_check;
ALTER TABLE export_jobs ADD CONSTRAINT export_jobs_kind_check
  CHECK (kind IN ('products', 'customers', 'price_list_items', 'report'));
