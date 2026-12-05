-- 000003 Catalogue (Phase 3A): categories, brands, units, tax classes with
-- versioned rates (R7), products and variants.
--
-- Every product has at least one variant; transactions reference variants.
-- One selling unit per variant in V1 (A15b): the product's unit.

-- ─────────────────────────────── Categories ───────────────────────────────

CREATE TABLE categories (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  parent_id   uuid,
  name        text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  sort_order  integer     NOT NULL DEFAULT 0,
  archived_at timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  version     integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, parent_id) REFERENCES categories (tenant_id, id),
  CHECK (parent_id IS NULL OR parent_id <> id)
);
-- Sibling names are unique (case-insensitive) among live categories.
CREATE UNIQUE INDEX categories_sibling_name_uq ON categories
  (tenant_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name))
  WHERE archived_at IS NULL;
CREATE TRIGGER categories_updated_at BEFORE UPDATE ON categories FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Brands ───────────────────────────────

CREATE TABLE brands (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  name        text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  archived_at timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  version     integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX brands_name_uq ON brands (tenant_id, lower(name)) WHERE archived_at IS NULL;
CREATE TRIGGER brands_updated_at BEFORE UPDATE ON brands FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Units ───────────────────────────────

CREATE TABLE units (
  id               uuid        NOT NULL PRIMARY KEY,
  tenant_id        uuid        NOT NULL REFERENCES tenants (id),
  code             text        NOT NULL CHECK (code ~ '^[A-Z][A-Z0-9]{0,9}$'),
  name             text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
  decimals_allowed smallint    NOT NULL DEFAULT 0 CHECK (decimals_allowed BETWEEN 0 AND 4),
  archived_at      timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  version          integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX units_code_uq ON units (tenant_id, code) WHERE archived_at IS NULL;
CREATE TRIGGER units_updated_at BEFORE UPDATE ON units FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Tax classes ───────────────────────────────

-- A tax class groups products taxed the same way (HSN/SAC + rate history).
CREATE TABLE tax_classes (
  id           uuid        NOT NULL PRIMARY KEY,
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  name         text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  jurisdiction text        NOT NULL DEFAULT 'IN-GST' CHECK (jurisdiction IN ('IN-GST')),
  supply_kind  text        NOT NULL DEFAULT 'goods' CHECK (supply_kind IN ('goods', 'services')),
  code         text        NOT NULL CHECK (code ~ '^[0-9]{4}([0-9]{2}){0,2}$'),  -- HSN/SAC: 4, 6 or 8 digits
  archived_at  timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  version      integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX tax_classes_name_uq ON tax_classes (tenant_id, lower(name)) WHERE archived_at IS NULL;
CREATE TRIGGER tax_classes_updated_at BEFORE UPDATE ON tax_classes FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Rates are versioned by date (R7); windows are [effective_from, effective_to).
CREATE TABLE tax_class_rates (
  id             uuid          NOT NULL PRIMARY KEY,
  tenant_id      uuid          NOT NULL,
  tax_class_id   uuid          NOT NULL,
  rate           numeric(7,4)  NOT NULL CHECK (rate >= 0 AND rate <= 100),
  cess_rate      numeric(7,4)  NOT NULL DEFAULT 0 CHECK (cess_rate >= 0 AND cess_rate <= 400),
  effective_from date          NOT NULL,
  effective_to   date          CHECK (effective_to IS NULL OR effective_to > effective_from),
  created_at     timestamptz   NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, tax_class_id) REFERENCES tax_classes (tenant_id, id) ON DELETE CASCADE,
  CONSTRAINT tax_class_rates_no_overlap EXCLUDE USING gist (
    tenant_id WITH =, tax_class_id WITH =, daterange(effective_from, effective_to, '[)') WITH &&)
);

-- ─────────────────────────────── Products ───────────────────────────────

CREATE TABLE products (
  id           uuid        NOT NULL PRIMARY KEY,
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  name         text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  description  text        NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000),
  category_id  uuid,
  brand_id     uuid,
  unit_id      uuid        NOT NULL,
  tax_class_id uuid,
  has_variants boolean     NOT NULL DEFAULT false,
  track_stock  boolean     NOT NULL DEFAULT true,
  status       text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
  archived_at  timestamptz,
  created_by   uuid,
  updated_by   uuid,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  version      integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, category_id)  REFERENCES categories (tenant_id, id),
  FOREIGN KEY (tenant_id, brand_id)     REFERENCES brands (tenant_id, id),
  FOREIGN KEY (tenant_id, unit_id)      REFERENCES units (tenant_id, id),
  FOREIGN KEY (tenant_id, tax_class_id) REFERENCES tax_classes (tenant_id, id)
);
CREATE INDEX products_tenant_name_idx ON products (tenant_id, lower(name), id);
CREATE INDEX products_name_trgm ON products USING gin (name gin_trgm_ops);
CREATE INDEX products_category_idx ON products (tenant_id, category_id);
CREATE TRIGGER products_updated_at BEFORE UPDATE ON products FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE product_variants (
  id             uuid          NOT NULL PRIMARY KEY,
  tenant_id      uuid          NOT NULL,
  product_id     uuid          NOT NULL,
  name           text          NOT NULL DEFAULT '' CHECK (char_length(name) <= 120),  -- e.g. "Red / L"; '' for simple products
  sku            text          NOT NULL CHECK (sku ~ '^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$'),
  barcode        text          CHECK (barcode ~ '^[A-Za-z0-9-]{4,48}$'),
  attributes     jsonb         NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(attributes) = 'object'),
  standard_price numeric(18,4) NOT NULL CHECK (standard_price >= 0),
  mrp            numeric(18,4) CHECK (mrp >= 0),
  cost_price     numeric(18,4) CHECK (cost_price >= 0),
  is_default     boolean       NOT NULL DEFAULT false,
  status         text          NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
  archived_at    timestamptz,
  created_at     timestamptz   NOT NULL DEFAULT now(),
  updated_at     timestamptz   NOT NULL DEFAULT now(),
  version        integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, product_id) REFERENCES products (tenant_id, id),
  CHECK (mrp IS NULL OR standard_price <= mrp)
);
-- SKU and barcode are unique per tenant, including archived variants, so a
-- code printed on old labels never points at a different item.
CREATE UNIQUE INDEX product_variants_sku_uq ON product_variants (tenant_id, upper(sku));
CREATE UNIQUE INDEX product_variants_barcode_uq ON product_variants (tenant_id, barcode) WHERE barcode IS NOT NULL;
CREATE UNIQUE INDEX product_variants_default_uq ON product_variants (tenant_id, product_id) WHERE is_default;
CREATE INDEX product_variants_product_idx ON product_variants (tenant_id, product_id);
CREATE INDEX product_variants_sku_trgm ON product_variants USING gin (sku gin_trgm_ops);
CREATE TRIGGER product_variants_updated_at BEFORE UPDATE ON product_variants FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── RLS & grants ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['categories', 'brands', 'units', 'tax_classes', 'tax_class_rates', 'products', 'product_variants']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON categories, brands, units, tax_classes, products, product_variants TO nexus_app;
-- Rate rows are corrected by closing/replacing windows; unused future rows may be deleted.
GRANT SELECT, INSERT, UPDATE, DELETE ON tax_class_rates TO nexus_app;
