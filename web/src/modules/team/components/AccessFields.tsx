import { Form, Select, Switch } from 'antd';
import type { MyPermissions } from '@/services/auth/schemas';
import type { Branch, Role } from '@/services/tenant/tenantApi';
import { canGrantRole, type AccessFormValues } from '../model/access';

/**
 * Roles, all-branches switch and branch picker. Roles the user can't hand out are listed but
 * disabled, so it's clear why they can't be chosen.
 */
export function AccessFields({
  roles,
  branches,
  me,
  rolesLoading,
  branchesLoading,
}: {
  roles: Role[] | undefined;
  branches: Branch[] | undefined;
  me: MyPermissions | undefined;
  rolesLoading: boolean;
  branchesLoading: boolean;
}) {
  const form = Form.useFormInstance<AccessFormValues>();
  const allBranches = Form.useWatch('all_branches', form) as boolean | undefined;
  const branchLimited = me !== undefined && !me.is_owner && !me.all_branches;

  return (
    <>
      <Form.Item
        label="Roles"
        name="role_ids"
        required
        rules={[{ required: true, type: 'array', min: 1, message: 'Choose at least one role.' }]}
      >
        <Select
          mode="multiple"
          loading={rolesLoading}
          showSearch={{ optionFilterProp: 'label' }}
          options={(roles ?? []).map((role) => {
            const allowed = canGrantRole(role, me);
            return {
              value: role.id,
              label: allowed ? role.name : `${role.name} (beyond your access)`,
              disabled: !allowed,
            };
          })}
        />
      </Form.Item>
      <Form.Item
        label="All branches"
        name="all_branches"
        valuePropName="checked"
        extra={
          branchLimited
            ? 'You can only give access to the branches you work in.'
            : 'Includes branches added later.'
        }
      >
        <Switch disabled={branchLimited} />
      </Form.Item>
      {allBranches === false && (
        <Form.Item
          label="Branches"
          name="branch_ids"
          required
          rules={[
            { required: true, type: 'array', min: 1, message: 'Choose at least one branch.' },
          ]}
        >
          <Select
            mode="multiple"
            loading={branchesLoading}
            showSearch={{ optionFilterProp: 'label' }}
            options={(branches ?? []).map((branch) => ({
              value: branch.id,
              label: `${branch.name} (${branch.code})`,
              disabled: me !== undefined && !me.all_branches && !me.branch_ids.includes(branch.id),
            }))}
          />
        </Form.Item>
      )}
    </>
  );
}
