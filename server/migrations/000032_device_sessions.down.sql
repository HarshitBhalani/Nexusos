DROP POLICY IF EXISTS own_devices_revoke ON notification_devices;
DROP POLICY IF EXISTS own_devices_read ON notification_devices;
DROP INDEX IF EXISTS notification_devices_session_ix;
ALTER TABLE notification_devices DROP COLUMN IF EXISTS session_id;
