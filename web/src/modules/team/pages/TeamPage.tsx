import { UserAddOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Flex,
  Modal,
  Popconfirm,
  Segmented,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Can } from '@/components/access/Can';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { usePermission } from '@/hooks/usePermission';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import { branchesQueryKey, tenantApi } from '@/services/tenant/tenantApi';
import { formatDate, formatDateTime } from '@/utils/dates';
import {
  teamApi,
  teamKeys,
  type Invitation,
  type InvitationStatus,
  type Member,
  type MemberStatus,
} from '../api/teamApi';
import { InviteForm } from '../components/InviteForm';
import { MemberAccessModal } from '../components/MemberAccessModal';
import { describeBranches } from '../model/access';
import { describeTeamError } from '../model/teamErrors';

const MEMBER_MANAGE = 'team.member.manage';
const INVITE_MANAGE = 'team.invitation.manage';

const MEMBER_STATUS_COLOR: Readonly<Record<MemberStatus, string | undefined>> = {
  active: 'green',
  suspended: 'orange',
  removed: undefined,
};

const INVITATION_STATUS_COLOR: Readonly<Record<InvitationStatus, string | undefined>> = {
  pending: 'blue',
  accepted: 'green',
  revoked: undefined,
  expired: 'orange',
};

const STATUS_TEXT: Readonly<Record<MemberStatus | InvitationStatus, string>> = {
  active: 'Active',
  suspended: 'Suspended',
  removed: 'Removed',
  pending: 'Pending',
  accepted: 'Accepted',
  revoked: 'Revoked',
  expired: 'Expired',
};

/** Why a member's row has no actions, or null when it can be managed. */
function lockedReason(member: Member): string | null {
  if (member.is_you) {
    return 'You';
  }
  if (member.is_account_owner) {
    return 'Account owner';
  }
  return null;
}

/** Runs a member/invitation action and reports the result as a toast. */
function useTeamAction<T>(action: (id: string) => Promise<T>, done: string) {
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: action,
    onSuccess: async () => {
      void message.success(done);
      await queryClient.invalidateQueries({ queryKey: teamKeys.all });
    },
    onError: (error) => {
      void message.error(describeTeamError(error));
    },
  });
}

