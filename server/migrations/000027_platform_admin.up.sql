-- Phase 10A: Platform admin suspension metadata, time-boxed support access
-- grants (Decision A13), and metadata-only platform helpers.

ALTER TABLE tenants
  ADD COLUMN suspended_at     timestamptz,
  ADD COLUMN suspended_reason text CHECK (suspended_reason IS NULL OR char_length(suspended_reason) BETWEEN 5 AND 500),
  ADD COLUMN suspended_by     uuid REFERENCES users (id);

CREATE FUNCTION app_is_platform_admin() RETURNS boolean
  LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public
  AS $$
    SELECT EXISTS (
      SELECT 1 FROM users
      WHERE id = app_current_user() AND is_platform_admin = true AND status = 'active'
    )
  $$;
REVOKE ALL ON FUNCTION app_is_platform_admin() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_is_platform_admin() TO nexus_app, nexus_platform;

-- Platform admins can inspect tenant directory rows and suspend/resume tenants.
-- They NEVER receive blanket access to tenant business tables (orders, invoices,
-- customers, ledger, etc.): business reads require an approved support grant.
CREATE POLICY tenants_platform_admin_select ON tenants
  FOR SELECT USING (app_is_platform_admin());
CREATE POLICY tenants_platform_admin_update ON tenants
  FOR UPDATE USING (app_is_platform_admin())
  WITH CHECK (app_is_platform_admin());

-- Allow the schema owner (inside SECURITY DEFINER summary functions below) to
-- aggregate branch/member/onboarding counts without exposing row-level business
-- tables or onboarding draft JSONB payloads to nexus_app.
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['branches', 'memberships', 'onboarding_progress', 'onboarding_steps']
  LOOP
    EXECUTE format('CREATE POLICY platform_summary_owner_select ON %I FOR SELECT TO %I USING (true)', t, current_user);
  END LOOP;
END
$$;

CREATE TABLE support_access_grants (
  id               uuid        PRIMARY KEY,
  tenant_id        uuid        NOT NULL REFERENCES tenants (id),
  platform_user_id uuid        NOT NULL REFERENCES users (id),
  reason           text        NOT NULL CHECK (char_length(reason) BETWEEN 5 AND 500),
  scope            text        NOT NULL DEFAULT 'read' CHECK (scope IN ('read', 'write')),
  duration_hours   integer     NOT NULL DEFAULT 4 CHECK (duration_hours BETWEEN 1 AND 24),
  status           text        NOT NULL DEFAULT 'requested'
                               CHECK (status IN ('requested', 'approved', 'rejected', 'revoked')),
  requested_at     timestamptz NOT NULL DEFAULT now(),
  approved_by      uuid        REFERENCES users (id),
  approved_at      timestamptz,
  expires_at       timestamptz,
  revoked_by       uuid        REFERENCES users (id),
  revoked_at       timestamptz,
  decision_note    text        CHECK (decision_note IS NULL OR char_length(decision_note) <= 500),
  version          integer     NOT NULL DEFAULT 1,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT support_access_approved_ck CHECK (
    (status = 'approved' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND expires_at IS NOT NULL)
    OR status IN ('requested', 'rejected', 'revoked')
  ),
  CONSTRAINT support_access_revoked_ck CHECK (
    (status = 'revoked' AND revoked_by IS NOT NULL AND revoked_at IS NOT NULL)
    OR status <> 'revoked'
  )
);

CREATE UNIQUE INDEX support_access_pending_uq
  ON support_access_grants (tenant_id, platform_user_id)
  WHERE status = 'requested';
CREATE INDEX support_access_tenant_idx
  ON support_access_grants (tenant_id, requested_at DESC);
CREATE INDEX support_access_platform_user_idx
  ON support_access_grants (platform_user_id, requested_at DESC);

