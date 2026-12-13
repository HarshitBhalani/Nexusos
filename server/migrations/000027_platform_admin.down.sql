DROP FUNCTION IF EXISTS platform_tenant_membership_ids(uuid);
DROP FUNCTION IF EXISTS platform_onboarding_steps(uuid);
DROP FUNCTION IF EXISTS platform_tenant_stats(uuid[]);
DROP POLICY IF EXISTS support_access_isolation ON support_access_grants;
DROP TABLE IF EXISTS support_access_grants;

DROP POLICY IF EXISTS platform_summary_owner_select ON onboarding_steps;
DROP POLICY IF EXISTS platform_summary_owner_select ON onboarding_progress;
DROP POLICY IF EXISTS platform_summary_owner_select ON memberships;
DROP POLICY IF EXISTS platform_summary_owner_select ON branches;

DROP POLICY IF EXISTS tenants_platform_admin_update ON tenants;
DROP POLICY IF EXISTS tenants_platform_admin_select ON tenants;
DROP FUNCTION IF EXISTS app_is_platform_admin();

ALTER TABLE tenants
  DROP COLUMN IF EXISTS suspended_by,
  DROP COLUMN IF EXISTS suspended_reason,
  DROP COLUMN IF EXISTS suspended_at;
