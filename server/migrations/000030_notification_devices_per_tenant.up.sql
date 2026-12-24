-- A push token belongs to a device, and one person can be signed in to more
-- than one tenant on it. Uniqueness is per tenant: a global unique index made
-- the upsert hit another tenant's row, which row-level security refuses.
DROP INDEX notification_devices_token_uidx;
CREATE UNIQUE INDEX notification_devices_tenant_token_uidx
  ON notification_devices (tenant_id, fcm_token);
