-- 000002 Identity, tenancy and access control (Phase 2).
--
-- Global tables (no tenant_id): users, pending_registrations, otp_codes,
-- sessions, refresh_tokens, permissions, tenants (tenants has its own RLS).
-- Tenant-owned tables carry tenant_id, UNIQUE (tenant_id, id) for composite
-- FKs, and FORCE ROW LEVEL SECURITY bound to app_current_tenant().

-- ───────────────────────── Users & authentication ─────────────────────────

CREATE TABLE users (
  id                 uuid        PRIMARY KEY,
  email              citext      NOT NULL UNIQUE CHECK (char_length(email) BETWEEN 3 AND 254),
  name               text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
  phone              text        CHECK (phone ~ '^\+?[0-9]{7,15}$'),
  password_hash      text        NOT NULL,
  email_verified_at  timestamptz,
  status             text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  is_platform_admin  boolean     NOT NULL DEFAULT false,
  password_changed_at timestamptz NOT NULL DEFAULT now(),
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER users_updated_at BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Registration before email verification. Nothing else exists until the OTP
-- is verified (doc 08).
CREATE TABLE pending_registrations (
  id             uuid        PRIMARY KEY,
  email          citext      NOT NULL,
  payload        jsonb       NOT NULL,          -- owner + business details, password hash
  otp_hash       bytea       NOT NULL,
  otp_expires_at timestamptz NOT NULL,
  attempts       integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  send_count     integer     NOT NULL DEFAULT 1 CHECK (send_count >= 0),
  last_sent_at   timestamptz NOT NULL DEFAULT now(),
  consumed_at    timestamptz,
  result_user_id   uuid,                        -- set on success: makes verify idempotent
  result_tenant_id uuid,
  created_at     timestamptz NOT NULL DEFAULT now(),
  expires_at     timestamptz NOT NULL           -- whole registration (e.g. 24h)
);
-- One open registration per email; re-registering updates it.
CREATE UNIQUE INDEX pending_registrations_open_email_uq ON pending_registrations (email) WHERE consumed_at IS NULL;

CREATE TABLE otp_codes (
  id           uuid        PRIMARY KEY,
  user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  purpose      text        NOT NULL CHECK (purpose IN ('reset_password')),
  code_hash    bytea       NOT NULL,
  expires_at   timestamptz NOT NULL,
  attempts     integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  consumed_at  timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX otp_codes_open_uq ON otp_codes (user_id, purpose) WHERE consumed_at IS NULL;

-- ─────────────────────────────── Tenants ────────────────────────────────

CREATE TABLE tenants (
  id            uuid        PRIMARY KEY,
  name          text        NOT NULL CHECK (char_length(name) BETWEEN 2 AND 120),
  slug          text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9](?:[a-z0-9-]{0,46}[a-z0-9])?$'),
  status        text        NOT NULL DEFAULT 'onboarding'
                            CHECK (status IN ('onboarding', 'active', 'suspended', 'closed')),
  plan_code     text        NOT NULL DEFAULT 'standard',   -- C6: billing-ready, unused in V1
  country       text        NOT NULL DEFAULT 'IN' CHECK (country ~ '^[A-Z]{2}$'),
  currency      text        NOT NULL DEFAULT 'INR' CHECK (currency ~ '^[A-Z]{3}$'),
  timezone      text        NOT NULL DEFAULT 'Asia/Kolkata',
  state         text        CHECK (char_length(state) <= 80),
  city          text        CHECK (char_length(city) <= 80),
  owner_user_id uuid        NOT NULL REFERENCES users (id),
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER tenants_updated_at BEFORE UPDATE ON tenants FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE tenant_settings (
  tenant_id                 uuid        PRIMARY KEY REFERENCES tenants (id),
  date_format               text        NOT NULL DEFAULT 'DD/MM/YYYY',
  fy_start_month            smallint    NOT NULL DEFAULT 4 CHECK (fy_start_month BETWEEN 1 AND 12),
  enabled_modules           text[]      NOT NULL DEFAULT '{}',
  feature_flags             jsonb       NOT NULL DEFAULT '{}',
  created_at                timestamptz NOT NULL DEFAULT now(),
  updated_at                timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER tenant_settings_updated_at BEFORE UPDATE ON tenant_settings FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE business_entities (
  id                      uuid        NOT NULL PRIMARY KEY,
  tenant_id               uuid        NOT NULL REFERENCES tenants (id),
  legal_name              text        NOT NULL CHECK (char_length(legal_name) BETWEEN 2 AND 200),
  tax_regime              text        NOT NULL CHECK (tax_regime IN ('gst_regular', 'gst_composition', 'unregistered')),
  tax_id                  text,       -- GSTIN; format validated by the service
  registration_state_code text        CHECK (registration_state_code ~ '^[0-9]{2}$'),
  address                 jsonb       NOT NULL DEFAULT '{}',
  is_default              boolean     NOT NULL DEFAULT false,
  archived_at             timestamptz,
  created_at              timestamptz NOT NULL DEFAULT now(),
  updated_at              timestamptz NOT NULL DEFAULT now(),
  version                 integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  CONSTRAINT business_entities_tax_id_ck CHECK (
    (tax_regime = 'unregistered' AND tax_id IS NULL) OR
    (tax_regime <> 'unregistered' AND tax_id IS NOT NULL AND registration_state_code IS NOT NULL))
);
CREATE UNIQUE INDEX business_entities_tax_id_uq ON business_entities (tenant_id, tax_id) WHERE tax_id IS NOT NULL;
CREATE UNIQUE INDEX business_entities_default_uq ON business_entities (tenant_id) WHERE is_default AND archived_at IS NULL;
CREATE TRIGGER business_entities_updated_at BEFORE UPDATE ON business_entities FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE branches (
  id                 uuid        NOT NULL PRIMARY KEY,
  tenant_id          uuid        NOT NULL REFERENCES tenants (id),
  business_entity_id uuid        NOT NULL,
  name               text        NOT NULL CHECK (char_length(name) BETWEEN 2 AND 120),
  code               text        NOT NULL CHECK (code ~ '^[A-Z0-9-]{2,12}$'),
  address            jsonb       NOT NULL DEFAULT '{}',
  state_code         text        CHECK (state_code ~ '^[0-9]{2}$'),
  timezone           text        NOT NULL DEFAULT 'Asia/Kolkata',
  phone              text        CHECK (phone ~ '^\+?[0-9]{7,15}$'),
  status             text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
  is_default         boolean     NOT NULL DEFAULT false,
  archived_at        timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now(),
  version            integer     NOT NULL DEFAULT 1,
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, code),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id)
);
CREATE UNIQUE INDEX branches_default_uq ON branches (tenant_id) WHERE is_default AND archived_at IS NULL;
CREATE TRIGGER branches_updated_at BEFORE UPDATE ON branches FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─────────────────────────── Access control ─────────────────────────────

-- Catalogue synced from code (internal/permissions) by `migrate up`.
CREATE TABLE permissions (
  key            text    PRIMARY KEY CHECK (key ~ '^[a-z_]+\.[a-z_]+\.[a-z_]+$'),
  module         text    NOT NULL,
  description    text    NOT NULL,
  branch_scoped  boolean NOT NULL,
  sensitive      boolean NOT NULL DEFAULT false
);

CREATE TABLE roles (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  key         text        NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{1,39}$'),
  name        text        NOT NULL CHECK (char_length(name) BETWEEN 2 AND 60),
  description text        NOT NULL DEFAULT '',
  is_system   boolean     NOT NULL DEFAULT false,   -- cloned from a template
  is_owner    boolean     NOT NULL DEFAULT false,   -- grants everything; not editable
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, key)
);
CREATE UNIQUE INDEX roles_owner_uq ON roles (tenant_id) WHERE is_owner;
CREATE TRIGGER roles_updated_at BEFORE UPDATE ON roles FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE role_permissions (
  tenant_id      uuid NOT NULL,
  role_id        uuid NOT NULL,
  permission_key text NOT NULL REFERENCES permissions (key) ON DELETE CASCADE,
  PRIMARY KEY (tenant_id, role_id, permission_key),
  FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE memberships (
  id             uuid        NOT NULL PRIMARY KEY,
  tenant_id      uuid        NOT NULL REFERENCES tenants (id),
  user_id        uuid        NOT NULL REFERENCES users (id),
  status         text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'removed')),
  all_branches   boolean     NOT NULL DEFAULT false,
  perms_version  integer     NOT NULL DEFAULT 1,   -- bumped on any access change (doc 07)
  joined_at      timestamptz NOT NULL DEFAULT now(),
  last_active_at timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, user_id)
);
CREATE INDEX memberships_user_idx ON memberships (user_id);
CREATE TRIGGER memberships_updated_at BEFORE UPDATE ON memberships FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE membership_roles (
  tenant_id     uuid NOT NULL,
  membership_id uuid NOT NULL,
  role_id       uuid NOT NULL,
  PRIMARY KEY (tenant_id, membership_id, role_id),
  FOREIGN KEY (tenant_id, membership_id) REFERENCES memberships (tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE membership_branches (
  tenant_id     uuid NOT NULL,
  membership_id uuid NOT NULL,
  branch_id     uuid NOT NULL,
  PRIMARY KEY (tenant_id, membership_id, branch_id),
  FOREIGN KEY (tenant_id, membership_id) REFERENCES memberships (tenant_id, id) ON DELETE CASCADE,
  FOREIGN KEY (tenant_id, branch_id) REFERENCES branches (tenant_id, id) ON DELETE CASCADE
);

-- ─────────────────────────────── Sessions ────────────────────────────────

CREATE TABLE sessions (
  id                uuid        PRIMARY KEY,
  user_id           uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  current_tenant_id uuid        REFERENCES tenants (id),
  user_agent        text,
  ip                inet,
  created_at        timestamptz NOT NULL DEFAULT now(),
  last_seen_at      timestamptz NOT NULL DEFAULT now(),
  absolute_expires_at timestamptz NOT NULL,
  revoked_at        timestamptz,
  revoked_reason    text CHECK (revoked_reason IN ('logout', 'user_revoked', 'password_changed', 'refresh_reuse', 'admin'))
);
CREATE INDEX sessions_user_idx ON sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE refresh_tokens (
  id          uuid        PRIMARY KEY,
  session_id  uuid        NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
  token_hash  bytea       NOT NULL UNIQUE,
  expires_at  timestamptz NOT NULL,
  used_at     timestamptz,           -- set when rotated; presenting it again = reuse
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX refresh_tokens_session_idx ON refresh_tokens (session_id);

-- ───────────────────────────── Preferences ──────────────────────────────

CREATE TABLE user_preferences (
  user_id     uuid        PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  theme       text        NOT NULL DEFAULT 'system' CHECK (theme IN ('light', 'dark', 'system')),
  language    text        NOT NULL DEFAULT 'en' CHECK (language ~ '^[a-z]{2}(-[A-Z]{2})?$'),
  date_format text,
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER user_preferences_updated_at BEFORE UPDATE ON user_preferences FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ──────────────────────── Number series (schema) ────────────────────────

CREATE TABLE financial_years (
  id         uuid        NOT NULL PRIMARY KEY,
  tenant_id  uuid        NOT NULL REFERENCES tenants (id),
  name       text        NOT NULL,
  start_date date        NOT NULL,
  end_date   date        NOT NULL CHECK (end_date > start_date),
  status     text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closing', 'closed')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, name),
  CONSTRAINT financial_years_no_overlap EXCLUDE USING gist (tenant_id WITH =, daterange(start_date, end_date, '[]') WITH &&)
);

CREATE TABLE number_series (
  id                 uuid    NOT NULL PRIMARY KEY,
  tenant_id          uuid    NOT NULL REFERENCES tenants (id),
  business_entity_id uuid    NOT NULL,
  doc_kind           text    NOT NULL CHECK (doc_kind IN ('tax_invoice', 'bill_of_supply', 'credit_note',
                              'payment_receipt', 'order', 'quotation', 'stock_document', 'dispatch')),
  fy_id              uuid    NOT NULL,
  prefix             text    NOT NULL DEFAULT '' CHECK (char_length(prefix) <= 16),
  next_value         bigint  NOT NULL DEFAULT 1 CHECK (next_value >= 1),
  padding            smallint NOT NULL DEFAULT 5 CHECK (padding BETWEEN 1 AND 12),
  UNIQUE (tenant_id, id),
  UNIQUE (tenant_id, business_entity_id, doc_kind, fy_id),
  FOREIGN KEY (tenant_id, business_entity_id) REFERENCES business_entities (tenant_id, id),
  FOREIGN KEY (tenant_id, fy_id) REFERENCES financial_years (tenant_id, id)
);

-- ───────────────────────── Row-level security ──────────────────────────

-- Tenants: a session sees its current tenant and tenants the user belongs to.
-- memberships_of_current_user() reads memberships under its own policy, which
-- always allows a user's own rows, so there is no recursion and no need for
-- SECURITY DEFINER.
CREATE FUNCTION memberships_of_current_user() RETURNS SETOF uuid
  LANGUAGE sql STABLE
  AS $$ SELECT tenant_id FROM memberships WHERE user_id = app_current_user() AND status = 'active' $$;
REVOKE ALL ON FUNCTION memberships_of_current_user() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION memberships_of_current_user() TO nexus_app;

ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenants FORCE ROW LEVEL SECURITY;
CREATE POLICY tenants_visible ON tenants
  USING (id = app_current_tenant() OR id IN (SELECT memberships_of_current_user()))
  WITH CHECK (id = app_current_tenant());

-- Memberships: rows of the current tenant, plus the user's own rows in any
-- tenant (needed to list "my organisations" and to switch tenants).
ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;
ALTER TABLE memberships FORCE ROW LEVEL SECURITY;
CREATE POLICY memberships_visible ON memberships
  USING (tenant_id = app_current_tenant() OR user_id = app_current_user())
  WITH CHECK (tenant_id = app_current_tenant());

-- Plain tenant isolation for every other tenant-owned table.
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['tenant_settings', 'business_entities', 'branches', 'roles', 'role_permissions',
                           'membership_roles', 'membership_branches', 'financial_years', 'number_series']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

-- ─────────────────────────────── Grants ────────────────────────────────

GRANT SELECT, INSERT, UPDATE ON users, pending_registrations, tenants, tenant_settings,
  business_entities, branches, roles, memberships, user_preferences, financial_years, number_series TO nexus_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON otp_codes, sessions, refresh_tokens, role_permissions,
  membership_roles, membership_branches TO nexus_app;
GRANT SELECT ON permissions TO nexus_app, nexus_platform;
-- Maintenance jobs (scheduler/worker) purge expired auth rows.
GRANT SELECT, DELETE ON pending_registrations, otp_codes, refresh_tokens, sessions TO nexus_platform;
GRANT SELECT, DELETE ON idempotency_keys TO nexus_platform;
