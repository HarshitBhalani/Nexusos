import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Empty, Flex, Typography } from 'antd';
import { Link, useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ArchiveScopeSelect } from '@/components/tables/ArchiveScopeSelect';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDateTime } from '@/utils/dates';
import {
  customerKeys,
  customersApi,
  GST_REGISTRATION_LABELS,
  type CustomerListItem,
} from '../api/customersApi';
import { ApprovalBadge } from '../components/ApprovalBadge';

const CUSTOMER_LIST: ListSpec = {
  filters: [
    'type',
    'group_id',
    'price_group_id',
    'approval_status',
    'gst_registration',
    'status',
    'archived',
    'include_archived',
  ],
  defaultSort: 'name',
};

const TYPE_OPTIONS = [
  { value: 'retail', label: 'Retail' },
  { value: 'business', label: 'Business' },
];
const APPROVAL_OPTIONS = [
  { value: 'pending', label: 'Pending approval' },
  { value: 'approved', label: 'Approved' },
  { value: 'rejected', label: 'Rejected' },
];
const GST_OPTIONS = Object.entries(GST_REGISTRATION_LABELS).map(([value, label]) => ({
  value,
  label,
}));
const STATUS_OPTIONS = [
  { value: 'active', label: 'Active' },
  { value: 'inactive', label: 'Inactive' },
];

function useCustomerColumns(): NxColumn<CustomerListItem>[] {
  const to = useWorkspacePath();
  return [
    {
      key: 'code',
      title: 'Code',
      sortKey: 'code',
      render: (c) => <span className="nx-mono">{c.code}</span>,
    },
    {
      key: 'name',
      title: 'Name',
      sortKey: 'name',
      hideable: false,
      render: (c) => <Link to={to(`customers/${c.id}`)}>{c.name}</Link>,
    },
    {
      key: 'type',
      title: 'Type',
      render: (c) => (c.type === 'business' ? 'Business' : 'Retail'),
    },
    {
      key: 'gst',
      title: 'GST',
      render: (c) => (
        <Flex vertical>
          <span>{GST_REGISTRATION_LABELS[c.gst_registration]}</span>
          {c.gstin !== null && (
            <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
              {c.gstin}
            </Typography.Text>
          )}
        </Flex>
      ),
    },
    { key: 'phone', title: 'Phone', render: (c) => c.phone ?? '—' },
    { key: 'email', title: 'Email', defaultHidden: true, render: (c) => c.email ?? '—' },
    { key: 'group', title: 'Group', render: (c) => c.group?.name ?? '—' },
    {
      key: 'price_group',
      title: 'Price group',
      defaultHidden: true,
      render: (c) => c.price_group?.name ?? '—',
    },
    {
      key: 'credit_limit',
      title: 'Credit limit',
      align: 'right',
      defaultHidden: true,
      render: (c) => (c.credit_limit === null ? 'No limit' : <NxMoney value={c.credit_limit} />),
    },
    {
      key: 'approval',
      title: 'Approval',
      render: (c) => <ApprovalBadge status={c.approval_status} />,
    },
    {
      key: 'status',
      title: 'Status',
      render: (c) => <RecordStatus status={c.status} archivedAt={c.archived_at} />,
    },
    {
      key: 'updated_at',
      title: 'Updated',
      sortKey: 'updated_at',
      defaultHidden: true,
      render: (c) => formatDateTime(c.updated_at),
    },
  ];
}

export function CustomersPage() {
  const list = useListState(CUSTOMER_LIST);
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const columns = useCustomerColumns();
  const customers = useQuery({
    queryKey: customerKeys.list(list.apiParams),
    queryFn: () => customersApi.customers(list.apiParams),
    placeholderData: keepPreviousData,
  });
  const groups = useQuery({
    queryKey: customerKeys.groups(),
    queryFn: () => customersApi.groups(),
    staleTime: 60_000,
  });
  const canSeePrices = usePermission('pricing.price.view');
  const priceGroups = useQuery({
    queryKey: customerKeys.priceGroups,
    queryFn: customersApi.priceGroups,
    enabled: canSeePrices,
    staleTime: 60_000,
  });
  const create = () => {
    void navigate(to('customers/new'));
  };

  return (
    <>
      <NxPageHeader
        title="Customers"
        description="Retail and business customers, their GST registration, credit terms and approval."
        actions={
          <Can permission="customers.customer.create">
            <Button type="primary" icon={<PlusOutlined />} onClick={create}>
              New customer
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable<CustomerListItem>
          tableKey="customers.customers"
          columns={columns}
          rowKey={(c) => c.id}
          list={list}
          page={customers.data}
          loading={customers.isFetching}
          error={customers.error}
          onRetry={() => {
            void customers.refetch();
          }}
          searchPlaceholder="Search name, code, GSTIN, phone or email"
          empty={
            <Empty description="No customers yet.">
              <Can permission="customers.customer.create">
                <Button type="primary" onClick={create}>
                  Add your first customer
                </Button>
              </Can>
            </Empty>
          }
          filters={
            <>
              <FilterSelect
                list={list}
                name="type"
                label="Type"
                options={TYPE_OPTIONS}
                multiple
                width={150}
              />
              <FilterSelect
                list={list}
                name="approval_status"
                label="Approval"
                options={APPROVAL_OPTIONS}
                multiple
              />
              <FilterSelect
                list={list}
                name="gst_registration"
                label="GST registration"
                options={GST_OPTIONS}
                multiple
                width={200}
              />
              <FilterSelect
                list={list}
                name="group_id"
                label="Group"
                options={(groups.data ?? []).map((g) => ({ value: g.id, label: g.name }))}
                loading={groups.isPending}
              />
              {canSeePrices && (
                <FilterSelect
                  list={list}
                  name="price_group_id"
                  label="Price group"
                  options={(priceGroups.data ?? []).map((g) => ({ value: g.id, label: g.name }))}
                  loading={priceGroups.isPending}
                />
              )}
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                options={STATUS_OPTIONS}
                multiple
                width={160}
              />
              <ArchiveScopeSelect list={list} />
            </>
          }
        />
      </Card>
    </>
  );
}
