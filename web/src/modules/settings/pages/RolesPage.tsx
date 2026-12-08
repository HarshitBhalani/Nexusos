import { CheckOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Flex,
  Popconfirm,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  type TableColumnsType,
} from 'antd';
import { useMemo, useState } from 'react';
import { Can } from '@/components/access/Can';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { usePermission } from '@/hooks/usePermission';
import { RoleEditorModal, describeTeamError, teamApi } from '@/modules/team';
import {
  permissionCatalogueQueryKey,
  rolesQueryKey,
  tenantApi,
  type PermissionDefinition,
  type Role,
} from '@/services/tenant/tenantApi';
import { SettingsPageHeader } from '../components/SettingsPageHeader';

interface MatrixRow {
  key: string;
  /** Module heading rows have no permission. */
  permission?: PermissionDefinition;
  module: string;
  children?: MatrixRow[];
}

function buildRows(catalogue: PermissionDefinition[]): MatrixRow[] {
  const byModule = new Map<string, PermissionDefinition[]>();
  for (const permission of catalogue) {
    const list = byModule.get(permission.module) ?? [];
    list.push(permission);
    byModule.set(permission.module, list);
  }
  return [...byModule.entries()].map(([module, permissions]) => ({
    key: `module:${module}`,
    module,
    children: permissions.map((permission) => ({ key: permission.key, module, permission })),
  }));
}

function grants(role: Role, key: string): boolean {
  return role.is_owner || role.permissions.includes(key);
}

const ROLE_MANAGE = 'team.role.manage';

/** Roles with edit and delete (for holders of team.role.manage). */
function RoleList({ roles, onEdit }: { roles: Role[]; onEdit: (role: Role) => void }) {
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: (role: Role) => teamApi.deleteRole(role.id),
    onSuccess: async () => {
      void message.success('Role deleted.');
      await queryClient.invalidateQueries({ queryKey: rolesQueryKey });
    },
    onError: (error) => {
      void message.error(describeTeamError(error));
    },
  });
  return (
    <Table<Role>
      rowKey="id"
      dataSource={roles}
      pagination={false}
      size="small"
      scroll={{ x: 'max-content' }}
      columns={[
        {
          title: 'Role',
          key: 'name',
          render: (_value, role) => (
            <Flex vertical>
              <Space size={4} wrap>
                <strong>{role.name}</strong>
                {role.is_owner && <Tag color="purple">Full access</Tag>}
                {role.is_system && !role.is_owner && <Tag>Built-in</Tag>}
              </Space>
              {role.description !== '' && (
                <Typography.Text type="secondary">{role.description}</Typography.Text>
              )}
            </Flex>
          ),
        },
        {
          title: 'Permissions',
          key: 'count',
          render: (_value, role) => (role.is_owner ? 'All' : String(role.permissions.length)),
        },
        {
          title: <span className="nx-sr-only">Actions</span>,
          key: 'actions',
          render: (_value, role) =>
            role.is_owner ? null : (
              <Space size={4}>
                <Button
                  size="small"
                  aria-label={`Edit ${role.name}`}
                  onClick={() => {
                    onEdit(role);
                  }}
                >
                  Edit
                </Button>
                {!role.is_system && (
                  <Popconfirm
                    title={`Delete the ${role.name} role?`}
                    okText="Delete"
                    okButtonProps={{ danger: true }}
                    onConfirm={() => {
                      remove.mutate(role);
                    }}
                  >
                    <Button size="small" danger aria-label={`Delete ${role.name}`}>
                      Delete
                    </Button>
                  </Popconfirm>
                )}
              </Space>
            ),
        },
      ]}
    />
  );
}

type Editing = { role: Role | null } | null;

/** Roles: manage custom roles, and a matrix of every role against the permission catalogue. */
export function RolesPage() {
  const canManage = usePermission(ROLE_MANAGE);
  const [editing, setEditing] = useState<Editing>(null);
  const roles = useQuery({ queryKey: rolesQueryKey, queryFn: tenantApi.roles });
  const catalogue = useQuery({
    queryKey: permissionCatalogueQueryKey,
    queryFn: tenantApi.permissionCatalogue,
    staleTime: 60 * 60_000,
  });
  const rows = useMemo(() => buildRows(catalogue.data ?? []), [catalogue.data]);

  const error = roles.error ?? catalogue.error;
  const columns: TableColumnsType<MatrixRow> = [
    {
      title: 'Permission',
      key: 'permission',
      fixed: 'left',
      width: 320,
      render: (_value, row) =>
        row.permission === undefined ? (
          <Typography.Text strong style={{ textTransform: 'capitalize' }}>
            {row.module}
          </Typography.Text>
        ) : (
          <Flex vertical gap={2}>
            <span>{row.permission.description}</span>
            <Flex gap={4} wrap>
              <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                {row.permission.key}
              </Typography.Text>
              {row.permission.sensitive && <Tag color="orange">Sensitive</Tag>}
              {row.permission.branch_scoped && <Tag>Per branch</Tag>}
            </Flex>
          </Flex>
        ),
    },
    ...(roles.data ?? []).map((role) => ({
      title: (
        <Tooltip title={role.description}>
          <span>
            {role.name}
            {role.is_system && (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {' '}
                (built-in)
              </Typography.Text>
            )}
          </span>
        </Tooltip>
      ),
      key: role.id,
      align: 'center' as const,
      render: (_value: unknown, row: MatrixRow) => {
        if (row.permission === undefined) {
          return null;
        }
        return grants(role, row.permission.key) ? (
          <CheckOutlined aria-label={`${role.name}: granted`} />
        ) : (
          <span aria-label={`${role.name}: not granted`}>—</span>
        );
      },
    })),
  ];

  return (
    <>
      <SettingsPageHeader
        title="Roles"
        description="What each role can do. Owners always hold every permission."
        actions={
          <Can permission={ROLE_MANAGE}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ role: null });
              }}
            >
              New role
            </Button>
          </Can>
        }
      />
      {canManage && roles.data !== undefined && (
        <Card title="Manage roles" style={{ marginBottom: 16 }}>
          <RoleList
            roles={roles.data}
            onEdit={(role) => {
              setEditing({ role });
            }}
          />
        </Card>
      )}
      {editing !== null && (
        <RoleEditorModal
          role={editing.role}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
      <Card>
        {error !== null ? (
          <ApiErrorState
            error={error}
            compact
            showNavigation={false}
            onRetry={() => {
              void roles.refetch();
              void catalogue.refetch();
            }}
          />
        ) : (
          <Table<MatrixRow>
            rowKey="key"
            loading={roles.isPending || catalogue.isPending}
            dataSource={rows}
            columns={columns}
            pagination={false}
            // Module groups stay open: the matrix is for reading, not navigating.
            expandable={{ expandedRowKeys: rows.map((row) => row.key), showExpandColumn: false }}
            scroll={{ x: 'max-content' }}
            size="small"
          />
        )}
      </Card>
    </>
  );
}
