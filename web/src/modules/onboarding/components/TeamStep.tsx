import { useQuery } from '@tanstack/react-query';
import { Card, Empty, List, Space, Tag, Typography } from 'antd';
import { Can } from '@/components/access/Can';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { InviteForm, teamApi, teamKeys } from '@/modules/team';
import { StepFrame } from './StepFrame';

const INVITE_PERMISSION = 'team.invitation.manage';

function PendingInvitations() {
  const invitations = useQuery({
    queryKey: teamKeys.invitations('pending'),
    queryFn: () => teamApi.invitations('pending'),
  });
  if (invitations.isError) {
    return (
      <ApiErrorState
        error={invitations.error}
        compact
        showNavigation={false}
        onRetry={() => {
          void invitations.refetch();
        }}
      />
    );
  }
  return (
    <List
      header={<strong>Waiting to accept</strong>}
      bordered
      loading={invitations.isPending}
      locale={{ emptyText: <Empty description="No invitations sent yet." /> }}
      dataSource={invitations.data ?? []}
      renderItem={(invitation) => (
        <List.Item>
          <Space wrap>
            <span>{invitation.email}</span>
            {invitation.roles.map((role) => (
              <Tag key={role.id}>{role.name}</Tag>
            ))}
          </Space>
        </List.Item>
      )}
    />
  );
}

export function TeamStep() {
  return (
    <StepFrame stepKey="team">
      <Can
        permission={INVITE_PERMISSION}
        fallback={
          <Typography.Paragraph type="secondary">
            Your role can&apos;t invite people. Ask an owner or admin, or skip this step.
          </Typography.Paragraph>
        }
      >
        <Typography.Paragraph>
          Each person gets an email with a link to join. Their roles decide what they can do; you
          can change them later under Settings → Team.
        </Typography.Paragraph>
        <Card size="small" style={{ marginBottom: 16 }}>
          <InviteForm />
        </Card>
        <PendingInvitations />
      </Can>
    </StepFrame>
  );
}
