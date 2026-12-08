REVOKE DELETE ON roles FROM nexus_app;
DROP TABLE IF EXISTS invitation_tokens;
DROP TABLE IF EXISTS invitations;
ALTER TABLE roles DROP COLUMN IF EXISTS version;
