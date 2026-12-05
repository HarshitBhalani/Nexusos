import { CheckOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Card, Flex, Table, Tag, Tooltip, Typography, type TableColumnsType } from 'antd';
import { useMemo } from 'react';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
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

/** Read-only matrix of roles against the permission catalogue. */
export function RolesPage() {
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
      />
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
