import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Checkbox, Flex, Form, Input, Modal, Tag, Typography } from 'antd';
import { useMemo } from 'react';
import { z } from 'zod';
import { applyServerFieldErrors, zodRule } from '@/components/forms/formErrors';
import { useMyPermissions } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import {
  permissionCatalogueQueryKey,
  rolesQueryKey,
  tenantApi,
  type PermissionDefinition,
  type Role,
} from '@/services/tenant/tenantApi';
import { teamApi, teamKeys } from '../api/teamApi';
import { describeTeamError } from '../model/teamErrors';

interface RoleValues {
  name: string;
  description?: string;
  permissions: string[];
}

const nameRule = z
  .string({ error: 'Enter a name.' })
  .trim()
  .min(2, 'Use at least 2 characters.')
  .max(60, 'Use at most 60 characters.');
const descriptionRule = z.string().trim().max(300, 'Use at most 300 characters.').optional();

function groupByModule(catalogue: PermissionDefinition[]) {
  const groups = new Map<string, PermissionDefinition[]>();
  for (const permission of catalogue) {
    groups.set(permission.module, [...(groups.get(permission.module) ?? []), permission]);
  }
  return [...groups.entries()];
}

/**
 * Create a custom role or edit an existing one. Permissions the user doesn't hold are shown
 * but locked: you can't hand out access you don't have (the server enforces this too).
 */
export function RoleEditorModal({ role, onClose }: { role: Role | null; onClose: () => void }) {
  const [form] = Form.useForm<RoleValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const me = useMyPermissions().data;
  const catalogue = useQuery({
    queryKey: permissionCatalogueQueryKey,
    queryFn: tenantApi.permissionCatalogue,
    staleTime: 60 * 60_000,
  });
  const groups = useMemo(() => groupByModule(catalogue.data ?? []), [catalogue.data]);
  const holds = (key: string) => me !== undefined && (me.is_owner || me.permissions.includes(key));

  const save = useMutation({
    mutationFn: (values: RoleValues) => {
      const input = {
        name: values.name.trim(),
        description: values.description?.trim() ?? '',
        permissions: values.permissions,
      };
      return role === null
        ? teamApi.createRole(input)
        : teamApi.updateRole(role.id, { ...input, version: role.version });
    },
    onSuccess: async (saved) => {
      void message.success(role === null ? `Role "${saved.name}" created.` : 'Role updated.');
      await queryClient.invalidateQueries({ queryKey: rolesQueryKey });
      await queryClient.invalidateQueries({ queryKey: teamKeys.all });
      onClose();
    },
    onError: async (error) => {
      const code = toApiError(error).code;
      if (code === 'VERSION_CONFLICT') {
        void message.warning(describeTeamError(error));
        await queryClient.invalidateQueries({ queryKey: rolesQueryKey });
        onClose();
        return;
      }
      if (code === 'ROLE_NAME_TAKEN') {
        form.setFields([{ name: 'name', errors: [describeTeamError(error)] }]);
        return;
      }
      applyServerFieldErrors(form, error, ['name', 'description', 'permissions']);
    },
  });

  const code = save.isError ? toApiError(save.error).code : null;
  const formError =
    code !== null && !['VALIDATION_FAILED', 'VERSION_CONFLICT', 'ROLE_NAME_TAKEN'].includes(code)
      ? describeTeamError(save.error)
      : null;

  return (
    <Modal
      open
      title={role === null ? 'New role' : `Edit ${role.name}`}
      okText={role === null ? 'Create role' : 'Save role'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      width={720}
      destroyOnHidden
    >
      {role !== null && (
        <Typography.Paragraph type="secondary">
          Changes apply right away to everyone with this role.
        </Typography.Paragraph>
      )}
      <Form<RoleValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={save.isPending}
        initialValues={{
          name: role?.name ?? '',
          description: role?.description ?? '',
          permissions: role?.permissions ?? [],
        }}
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Form.Item label="Name" name="name" required rules={[zodRule(nameRule)]}>
          <Input />
        </Form.Item>
        <Form.Item label="Description" name="description" rules={[zodRule(descriptionRule)]}>
          <Input.TextArea autoSize={{ minRows: 1, maxRows: 3 }} />
        </Form.Item>
        <Form.Item
          label="Permissions"
          name="permissions"
          required
          rules={[
            { required: true, type: 'array', min: 1, message: 'Choose at least one permission.' },
          ]}
        >
          <Checkbox.Group style={{ display: 'block' }}>
            {groups.map(([module, permissions]) => (
              <fieldset key={module} style={{ border: 'none', padding: 0, margin: '0 0 12px' }}>
                <legend
                  style={{ fontWeight: 600, textTransform: 'capitalize', fontSize: 'inherit' }}
                >
                  {module}
                </legend>
                <Flex vertical gap={4}>
                  {permissions.map((permission) => (
                    <Checkbox
                      key={permission.key}
                      value={permission.key}
                      disabled={!holds(permission.key)}
                    >
                      {permission.description}
                      {permission.sensitive && (
                        <Tag color="orange" style={{ marginLeft: 8 }}>
                          Sensitive
                        </Tag>
                      )}
                      {!holds(permission.key) && (
                        <Typography.Text type="secondary">
                          {' '}
                          (you don&apos;t have this)
                        </Typography.Text>
                      )}
                    </Checkbox>
                  ))}
                </Flex>
              </fieldset>
            ))}
          </Checkbox.Group>
        </Form.Item>
        <FormAlert message={formError} />
      </Form>
    </Modal>
  );
}
