-- A platform admin could update their own support grant row (the policy's
-- platform branch covered every command), so in SQL they could approve
-- themselves. The platform side now only reads its grants and files new
-- requests; every decision is made in the tenant's scope, never by the
-- requester.
DROP POLICY support_access_isolation ON support_access_grants;

CREATE POLICY tenant_isolation ON support_access_grants
  USING (app_current_tenant() IS NOT NULL AND tenant_id = app_current_tenant())
  WITH CHECK (app_current_tenant() IS NOT NULL AND tenant_id = app_current_tenant());
CREATE POLICY platform_requester_read ON support_access_grants FOR SELECT
  USING (platform_user_id = app_current_user() AND app_is_platform_admin());
CREATE POLICY platform_requester_request ON support_access_grants FOR INSERT
  WITH CHECK (platform_user_id = app_current_user() AND app_is_platform_admin()
              AND status = 'requested' AND approved_by IS NULL);

ALTER TABLE support_access_grants
  ADD CONSTRAINT support_access_grants_not_self_approved
  CHECK (approved_by IS DISTINCT FROM platform_user_id);
