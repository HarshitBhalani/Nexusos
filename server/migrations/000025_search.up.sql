-- Phase 9B: recent searches per tenant user and pg_trgm search indexes.

CREATE TABLE recent_searches (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  user_id     uuid        NOT NULL REFERENCES users (id),
  query       text        NOT NULL CHECK (char_length(query) BETWEEN 1 AND 120),
  types       text[]      NOT NULL DEFAULT '{}',
  entity_type text        NOT NULL DEFAULT '' CHECK (char_length(entity_type) <= 40),
  entity_id   uuid,
  label       text        NOT NULL DEFAULT '' CHECK (char_length(label) <= 200),
  link        text        NOT NULL DEFAULT '' CHECK (char_length(link) <= 300),
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX recent_searches_user_query_uq
  ON recent_searches (tenant_id, user_id, lower(query));
CREATE INDEX recent_searches_user_recent_ix
  ON recent_searches (tenant_id, user_id, created_at DESC);

ALTER TABLE recent_searches ENABLE ROW LEVEL SECURITY;
ALTER TABLE recent_searches FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON recent_searches
  USING (tenant_id = app_current_tenant())
  WITH CHECK (tenant_id = app_current_tenant());

GRANT SELECT, INSERT, UPDATE, DELETE ON recent_searches TO nexus_app;

-- Trigram indexes for global search (customers.name, products.name, product_variants.sku/barcode already exist).
CREATE INDEX IF NOT EXISTS orders_number_trgm
  ON orders USING gin (number gin_trgm_ops) WHERE number IS NOT NULL;
CREATE INDEX IF NOT EXISTS orders_customer_name_trgm
  ON orders USING gin (customer_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS invoices_number_trgm
  ON invoices USING gin (number gin_trgm_ops) WHERE number IS NOT NULL;
CREATE INDEX IF NOT EXISTS invoices_customer_name_trgm
  ON invoices USING gin (customer_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS payments_number_trgm
  ON payments USING gin (number gin_trgm_ops) WHERE number IS NOT NULL;
CREATE INDEX IF NOT EXISTS payments_reference_trgm
  ON payments USING gin (reference gin_trgm_ops) WHERE reference <> '';
CREATE INDEX IF NOT EXISTS branches_name_trgm
  ON branches USING gin (name gin_trgm_ops);
