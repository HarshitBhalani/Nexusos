-- Keep the newest row per token before restoring global uniqueness.
DELETE FROM notification_devices d
  USING notification_devices newer
  WHERE newer.fcm_token = d.fcm_token AND newer.last_seen_at > d.last_seen_at;
DROP INDEX notification_devices_tenant_token_uidx;
CREATE UNIQUE INDEX notification_devices_token_uidx
  ON notification_devices (fcm_token);
