import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Form, Modal, Typography } from 'antd';
import { applyServerFieldErrors } from '@/components/forms/formErrors';
import { useMyPermissions } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { branchesQueryKey, rolesQueryKey, tenantApi } from '@/services/tenant/tenantApi';
import { teamApi, teamKeys, type Member } from '../api/teamApi';
import { describeTeamError } from '../model/teamErrors';
import { ACCESS_FIELDS, type AccessFormValues } from '../model/access';
import { AccessFields } from './AccessFields';

/** Change a member's roles and branches (PATCH /team/members/:id). */
export function MemberAccessModal({ member, onClose }: { member: Member; onClose: () => void }) {
  const [form] = Form.useForm<AccessFormValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const me = useMyPermissions().data;
  const roles = useQuery({ queryKey: rolesQueryKey, queryFn: tenantApi.roles });
  const branches = useQuery({ queryKey: branchesQueryKey, queryFn: tenantApi.branches });

  const save = useMutation({
    mutationFn: (values: AccessFormValues) =>
      teamApi.updateMemberAccess(member.membership_id, {
        role_ids: values.role_ids,
        all_branches: values.all_branches,
        branch_ids: values.all_branches ? [] : (values.branch_ids ?? []),
        version: member.version,
      }),
    onSuccess: async () => {
      void message.success(`Access updated for ${member.user.name}. They'll see it right away.`);
      await queryClient.invalidateQueries({ queryKey: teamKeys.all });
      onClose();
    },
    onError: async (error) => {
      if (toApiError(error).code === 'VERSION_CONFLICT') {
        void message.warning(describeTeamError(error));
        await queryClient.invalidateQueries({ queryKey: teamKeys.all });
        onClose();
        return;
      }
      applyServerFieldErrors(form, error, [...ACCESS_FIELDS]);
    },
  });

  const code = save.isError ? toApiError(save.error).code : null;

  return (
    <Modal
      open
      title={`Access for ${member.user.name}`}
      okText="Save access"
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Typography.Paragraph type="secondary">{member.user.email}</Typography.Paragraph>
      <Form<AccessFormValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={save.isPending}
        initialValues={{
          role_ids: member.roles.map((role) => role.id),
          all_branches: member.all_branches,
          branch_ids: member.branch_ids,
        }}
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <AccessFields
          roles={roles.data}
          branches={branches.data}
          me={me}
          rolesLoading={roles.isPending}
          branchesLoading={branches.isPending}
        />
        <FormAlert
          message={
            code !== null && code !== 'VALIDATION_FAILED' && code !== 'VERSION_CONFLICT'
              ? describeTeamError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}
