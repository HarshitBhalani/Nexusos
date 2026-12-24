-- A push token is tied to the session that registered it, so signing out
-- (or a password change that signs other sessions out) stops pushes to that
-- device. Revocation runs in the user's own scope, across tenants.
ALTER TABLE notification_devices ADD COLUMN session_id uuid REFERENCES sessions (id) ON DELETE SET NULL;
CREATE INDEX notification_devices_session_ix ON notification_devices (session_id) WHERE revoked_at IS NULL;

CREATE POLICY own_devices_read ON notification_devices FOR SELECT TO nexus_app
  USING (user_id = app_current_user());
CREATE POLICY own_devices_revoke ON notification_devices FOR UPDATE TO nexus_app
  USING (user_id = app_current_user())
  WITH CHECK (user_id = app_current_user() AND revoked_at IS NOT NULL);
