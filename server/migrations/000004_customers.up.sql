-- 000004 Customers (Phase 3B): customer groups with a billing account (A6),
-- customers with GST registration and an approval workflow, contacts and
-- addresses. Plus a per-tenant counter used for generated codes.
--
-- Opening balances are captured here; the receivables phase posts them as
-- opening ledger entries (C1) and locks them once posted.

-- ─────────────────────────────── Counters ───────────────────────────────

-- Simple per-tenant counters for human-friendly codes (not for legal document
-- numbers, which use gap-free series under a row lock, R2).
CREATE TABLE tenant_counters (
  tenant_id  uuid   NOT NULL REFERENCES tenants (id),
  key        text   NOT NULL CHECK (key ~ '^[a-z_]{1,40}$'),
  next_value bigint NOT NULL DEFAULT 1 CHECK (next_value > 0),
  PRIMARY KEY (tenant_id, key)
);

-- ─────────────────────────────── Groups ───────────────────────────────

CREATE TABLE customer_groups (
  id                 uuid          NOT NULL PRIMARY KEY,
  tenant_id          uuid          NOT NULL REFERENCES tenants (id),
  name               text          NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  -- The billing account: a member customer that pays for the group (A6).
  parent_customer_id uuid,
  credit_limit       numeric(18,4) CHECK (credit_limit >= 0),
  credit_days        smallint      CHECK (credit_days BETWEEN 0 AND 365),
  archived_at        timestamptz,
  created_at         timestamptz   NOT NULL DEFAULT now(),
  updated_at         timestamptz   NOT NULL DEFAULT now(),
  version            integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX customer_groups_name_uq ON customer_groups (tenant_id, lower(name)) WHERE archived_at IS NULL;
CREATE TRIGGER customer_groups_updated_at BEFORE UPDATE ON customer_groups FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── Customers ───────────────────────────────

CREATE TABLE customers (
  id               uuid          NOT NULL PRIMARY KEY,
  tenant_id        uuid          NOT NULL REFERENCES tenants (id),
  code             text          NOT NULL CHECK (code ~ '^[A-Z0-9][A-Z0-9-]{0,19}$'),
  name             text          NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  legal_name       text          NOT NULL DEFAULT '' CHECK (char_length(legal_name) <= 200),
  type             text          NOT NULL CHECK (type IN ('retail', 'business')),
  group_id         uuid,
  phone            text          CHECK (phone ~ '^\+?[0-9]{7,15}$'),
  email            text          CHECK (char_length(email) <= 254),
  gst_registration text          NOT NULL DEFAULT 'unregistered'
                                 CHECK (gst_registration IN ('registered', 'unregistered', 'composition', 'sez')),
  gstin            text          CHECK (gstin ~ '^[0-9]{2}[A-Z0-9]{13}$'),
  -- Place-of-supply state; equals the GSTIN prefix when registered.
  state_code       text          CHECK (state_code ~ '^[0-9]{2}$'),
  credit_limit     numeric(18,4) CHECK (credit_limit >= 0),
  credit_days      smallint      CHECK (credit_days BETWEEN 0 AND 365),
  opening_balance  numeric(18,4) NOT NULL DEFAULT 0,
  approval_status  text          NOT NULL CHECK (approval_status IN ('pending', 'approved', 'rejected')),
  approval_note    text          NOT NULL DEFAULT '' CHECK (char_length(approval_note) <= 500),
  reviewed_by      uuid,          -- who approved or rejected, last
  reviewed_at      timestamptz,
  status           text          NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
  notes            text          NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
  archived_at      timestamptz,
  created_by       uuid,
  updated_by       uuid,
  created_at       timestamptz   NOT NULL DEFAULT now(),
  updated_at       timestamptz   NOT NULL DEFAULT now(),
  version          integer       NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  FOREIGN KEY (tenant_id, group_id) REFERENCES customer_groups (tenant_id, id),
  CHECK ((gst_registration = 'unregistered') = (gstin IS NULL)),
  CHECK (gstin IS NULL OR state_code = substr(gstin, 1, 2)),
  CHECK ((approval_status = 'pending') = (reviewed_at IS NULL))
);
-- Codes are never reused, archived customers included.
CREATE UNIQUE INDEX customers_code_uq ON customers (tenant_id, code);
CREATE INDEX customers_tenant_name_idx ON customers (tenant_id, lower(name), id);
CREATE INDEX customers_name_trgm ON customers USING gin (name gin_trgm_ops);
CREATE INDEX customers_phone_idx ON customers (tenant_id, phone) WHERE phone IS NOT NULL;
CREATE INDEX customers_gstin_idx ON customers (tenant_id, gstin) WHERE gstin IS NOT NULL;
CREATE INDEX customers_group_idx ON customers (tenant_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX customers_pending_idx ON customers (tenant_id, created_at) WHERE approval_status = 'pending';
CREATE TRIGGER customers_updated_at BEFORE UPDATE ON customers FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE customer_groups
  ADD FOREIGN KEY (tenant_id, parent_customer_id) REFERENCES customers (tenant_id, id);

-- ─────────────────────────────── Contacts & addresses ───────────────────────────────

CREATE TABLE customer_contacts (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL,
  customer_id uuid        NOT NULL,
  name        text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
  designation text        NOT NULL DEFAULT '' CHECK (char_length(designation) <= 80),
  phone       text        CHECK (phone ~ '^\+?[0-9]{7,15}$'),
  email       text        CHECK (char_length(email) <= 254),
  is_primary  boolean     NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, customer_id) REFERENCES customers (tenant_id, id)
);
CREATE INDEX customer_contacts_customer_idx ON customer_contacts (tenant_id, customer_id);
CREATE UNIQUE INDEX customer_contacts_primary_uq ON customer_contacts (customer_id) WHERE is_primary;
CREATE TRIGGER customer_contacts_updated_at BEFORE UPDATE ON customer_contacts FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE customer_addresses (
  id                  uuid        NOT NULL PRIMARY KEY,
  tenant_id           uuid        NOT NULL,
  customer_id         uuid        NOT NULL,
  label               text        NOT NULL DEFAULT '' CHECK (char_length(label) <= 40),
  line1               text        NOT NULL CHECK (char_length(line1) BETWEEN 1 AND 200),
  line2               text        NOT NULL DEFAULT '' CHECK (char_length(line2) <= 200),
  city                text        NOT NULL DEFAULT '' CHECK (char_length(city) <= 80),
  state               text        NOT NULL DEFAULT '' CHECK (char_length(state) <= 80),
  state_code          text        CHECK (state_code ~ '^[0-9]{2}$'),
  postal_code         text        NOT NULL DEFAULT '' CHECK (char_length(postal_code) <= 12),
  country             text        NOT NULL DEFAULT 'IN' CHECK (country ~ '^[A-Z]{2}$'),
  is_default_billing  boolean     NOT NULL DEFAULT false,
  is_default_shipping boolean     NOT NULL DEFAULT false,
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, customer_id) REFERENCES customers (tenant_id, id)
);
CREATE INDEX customer_addresses_customer_idx ON customer_addresses (tenant_id, customer_id);
CREATE UNIQUE INDEX customer_addresses_billing_uq ON customer_addresses (customer_id) WHERE is_default_billing;
CREATE UNIQUE INDEX customer_addresses_shipping_uq ON customer_addresses (customer_id) WHERE is_default_shipping;
CREATE TRIGGER customer_addresses_updated_at BEFORE UPDATE ON customer_addresses FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────────── RLS & grants ───────────────────────────────

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['tenant_counters', 'customer_groups', 'customers', 'customer_contacts', 'customer_addresses']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON tenant_counters, customer_groups, customers TO nexus_app;
-- Contacts and addresses are plain child rows; documents snapshot them, so they can be deleted.
GRANT SELECT, INSERT, UPDATE, DELETE ON customer_contacts, customer_addresses TO nexus_app;
