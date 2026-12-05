-- Files, product images, import and export jobs (Phase 3E).

-- ─────────────────────────────── Files ───────────────────────────────

-- A file is created `pending` when an upload URL is issued and becomes
-- `ready` when the API has checked the stored bytes (confirm). Only ready
-- files can be attached or imported.
CREATE TABLE files (
  id           uuid        NOT NULL PRIMARY KEY,
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  kind         text        NOT NULL CHECK (kind IN ('product_image', 'import', 'export')),
  filename     text        NOT NULL CHECK (char_length(filename) BETWEEN 1 AND 200),
  content_type text        NOT NULL CHECK (char_length(content_type) BETWEEN 3 AND 120),
  size_bytes   bigint      NOT NULL CHECK (size_bytes > 0),
  storage_key  text        NOT NULL UNIQUE,
  status       text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ready')),
  sha256       text        CHECK (sha256 ~ '^[0-9a-f]{64}$'),
  width        integer     CHECK (width > 0),
  height       integer     CHECK (height > 0),
  created_by   uuid,
  created_at   timestamptz NOT NULL DEFAULT now(),
  confirmed_at timestamptz,
  UNIQUE (tenant_id, id),
  CHECK ((status = 'ready') = (confirmed_at IS NOT NULL AND sha256 IS NOT NULL)),
  CHECK (storage_key = 'tenants/' || tenant_id || '/' || kind || '/' || id)
);
CREATE INDEX files_tenant_created_idx ON files (tenant_id, created_at DESC);

-- ─────────────────────────────── Product images ───────────────────────────────

-- Position 0 is the primary image. Positions are unique per product; the
-- constraint is deferred so a reorder can swap positions in one transaction.
CREATE TABLE product_images (
  id         uuid        NOT NULL PRIMARY KEY,
  tenant_id  uuid        NOT NULL,
  product_id uuid        NOT NULL,
  file_id    uuid        NOT NULL,
  position   integer     NOT NULL CHECK (position BETWEEN 0 AND 9),
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (file_id),
  CONSTRAINT product_images_position_uq UNIQUE (product_id, position) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (tenant_id, product_id) REFERENCES products (tenant_id, id),
  FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id)
);
CREATE INDEX product_images_product_idx ON product_images (tenant_id, product_id, position);

-- ─────────────────────────────── Imports ───────────────────────────────

-- queued → validating → validated → committing → completed; any → failed
-- (a problem with the file as a whole). Row problems never fail the job.
CREATE TABLE import_jobs (
  id             uuid        NOT NULL PRIMARY KEY,
  tenant_id      uuid        NOT NULL REFERENCES tenants (id),
  kind           text        NOT NULL CHECK (kind IN ('products', 'customers', 'price_list_items')),
  file_id        uuid        NOT NULL,
  options        jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(options) = 'object'),
  -- What the requester was allowed to do when the job was created; the
  -- worker applies these, not the permissions of whoever runs it.
  caller         jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(caller) = 'object'),
  status         text        NOT NULL DEFAULT 'queued'
                             CHECK (status IN ('queued', 'validating', 'validated', 'committing', 'completed', 'failed')),
  mode           text        CHECK (mode IN ('skip_duplicates', 'update_existing')),
  total_rows     integer     NOT NULL DEFAULT 0,
  error_rows     integer     NOT NULL DEFAULT 0,
  create_rows    integer     NOT NULL DEFAULT 0,
  update_rows    integer     NOT NULL DEFAULT 0, -- valid rows matching an existing record
  committed_rows integer     NOT NULL DEFAULT 0,
  skipped_rows   integer     NOT NULL DEFAULT 0,
  failed_rows    integer     NOT NULL DEFAULT 0,
  error          text,
  created_by     uuid        NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  validated_at   timestamptz,
  commit_started_at timestamptz,
  completed_at   timestamptz,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
  CHECK ((status IN ('committing', 'completed')) <= (mode IS NOT NULL)),
  CHECK ((status = 'failed') = (error IS NOT NULL))
);
CREATE INDEX import_jobs_tenant_created_idx ON import_jobs (tenant_id, created_at DESC);
CREATE TRIGGER import_jobs_updated_at BEFORE UPDATE ON import_jobs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE import_rows (
  id        uuid    NOT NULL PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid    NOT NULL,
  job_id    uuid    NOT NULL,
  row_no    integer NOT NULL CHECK (row_no > 0),   -- line/row number in the file
  data      jsonb   NOT NULL CHECK (jsonb_typeof(data) = 'object'),
  errors    jsonb   NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(errors) = 'object'),
  status    text    NOT NULL CHECK (status IN ('valid', 'error', 'committed', 'skipped', 'failed')),
  action    text    CHECK (action IN ('create', 'update')),
  target_id uuid,                                  -- the record created or matched
  message   text,
  UNIQUE (job_id, row_no),
  FOREIGN KEY (tenant_id, job_id) REFERENCES import_jobs (tenant_id, id) ON DELETE CASCADE,
  CHECK ((status = 'error') = (errors <> '{}'::jsonb)),
  CHECK (status = 'error' OR action IS NOT NULL)
);
CREATE INDEX import_rows_job_status_idx ON import_rows (job_id, status, row_no);

-- ─────────────────────────────── Exports ───────────────────────────────

CREATE TABLE export_jobs (
  id           uuid        NOT NULL PRIMARY KEY,
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  kind         text        NOT NULL CHECK (kind IN ('products', 'customers', 'price_list_items')),
  format       text        NOT NULL CHECK (format IN ('csv', 'xlsx')),
  params       jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(params) = 'object'),
  caller       jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(caller) = 'object'),
  status       text        NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'completed', 'failed')),
  file_id      uuid,
  row_count    integer,
  error        text,
  created_by   uuid        NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  completed_at timestamptz,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, file_id) REFERENCES files (tenant_id, id),
  CHECK ((status = 'completed') = (file_id IS NOT NULL AND completed_at IS NOT NULL)),
  CHECK ((status = 'failed') = (error IS NOT NULL))
);
CREATE INDEX export_jobs_tenant_created_idx ON export_jobs (tenant_id, created_by, created_at DESC);

-- ─────────────────────────────── RLS & grants ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['files', 'product_images', 'import_jobs', 'import_rows', 'export_jobs']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON files, import_jobs, export_jobs TO nexus_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON product_images, import_rows TO nexus_app;
