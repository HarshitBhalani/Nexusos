import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Col,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Switch,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { cleanMoneyInput, MONEY_PATTERN } from '@/utils/money';
import { customerKeys, customersApi, type CustomerGroup } from '../api/customersApi';

const MANAGE = 'customers.group.manage';

interface GroupValues {
  name: string;
  parent_customer_id?: string;
  credit_limit?: string;
  credit_days?: number | null;
}

function GroupModal({ group, onClose }: { group: CustomerGroup | null; onClose: () => void }) {
  const [form] = Form.useForm<GroupValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  // The billing account must be a live member of the group.
  const members = useQuery({
    queryKey: customerKeys.list({ group_id: group?.id ?? '', page_size: '100', sort: 'name' }),
    queryFn: () =>
      customersApi.customers({ group_id: group?.id ?? '', page_size: '100', sort: 'name' }),
    enabled: group !== null && group.member_count > 0,
  });

  const save = useMutation({
    mutationFn: (v: GroupValues) => {
      const credit =
        v.credit_limit === undefined || v.credit_limit.trim() === ''
          ? null
          : cleanMoneyInput(v.credit_limit);
      const base = {
        name: v.name.trim(),
        credit_limit: credit,
        credit_days: v.credit_days ?? null,
      };
      return group === null
        ? customersApi.createGroup(base)
        : customersApi.updateGroup(group.id, {
            ...base,
            parent_customer_id: v.parent_customer_id ?? null,
            version: group.version,
          });
    },
    onSuccess: async () => {
      void message.success(group === null ? 'Group created.' : 'Group saved.');
      await queryClient.invalidateQueries({ queryKey: ['customers'] });
      onClose();
    },
    onError: (error) => {
      if (toApiError(error).code === 'DUPLICATE_NAME') {
        form.setFields([{ name: 'name', errors: ['This name is already used.'] }]);
        return;
      }
      applyServerFieldErrors(form, error, [
        'name',
        'parent_customer_id',
        'credit_limit',
        'credit_days',
      ]);
    },
  });

  return (
    <Modal
      open
      title={group === null ? 'Add customer group' : `Edit ${group.name}`}
      okText={group === null ? 'Create group' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<GroupValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={
          group === null
            ? {}
            : {
                name: group.name,
                parent_customer_id: group.parent_customer?.id,
                credit_limit: group.credit_limit ?? undefined,
                credit_days: group.credit_days,
              }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Form.Item
          label="Name"
          name="name"
          required
          rules={[
            { required: true, whitespace: true, message: 'Enter a name.' },
            { max: 80, message: 'Use at most 80 characters.' },
          ]}
        >
          <Input maxLength={80} autoFocus />
        </Form.Item>
        {group !== null && (
          <Form.Item
            label="Billing account"
            name="parent_customer_id"
            extra={
              group.member_count === 0
                ? 'Add customers to this group first; one of them becomes the billing account.'
                : 'The member the group is billed through. Group credit terms apply to it.'
            }
          >
            <Select
              allowClear
              disabled={group.member_count === 0}
              loading={members.isFetching}
              placeholder="None"
              showSearch={{ optionFilterProp: 'label' }}
              options={(members.data?.items ?? []).map((c) => ({
                value: c.id,
                label: `${c.name} (${c.code})`,
              }))}
            />
          </Form.Item>
        )}
        <Row gutter={12}>
          <Col xs={12}>
            <Form.Item
              label="Group credit limit"
              name="credit_limit"
              rules={[{ pattern: MONEY_PATTERN, message: 'Enter an amount like 100000.' }]}
              normalize={(v: string) => v.replace(/[^\d.]/g, '')}
              extra="Empty means no limit."
            >
              <Input prefix="₹" inputMode="decimal" className="nx-numeric" />
            </Form.Item>
          </Col>
          <Col xs={12}>
            <Form.Item label="Credit days" name="credit_days">
              <InputNumber min={0} max={365} precision={0} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
        </Row>
        <FormAlert
          message={
            save.isError &&
            !['VALIDATION_FAILED', 'DUPLICATE_NAME'].includes(toApiError(save.error).code)
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

function GroupArchive({ group }: { group: CustomerGroup }) {
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();
  const archived = group.archived_at !== null;
  const mutation = useMutation({
    mutationFn: () =>
      archived ? customersApi.restoreGroup(group.id) : customersApi.archiveGroup(group.id),
    onSuccess: async () => {
      void message.success(archived ? 'Group restored.' : 'Group archived.');
      await queryClient.invalidateQueries({ queryKey: ['customers', 'groups'] });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });
  return (
    <Button
      size="small"
      danger={!archived}
      aria-label={`${archived ? 'Restore' : 'Archive'} ${group.name}`}
      loading={mutation.isPending}
      onClick={() => {
        if (archived) {
          mutation.mutate();
          return;
        }
        modal.confirm({
          title: `Archive ${group.name}?`,
          content: 'Move or archive its customers first.',
          okText: 'Archive',
          okButtonProps: { danger: true },
          onOk: () => mutation.mutateAsync(),
        });
      }}
    >
      {archived ? 'Restore' : 'Archive'}
    </Button>
  );
}

export function CustomerGroupsPage() {
  const canManage = usePermission(MANAGE);
  const to = useWorkspacePath();
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<{ group: CustomerGroup | null } | null>(null);
  const groups = useQuery({
    queryKey: customerKeys.groups(showArchived),
    queryFn: () => customersApi.groups(showArchived),
  });
  return (
    <>
      <NxPageHeader
        title="Customer groups"
        description="Outlets or branches of one business. A group can be billed through one member account with shared credit terms."
        actions={
          <Can permission={MANAGE}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ group: null });
              }}
            >
              Add group
            </Button>
          </Can>
        }
      />
      <Card>
        <Flex align="center" gap={8} style={{ marginBottom: 12 }}>
          <Switch
            checked={showArchived}
            onChange={setShowArchived}
            size="small"
            aria-label="Show archived"
          />
          <Typography.Text>Show archived</Typography.Text>
        </Flex>
        {groups.isError ? (
          <ApiErrorState
            error={groups.error}
            compact
            showNavigation={false}
            onRetry={() => void groups.refetch()}
          />
        ) : (
          <Table<CustomerGroup>
            rowKey="id"
            loading={groups.isPending}
            dataSource={groups.data}
            pagination={{ pageSize: 50, hideOnSinglePage: true }}
            columns={[
              {
                title: 'Name',
                key: 'name',
                render: (_, g) => <Link to={to(`customers?group_id=${g.id}`)}>{g.name}</Link>,
              },
              {
                title: 'Billing account',
                key: 'parent',
                render: (_, g) =>
                  g.parent_customer === null ? (
                    '—'
                  ) : (
                    <Link to={to(`customers/${g.parent_customer.id}`)}>
                      {g.parent_customer.name}
                    </Link>
                  ),
              },
              {
                title: 'Members',
                key: 'members',
                align: 'right',
                render: (_, g) => g.member_count,
              },
              {
                title: 'Credit limit',
                key: 'credit',
                align: 'right',
                render: (_, g) =>
                  g.credit_limit === null ? 'No limit' : <NxMoney value={g.credit_limit} />,
              },
              {
                title: 'Credit days',
                key: 'days',
                align: 'right',
                render: (_, g) => g.credit_days ?? '—',
              },
              {
                title: 'Status',
                key: 'status',
                render: (_, g) => <RecordStatus archivedAt={g.archived_at} />,
              },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_: unknown, g: CustomerGroup) => (
                        <Flex gap={4}>
                          {g.archived_at === null && (
                            <Button
                              size="small"
                              aria-label={`Edit ${g.name}`}
                              onClick={() => {
                                setEditing({ group: g });
                              }}
                            >
                              Edit
                            </Button>
                          )}
                          <GroupArchive group={g} />
                        </Flex>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        )}
      </Card>
      {editing !== null && (
        <GroupModal
          group={editing.group}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