CREATE TRIGGER support_access_grants_updated_at
  BEFORE UPDATE ON support_access_grants
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE support_access_grants ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_access_grants FORCE ROW LEVEL SECURITY;
CREATE POLICY support_access_isolation ON support_access_grants
  USING (
    (app_current_tenant() IS NOT NULL AND tenant_id = app_current_tenant())
    OR (platform_user_id = app_current_user() AND app_is_platform_admin())
  )
  WITH CHECK (
    (app_current_tenant() IS NOT NULL AND tenant_id = app_current_tenant())
    OR (platform_user_id = app_current_user() AND app_is_platform_admin())
  );

GRANT SELECT, INSERT, UPDATE ON support_access_grants TO nexus_app;

-- Metadata-only tenant stats (branch/member counts + onboarding milestones).
CREATE FUNCTION platform_tenant_stats(p_tenant_ids uuid[])
  RETURNS TABLE (
    tenant_id               uuid,
    branch_count            bigint,
    active_member_count     bigint,
    onboarding_started_at   timestamptz,
    onboarding_completed_at timestamptz,
    onboarding_dismissed_at timestamptz,
    completed_steps         bigint,
    skipped_steps           bigint
  )
  LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public
AS $$
BEGIN
  IF NOT app_is_platform_admin() THEN
    RAISE EXCEPTION 'platform admin required' USING ERRCODE = '42501';
  END IF;
  RETURN QUERY
  SELECT
    t.id AS tenant_id,
    (SELECT count(*) FROM branches b WHERE b.tenant_id = t.id AND b.archived_at IS NULL) AS branch_count,
    (SELECT count(*) FROM memberships m WHERE m.tenant_id = t.id AND m.status = 'active') AS active_member_count,
    op.started_at AS onboarding_started_at,
    op.completed_at AS onboarding_completed_at,
    op.checklist_dismissed_at AS onboarding_dismissed_at,
    (SELECT count(*) FROM onboarding_steps s WHERE s.tenant_id = t.id AND s.status = 'completed') AS completed_steps,
    (SELECT count(*) FROM onboarding_steps s WHERE s.tenant_id = t.id AND s.status = 'skipped') AS skipped_steps
  FROM unnest(COALESCE(p_tenant_ids, ARRAY[]::uuid[])) AS u(id)
  JOIN tenants t ON t.id = u.id
  LEFT JOIN onboarding_progress op ON op.tenant_id = t.id;
END
$$;
REVOKE ALL ON FUNCTION platform_tenant_stats(uuid[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform_tenant_stats(uuid[]) TO nexus_app;

-- Step-status-only onboarding breakdown (never returns onboarding_steps.data drafts).
CREATE FUNCTION platform_onboarding_steps(p_tenant_id uuid)
  RETURNS TABLE (
    step_key     text,
    status       text,
    completed_at timestamptz
  )
  LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public
AS $$
BEGIN
  IF NOT app_is_platform_admin() THEN
    RAISE EXCEPTION 'platform admin required' USING ERRCODE = '42501';
  END IF;
  RETURN QUERY
  SELECT s.step_key, s.status, s.completed_at
  FROM onboarding_steps s
  WHERE s.tenant_id = p_tenant_id
  ORDER BY s.step_key;
END
$$;
REVOKE ALL ON FUNCTION platform_onboarding_steps(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform_onboarding_steps(uuid) TO nexus_app;

-- Membership UUIDs for immediate Redis cache invalidation when suspending/resuming.
CREATE FUNCTION platform_tenant_membership_ids(p_tenant_id uuid)
  RETURNS TABLE (membership_id uuid)
  LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public
AS $$
BEGIN
  IF NOT app_is_platform_admin() THEN
    RAISE EXCEPTION 'platform admin required' USING ERRCODE = '42501';
  END IF;
  RETURN QUERY
  SELECT m.id FROM memberships m WHERE m.tenant_id = p_tenant_id;
END
$$;
REVOKE ALL ON FUNCTION platform_tenant_membership_ids(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform_tenant_membership_ids(uuid) TO nexus_app;
