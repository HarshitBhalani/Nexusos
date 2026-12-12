DROP TABLE IF EXISTS fy_closings;
DROP TABLE IF EXISTS accounting_periods;
ALTER TABLE financial_years
  DROP COLUMN IF EXISTS version,
  DROP COLUMN IF EXISTS reopened_at,
  DROP COLUMN IF EXISTS reopened_by,
  DROP COLUMN IF EXISTS closed_at,
  DROP COLUMN IF EXISTS closed_by;