function MembersTab() {
  const [view, setView] = useState<'current' | 'removed'>('current');
  const status: MemberStatus | undefined = view === 'removed' ? 'removed' : undefined;
  const members = useQuery({
    queryKey: teamKeys.members(status),
    queryFn: () => teamApi.members(status),
  });
  const canSeeBranches = usePermission('org.branch.view');
  const branches = useQuery({
    queryKey: branchesQueryKey,
    queryFn: tenantApi.branches,
    enabled: canSeeBranches,
  });
  const canManage = usePermission(MEMBER_MANAGE);
  const [editing, setEditing] = useState<Member | null>(null);
  const suspend = useTeamAction(
    teamApi.suspend,
    'Member suspended. They are signed out of this business.',
  );
  const activate = useTeamAction(teamApi.activate, 'Member reactivated.');
  const remove = useTeamAction(teamApi.remove, 'Member removed from the team.');
  const busy = suspend.isPending || activate.isPending || remove.isPending;

  if (members.isError) {
    return (
      <ApiErrorState
        error={members.error}
        compact
        showNavigation={false}
        onRetry={() => {
          void members.refetch();
        }}
      />
    );
  }

  return (
    <>
      <Segmented<'current' | 'removed'>
        style={{ marginBottom: 16 }}
        value={view}
        onChange={(value) => {
          setView(value);
        }}
        options={[
          { value: 'current', label: 'Current team' },
          { value: 'removed', label: 'Removed' },
        ]}
      />
      <Table<Member>
        rowKey="membership_id"
        loading={members.isPending}
        dataSource={members.data}
        pagination={false}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: view === 'removed' ? 'Nobody has been removed.' : 'No members.' }}
        columns={[
          {
            title: 'Name',
            key: 'name',
            render: (_value, member) => (
              <Flex vertical>
                <Space size={4} wrap>
                  <strong>{member.user.name}</strong>
                  {member.is_you && <Tag>You</Tag>}
                  {member.is_owner && <Tag color="purple">Owner</Tag>}
                </Space>
                <Typography.Text type="secondary">{member.user.email}</Typography.Text>
              </Flex>
            ),
          },
          {
            title: 'Roles',
            key: 'roles',
            render: (_value, member) =>
              member.roles.length === 0
                ? '—'
                : member.roles.map((role) => <Tag key={role.id}>{role.name}</Tag>),
          },
          {
            title: 'Branches',
            key: 'branches',
            render: (_value, member) =>
              member.status === 'removed'
                ? '—'
                : describeBranches(member.all_branches, member.branch_ids, branches.data),
          },
          {
            title: 'Status',
            dataIndex: 'status',
            render: (value: MemberStatus) => (
              <Tag color={MEMBER_STATUS_COLOR[value]}>{STATUS_TEXT[value]}</Tag>
            ),
          },
          {
            title: 'Last active',
            dataIndex: 'last_active_at',
            render: (value: string | null) => (value === null ? 'Never' : formatDateTime(value)),
          },
          ...(canManage
            ? [
                {
                  title: <span className="nx-sr-only">Actions</span>,
                  key: 'actions',
                  render: (_value: unknown, member: Member) => {
                    const locked = lockedReason(member);
                    if (locked !== null || member.status === 'removed') {
                      return null;
                    }
                    const name = member.user.name;
                    return (
                      <Space size={4} wrap>
                        <Button
                          size="small"
                          aria-label={`Edit access for ${name}`}
                          disabled={busy}
                          onClick={() => {
                            setEditing(member);
                          }}
                        >
                          Edit access
                        </Button>
                        {member.status === 'active' ? (
                          <Popconfirm
                            title={`Suspend ${name}?`}
                            description="They can't use this business until reactivated."
                            okText="Suspend"
                            onConfirm={() => {
                              suspend.mutate(member.membership_id);
                            }}
                          >
                            <Button size="small" disabled={busy} aria-label={`Suspend ${name}`}>
                              Suspend
                            </Button>
                          </Popconfirm>
                        ) : (
                          <Button
                            size="small"
                            disabled={busy}
                            aria-label={`Reactivate ${name}`}
                            onClick={() => {
                              activate.mutate(member.membership_id);
                            }}
                          >
                            Reactivate
                          </Button>
                        )}
                        <Popconfirm
                          title={`Remove ${name} from the team?`}
                          description="Their roles are dropped. You can invite them again later."
                          okText="Remove"
                          okButtonProps={{ danger: true }}
                          onConfirm={() => {
                            remove.mutate(member.membership_id);
                          }}
                        >
                          <Button size="small" danger disabled={busy} aria-label={`Remove ${name}`}>
                            Remove
                          </Button>
                        </Popconfirm>
                      </Space>
                    );
                  },
                },
              ]
            : []),
        ]}
      />
      {editing !== null && (
        <MemberAccessModal
          member={editing}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}

function InvitationsTab() {
  const invitations = useQuery({
    queryKey: teamKeys.invitations(),
    queryFn: () => teamApi.invitations(),
  });
  const resend = useTeamAction(teamApi.resend, 'A new invitation email is on its way.');
  const revoke = useTeamAction(teamApi.revoke, 'Invitation cancelled. Its link no longer works.');
  const busy = resend.isPending || revoke.isPending;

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
    <Table<Invitation>
      rowKey="id"
      loading={invitations.isPending}
      dataSource={invitations.data}
      pagination={false}
      scroll={{ x: 'max-content' }}
      locale={{ emptyText: 'No invitations yet.' }}
      columns={[
        { title: 'Email', dataIndex: 'email' },
        {
          title: 'Roles',
          key: 'roles',
          render: (_value, invitation) =>
            invitation.roles.map((role) => <Tag key={role.id}>{role.name}</Tag>),
        },
        {
          title: 'Status',
          dataIndex: 'status',
          render: (value: InvitationStatus) => (
            <Tag color={INVITATION_STATUS_COLOR[value]}>{STATUS_TEXT[value]}</Tag>
          ),
        },
        {
          title: 'Invited by',
          key: 'invited_by',
          render: (_value, invitation) => invitation.invited_by.name,
        },
        {
          title: 'Expires',
          dataIndex: 'expires_at',
          render: (value: string, invitation) =>
            invitation.status === 'pending' || invitation.status === 'expired'
              ? formatDate(value)
              : '—',
        },
        {
          title: <span className="nx-sr-only">Actions</span>,
          key: 'actions',
          render: (_value, invitation) =>
            invitation.status === 'pending' || invitation.status === 'expired' ? (
              <Space size={4}>
                <Button
                  size="small"
                  disabled={busy}
                  aria-label={`Resend invitation to ${invitation.email}`}
                  onClick={() => {
                    resend.mutate(invitation.id);
                  }}
                >
                  Resend
                </Button>
                <Popconfirm
                  title="Cancel this invitation?"
                  okText="Cancel invitation"
                  cancelText="Keep"
                  okButtonProps={{ danger: true }}
                  onConfirm={() => {
                    revoke.mutate(invitation.id);
                  }}
                >
                  <Button
                    size="small"
                    danger
                    disabled={busy}
                    aria-label={`Cancel invitation to ${invitation.email}`}
                  >
                    Cancel
                  </Button>
                </Popconfirm>
              </Space>
            ) : null,
        },
      ]}
    />
  );
}

/** Settings → Team: who is on the team, their access, and invitations. */
export function TeamPage() {
  const canInvite = usePermission(INVITE_MANAGE);
  const [inviting, setInviting] = useState(false);

  return (
    <>
      <SettingsPageHeader
        title="Team"
        description="People who can use this business, what they can do and where."
        actions={
          <Can permission={INVITE_MANAGE}>
            <Button
              type="primary"
              icon={<UserAddOutlined />}
              onClick={() => {
                setInviting(true);
              }}
            >
              Invite people
            </Button>
          </Can>
        }
      />
      <Card>
        <Tabs
          items={[
            { key: 'members', label: 'Members', children: <MembersTab /> },
            ...(canInvite
              ? [{ key: 'invitations', label: 'Invitations', children: <InvitationsTab /> }]
              : []),
          ]}
        />
      </Card>
      <Modal
        open={inviting}
        title="Invite people"
        footer={null}
        onCancel={() => {
          setInviting(false);
        }}
        destroyOnHidden
      >
        <InviteForm
          onInvited={() => {
            setInviting(false);
          }}
        />
      </Modal>
    </>
  );
}
