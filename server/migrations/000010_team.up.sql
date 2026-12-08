-- Team management (doc 07): invitations, custom roles.

-- Optimistic locking for role edits.
ALTER TABLE roles ADD COLUMN version integer NOT NULL DEFAULT 1;

-- An invitation carries the access the new member will get. Role and branch
-- IDs are arrays (no FKs): the service validates them on create and filters
-- out branches archived before acceptance; roles in use by a pending
-- invitation cannot be deleted.
CREATE TABLE invitations (
  id            uuid        NOT NULL PRIMARY KEY,
  tenant_id     uuid        NOT NULL REFERENCES tenants (id),
  email         citext      NOT NULL CHECK (char_length(email) BETWEEN 3 AND 254),
  role_ids      uuid[]      NOT NULL CHECK (cardinality(role_ids) BETWEEN 1 AND 20),
  all_branches  boolean     NOT NULL DEFAULT false,
  branch_ids    uuid[]      NOT NULL DEFAULT '{}' CHECK (cardinality(branch_ids) <= 500),
  -- 'expired' is written lazily (when a new invitation replaces an expired
  -- one); readers treat pending past expires_at as expired.
  status        text        NOT NULL DEFAULT 'pending'
                            CHECK (status IN ('pending', 'accepted', 'revoked', 'expired')),
  expires_at    timestamptz NOT NULL,
  invited_by    uuid        NOT NULL REFERENCES users (id),
  send_count    integer     NOT NULL DEFAULT 1 CHECK (send_count >= 1),
  last_sent_at  timestamptz NOT NULL DEFAULT now(),
  accepted_by   uuid        REFERENCES users (id),
  accepted_at   timestamptz,
  revoked_by    uuid        REFERENCES users (id),
  revoked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tenant_id, id)
);
CREATE UNIQUE INDEX invitations_pending_uq ON invitations (tenant_id, email) WHERE status = 'pending';
CREATE INDEX invitations_tenant_created_idx ON invitations (tenant_id, created_at DESC);
CREATE TRIGGER invitations_updated_at BEFORE UPDATE ON invitations
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE invitations FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invitations
  USING (tenant_id = app_current_tenant()) WITH CHECK (tenant_id = app_current_tenant());

-- Token lookup. The invitee has no tenant scope yet, so this small table has
-- no RLS: it maps the SHA-256 of the emailed token to its tenant, and holds
-- nothing else. Only the hash is stored; resending rotates the token.
CREATE TABLE invitation_tokens (
  token_hash    bytea       PRIMARY KEY CHECK (octet_length(token_hash) = 32),
  tenant_id     uuid        NOT NULL,
  invitation_id uuid        NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (tenant_id, invitation_id) REFERENCES invitations (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX invitation_tokens_invitation_idx ON invitation_tokens (invitation_id);

GRANT SELECT, INSERT, UPDATE ON invitations TO nexus_app;
GRANT SELECT, INSERT, DELETE ON invitation_tokens TO nexus_app;
-- Custom roles can be deleted (role_permissions and membership_roles cascade).
GRANT DELETE ON roles TO nexus_app;
