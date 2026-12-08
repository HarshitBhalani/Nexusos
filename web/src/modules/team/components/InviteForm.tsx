import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Form, Input } from 'antd';
import { applyServerFieldErrors, zodRule } from '@/components/forms/formErrors';
import { useMyPermissions } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { emailRule } from '@/services/auth/validation';
import { branchesQueryKey, rolesQueryKey, tenantApi } from '@/services/tenant/tenantApi';
import { teamApi, teamKeys } from '../api/teamApi';
import { describeTeamError } from '../model/teamErrors';
import { ACCESS_FIELDS, type AccessFormValues } from '../model/access';
import { AccessFields } from './AccessFields';

interface InviteValues extends AccessFormValues {
  email: string;
}

/** Problems that belong to the email field rather than the whole form. */
const EMAIL_CODES = new Set(['ALREADY_MEMBER', 'INVITATION_EXISTS']);

/** Invite someone by email with roles and branches (POST /team/invitations). */
export function InviteForm({ onInvited }: { onInvited?: () => void }) {
  const [form] = Form.useForm<InviteValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const me = useMyPermissions().data;
  const roles = useQuery({ queryKey: rolesQueryKey, queryFn: tenantApi.roles });
  const branches = useQuery({ queryKey: branchesQueryKey, queryFn: tenantApi.branches });

  const invite = useMutation({
    mutationFn: (values: InviteValues) =>
      teamApi.invite({
        email: values.email.trim(),
        role_ids: values.role_ids,
        all_branches: values.all_branches,
        branch_ids: values.all_branches ? [] : (values.branch_ids ?? []),
      }),
    onSuccess: async (invitation) => {
      void message.success(`Invitation sent to ${invitation.email}.`);
      form.resetFields(['email']);
      await queryClient.invalidateQueries({ queryKey: teamKeys.all });
      onInvited?.();
    },
    onError: (error) => {
      if (EMAIL_CODES.has(toApiError(error).code)) {
        form.setFields([{ name: 'email', errors: [describeTeamError(error)] }]);
        return;
      }
      applyServerFieldErrors(form, error, ['email', ...ACCESS_FIELDS]);
    },
  });

  const code = invite.isError ? toApiError(invite.error).code : null;
  const formError =
    code !== null && !EMAIL_CODES.has(code) && code !== 'VALIDATION_FAILED'
      ? describeTeamError(invite.error)
      : null;

  return (
    <Form<InviteValues>
      form={form}
      layout="vertical"
      requiredMark="optional"
      disabled={invite.isPending}
      initialValues={{ all_branches: me?.all_branches !== false, role_ids: [] }}
      onFinish={(values) => {
        invite.mutate(values);
      }}
    >
      <Form.Item
        label="Email"
        name="email"
        required
        normalize={(value: string) => value.trim()}
        rules={[zodRule(emailRule)]}
      >
        <Input type="email" autoComplete="off" />
      </Form.Item>
      <AccessFields
        roles={roles.data}
        branches={branches.data}
        me={me}
        rolesLoading={roles.isPending}
        branchesLoading={branches.isPending}
      />
      <FormAlert message={formError} />
      <Button type="primary" htmlType="submit" loading={invite.isPending}>
        Send invitation
      </Button>
    </Form>
  );
}
