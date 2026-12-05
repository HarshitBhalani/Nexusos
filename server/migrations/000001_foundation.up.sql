-- 000001 Foundation: extensions, access roles, helper functions and the
-- cross-cutting tables used by every module (outbox, audit, idempotency).
-- Runs as the schema owner (nexus_owner). Application processes connect as
-- login roles that are members of nexus_app / nexus_platform.

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gist; -- EXCLUDE constraints on (uuid, daterange)

-- Group roles (NOLOGIN). Login roles are created by infrastructure and granted
-- membership; see deploy/postgres/init for the local setup.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'nexus_app') THEN
    CREATE ROLE nexus_app NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'nexus_platform') THEN
    CREATE ROLE nexus_platform NOLOGIN;
  END IF;
END
$$;

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO nexus_app, nexus_platform;
GRANT SELECT ON schema_migrations TO nexus_app, nexus_platform;

-- Tenant/user context set per transaction by TxManager.WithTenantTx.
-- NULLIF matters: after a SET LOCAL ends, current_setting returns '' (not
-- NULL) for the rest of the session, and ''::uuid would raise an error.
CREATE FUNCTION app_current_tenant() RETURNS uuid
  LANGUAGE sql STABLE
  AS $$ SELECT NULLIF(current_setting('app.tenant_id', true), '')::uuid $$;

CREATE FUNCTION app_current_user() RETURNS uuid
  LANGUAGE sql STABLE
  AS $$ SELECT NULLIF(current_setting('app.user_id', true), '')::uuid $$;

CREATE FUNCTION set_updated_at() RETURNS trigger
  LANGUAGE plpgsql
  AS $$ BEGIN NEW.updated_at := now(); RETURN NEW; END $$;

GRANT EXECUTE ON FUNCTION app_current_tenant(), app_current_user() TO nexus_app, nexus_platform;

-- Transactional outbox: written in the same transaction as the business
-- change, relayed to queues/pub-sub by the scheduler.
CREATE TABLE outbox_events (
  id             uuid        PRIMARY KEY,
  tenant_id      uuid,
  event_type     text        NOT NULL CHECK (event_type ~ '^[a-z][a-z_]*\.[a-z][a-z_]*$'),
  aggregate_type text        NOT NULL,
  aggregate_id   uuid        NOT NULL,
  payload        jsonb       NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  published_at   timestamptz,
  attempts       integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  last_error     text
);
CREATE INDEX outbox_events_unpublished_idx ON outbox_events (created_at) WHERE published_at IS NULL;

GRANT SELECT, INSERT ON outbox_events TO nexus_app;
GRANT SELECT, UPDATE ON outbox_events TO nexus_platform;

-- Append-only audit log, partitioned by month. The app roles get SELECT and
-- INSERT only: no UPDATE or DELETE.
CREATE TABLE audit_logs (
  id          uuid        NOT NULL,
  tenant_id   uuid,
  actor_type  text        NOT NULL CHECK (actor_type IN ('user', 'platform_admin', 'platform_support', 'system')),
  actor_id    uuid,
  action      text        NOT NULL,
  entity_type text        NOT NULL,
  entity_id   uuid,
  before      jsonb,
  after       jsonb,
  reason      text,
  request_id  text,
  ip          inet,
  user_agent  text,
  occurred_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (id, occurred_at)
) PARTITION BY RANGE (occurred_at);

-- Safety net only; monthly partitions are created ahead of time so this
-- stays empty (a non-empty default blocks creating overlapping partitions).
CREATE TABLE audit_logs_default PARTITION OF audit_logs DEFAULT;

CREATE INDEX audit_logs_entity_idx ON audit_logs (tenant_id, entity_type, entity_id, occurred_at DESC);
CREATE INDEX audit_logs_actor_idx  ON audit_logs (tenant_id, actor_id, occurred_at DESC);

-- Creates monthly partitions from the current month up to months_ahead.
-- SECURITY DEFINER so the scheduler (nexus_platform) can call it without DDL
-- rights. Idempotent.
CREATE FUNCTION audit_logs_ensure_partitions(months_ahead integer) RETURNS integer
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = public
  AS $$
DECLARE
  m       date := date_trunc('month', now())::date;
  created integer := 0;
  pname   text;
BEGIN
  IF months_ahead < 0 OR months_ahead > 24 THEN
    RAISE EXCEPTION 'months_ahead must be between 0 and 24';
  END IF;
  FOR i IN 0..months_ahead LOOP
    pname := format('audit_logs_%s', to_char(m, 'YYYY_MM'));
    IF to_regclass(pname) IS NULL THEN
      EXECUTE format('CREATE TABLE %I PARTITION OF audit_logs FOR VALUES FROM (%L) TO (%L)',
                     pname, m, (m + interval '1 month')::date);
      created := created + 1;
    END IF;
    m := (m + interval '1 month')::date;
  END LOOP;
  RETURN created;
END
$$;
REVOKE ALL ON FUNCTION audit_logs_ensure_partitions(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION audit_logs_ensure_partitions(integer) TO nexus_platform;

SELECT audit_logs_ensure_partitions(3);

GRANT SELECT, INSERT ON audit_logs TO nexus_app, nexus_platform;

-- Idempotency keys for critical POST endpoints (doc 02 §3).
CREATE TABLE idempotency_keys (
  id              uuid        PRIMARY KEY,
  tenant_id       uuid,
  user_id         uuid,
  idem_key        text        NOT NULL CHECK (char_length(idem_key) BETWEEN 8 AND 128),
  route           text        NOT NULL,
  request_hash    bytea       NOT NULL,
  status          text        NOT NULL CHECK (status IN ('in_progress', 'completed')),
  response_status integer,
  response_body   bytea,
  created_at      timestamptz NOT NULL DEFAULT now(),
  expires_at      timestamptz NOT NULL,
  CONSTRAINT idempotency_keys_scope_uq UNIQUE NULLS NOT DISTINCT (tenant_id, user_id, idem_key),
  CONSTRAINT idempotency_keys_completed_ck CHECK (status = 'in_progress' OR response_status IS NOT NULL)
);
CREATE INDEX idempotency_keys_expires_idx ON idempotency_keys (expires_at);

GRANT SELECT, INSERT, UPDATE, DELETE ON idempotency_keys TO nexus_app;
