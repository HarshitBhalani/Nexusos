-- 000005 Pricing (Phase 3C, R4): price groups, price lists and
-- customer-specific prices. Resolution order: customer price → the customer's
-- price group → applicable price list → variant standard price.
--
-- Windows are [effective_from, effective_to); NULL effective_to is open-ended.
-- Overlaps are rejected only within the same level and scope (exclusion
-- constraints below); overlaps between levels are expected.
-- unit_id is the variant's sale unit (one per variant in V1, A15b); a product's
-- unit can't change while prices reference it.

-- ─────────────────────────────── Price groups ───────────────────────────────

CREATE TABLE price_groups (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  name        text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  description text        NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  archived_at timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  version     integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX price_groups_name_uq ON price_groups (tenant_id, lower(name)) WHERE archived_at IS NULL;
CREATE TRIGGER price_groups_updated_at BEFORE UPDATE ON price_groups FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE customers ADD COLUMN price_group_id uuid,
  ADD FOREIGN KEY (tenant_id, price_group_id) REFERENCES price_groups (tenant_id, id);
CREATE INDEX customers_price_group_idx ON customers (tenant_id, price_group_id) WHERE price_group_id IS NOT NULL;

CREATE TABLE price_group_items (
  id             uuid          NOT NULL PRIMARY KEY,
  tenant_id      uuid          NOT NULL,
  price_group_id uuid          NOT NULL,
  variant_id     uuid          NOT NULL,
  branch_id      uuid,         -- NULL = all branches
  unit_id        uuid          NOT NULL,
  price          numeric(18,4) NOT NULL CHECK (price >= 0),
  effective_from date          NOT NULL,
  effective_to   date          CHECK (effective_to > effective_from),
  created_by     uuid,
  updated_by     uuid,
  created_at     timestamptz   NOT NULL DEFAULT now(),
  updated_at     timestamptz   NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, price_group_id) REFERENCES price_groups (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id)     REFERENCES product_variants (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)      REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, unit_id)        REFERENCES units (tenant_id, id),
  CONSTRAINT price_group_items_no_overlap EXCLUDE USING gist (
    price_group_id WITH =, variant_id WITH =,
    COALESCE(branch_id, '00000000-0000-0000-0000-000000000000'::uuid) WITH =, unit_id WITH =,
    daterange(effective_from, effective_to, '[)') WITH &&)
);
CREATE INDEX price_group_items_variant_idx ON price_group_items (tenant_id, variant_id);
CREATE TRIGGER price_group_items_updated_at BEFORE UPDATE ON price_group_items FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Customer prices ───────────────────────────────

CREATE TABLE customer_prices (
  id             uuid          NOT NULL PRIMARY KEY,
  tenant_id      uuid          NOT NULL,
  customer_id    uuid          NOT NULL,
  variant_id     uuid          NOT NULL,
  branch_id      uuid,         -- NULL = all branches
  unit_id        uuid          NOT NULL,
  price          numeric(18,4) NOT NULL CHECK (price >= 0),
  effective_from date          NOT NULL,
  effective_to   date          CHECK (effective_to > effective_from),
  created_by     uuid,
  updated_by     uuid,
  created_at     timestamptz   NOT NULL DEFAULT now(),
  updated_at     timestamptz   NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, customer_id) REFERENCES customers (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id)  REFERENCES product_variants (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)   REFERENCES branches (tenant_id, id),
  FOREIGN KEY (tenant_id, unit_id)     REFERENCES units (tenant_id, id),
  CONSTRAINT customer_prices_no_overlap EXCLUDE USING gist (
    customer_id WITH =, variant_id WITH =,
    COALESCE(branch_id, '00000000-0000-0000-0000-000000000000'::uuid) WITH =, unit_id WITH =,
    daterange(effective_from, effective_to, '[)') WITH &&)
);
CREATE INDEX customer_prices_variant_idx ON customer_prices (tenant_id, variant_id);
CREATE TRIGGER customer_prices_updated_at BEFORE UPDATE ON customer_prices FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Price lists ───────────────────────────────

CREATE TABLE price_lists (
  id             uuid        NOT NULL PRIMARY KEY,
  tenant_id      uuid        NOT NULL REFERENCES tenants (id),
  name           text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  channel        text        NOT NULL DEFAULT 'all' CHECK (channel IN ('retail', 'bulk', 'all')),
  -- Winner among applicable lists: highest priority, then latest
  -- effective_from, then highest sequence (unique, so always decisive).
  priority       integer     NOT NULL DEFAULT 0 CHECK (priority BETWEEN -1000 AND 1000),
  sequence       integer     NOT NULL CHECK (sequence > 0),
  effective_from date        NOT NULL,
  effective_to   date        CHECK (effective_to > effective_from),
  status         text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
  archived_at    timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  version        integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, sequence)
);
CREATE UNIQUE INDEX price_lists_name_uq ON price_lists (tenant_id, lower(name)) WHERE archived_at IS NULL;
CREATE TRIGGER price_lists_updated_at BEFORE UPDATE ON price_lists FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- No rows = the list applies to every branch.
CREATE TABLE price_list_branches (
  tenant_id     uuid NOT NULL,
  price_list_id uuid NOT NULL,
  branch_id     uuid NOT NULL,
  PRIMARY KEY (price_list_id, branch_id),
  FOREIGN KEY (tenant_id, price_list_id) REFERENCES price_lists (tenant_id, id),
  FOREIGN KEY (tenant_id, branch_id)     REFERENCES branches (tenant_id, id)
);

CREATE TABLE price_list_items (
  id            uuid          NOT NULL PRIMARY KEY,
  tenant_id     uuid          NOT NULL,
  price_list_id uuid          NOT NULL,
  variant_id    uuid          NOT NULL,
  unit_id       uuid          NOT NULL,
  price         numeric(18,4) NOT NULL CHECK (price >= 0),
  updated_by    uuid,
  created_at    timestamptz   NOT NULL DEFAULT now(),
  updated_at    timestamptz   NOT NULL DEFAULT now(),
  UNIQUE (price_list_id, variant_id, unit_id),
  FOREIGN KEY (tenant_id, price_list_id) REFERENCES price_lists (tenant_id, id),
  FOREIGN KEY (tenant_id, variant_id)    REFERENCES product_variants (tenant_id, id),
  FOREIGN KEY (tenant_id, unit_id)       REFERENCES units (tenant_id, id)
);
CREATE INDEX price_list_items_variant_idx ON price_list_items (tenant_id, variant_id);
CREATE TRIGGER price_list_items_updated_at BEFORE UPDATE ON price_list_items FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── RLS & grants ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['price_groups', 'price_group_items', 'customer_prices', 'price_lists', 'price_list_branches', 'price_list_items']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON price_groups, price_lists TO nexus_app;
-- Price rows are edited in place; documents keep their own price snapshot (R4).
GRANT SELECT, INSERT, UPDATE, DELETE ON price_group_items, customer_prices, price_list_branches, price_list_items TO nexus_app;
