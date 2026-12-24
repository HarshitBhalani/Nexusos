ALTER TABLE support_access_grants DROP CONSTRAINT IF EXISTS support_access_grants_not_self_approved;
DROP POLICY IF EXISTS platform_requester_request ON support_access_grants;
DROP POLICY IF EXISTS platform_requester_read ON support_access_grants;
DROP POLICY IF EXISTS tenant_isolation ON support_access_grants;
CREATE POLICY support_access_isolation ON support_access_grants
  USING (
    (app_current_tenant() IS NOT NULL AND tenant_id = app_current_tenant())
    OR (platform_user_id = app_current_user() AND app_is_platform_admin())
  )
  WITH CHECK (
    (app_current_tenant() IS NOT NULL AND tenant_id = app_current_tenant())
    OR (platform_user_id = app_current_user() AND app_is_platform_admin())
  );
