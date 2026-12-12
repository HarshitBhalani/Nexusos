-- Phase 9A: in-app notifications, per-event delivery preferences, and push device tokens.

CREATE TABLE notifications (
  id          uuid        NOT NULL PRIMARY KEY,
  tenant_id   uuid        NOT NULL REFERENCES tenants (id),
  user_id     uuid        NOT NULL REFERENCES users (id),
  seq         bigserial   NOT NULL,
  type        text        NOT NULL CHECK (char_length(type) BETWEEN 1 AND 80),
  severity    text        NOT NULL DEFAULT 'info' CHECK (severity IN ('info', 'success', 'warning', 'error')),
  title       text        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
  body        text        NOT NULL DEFAULT '' CHECK (char_length(body) <= 1000),
  entity_type text        NOT NULL DEFAULT '' CHECK (char_length(entity_type) <= 40),
  entity_id   uuid,
  link        text        NOT NULL DEFAULT '' CHECK (char_length(link) <= 300),
  dedupe_key  text        CHECK (char_length(dedupe_key) <= 160),
  read_at     timestamptz,
  archived_at timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX notifications_dedupe_uidx
  ON notifications (tenant_id, user_id, dedupe_key)
  WHERE dedupe_key IS NOT NULL;
CREATE INDEX notifications_stream_ix
  ON notifications (tenant_id, user_id, seq);
CREATE INDEX notifications_inbox_ix
  ON notifications (tenant_id, user_id, archived_at, read_at, seq DESC);

CREATE TABLE notification_preferences (
  tenant_id  uuid        NOT NULL REFERENCES tenants (id),
  user_id    uuid        NOT NULL REFERENCES users (id),
  event_type text        NOT NULL CHECK (char_length(event_type) BETWEEN 1 AND 80),
  in_app     boolean     NOT NULL DEFAULT true,
  push       boolean     NOT NULL DEFAULT true,
  email      boolean     NOT NULL DEFAULT false,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant_id, user_id, event_type)
);

CREATE TABLE notification_devices (
  id           uuid        NOT NULL PRIMARY KEY,
  tenant_id    uuid        NOT NULL REFERENCES tenants (id),
  user_id      uuid        NOT NULL REFERENCES users (id),
  fcm_token    text        NOT NULL CHECK (char_length(fcm_token) BETWEEN 10 AND 512),
  platform     text        NOT NULL CHECK (platform IN ('web', 'android', 'ios')),
  device_name  text        NOT NULL DEFAULT '' CHECK (char_length(device_name) <= 120),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  revoked_at   timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX notification_devices_token_uidx
  ON notification_devices (fcm_token);
CREATE INDEX notification_devices_user_ix
  ON notification_devices (tenant_id, user_id)
  WHERE revoked_at IS NULL;

DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['notifications', 'notification_preferences', 'notification_devices'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = app_current_tenant()) '
                   'WITH CHECK (tenant_id = app_current_tenant())', t);
  END LOOP;
END
$$;

GRANT SELECT, INSERT, UPDATE ON notifications TO nexus_app;
GRANT USAGE, SELECT ON SEQUENCE notifications_seq_seq TO nexus_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON notification_preferences TO nexus_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON notification_devices TO nexus_app;
