import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Descriptions,
  Flex,
  Form,
  Input,
  Modal,
  Skeleton,
  Switch,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link, useParams } from 'react-router';
import { Can } from '@/components/access/Can';
import { ArchiveToggle } from '@/components/common/ArchiveToggle';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { pricingApi, pricingKeys, type PriceGroup } from '../api/pricingApi';
import { PriceEntries } from '../components/PriceEntries';

const MANAGE = 'pricing.price.manage';

interface GroupValues {
  name: string;
  description?: string;
}

function PriceGroupModal({ group, onClose }: { group: PriceGroup | null; onClose: () => void }) {
  const [form] = Form.useForm<GroupValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (v: GroupValues) => {
      const input = { name: v.name.trim(), description: v.description?.trim() ?? '' };
      return group === null
        ? pricingApi.createGroup(input)
        : pricingApi.updateGroup(group.id, { ...input, version: group.version });
    },
    onSuccess: async () => {
      void message.success(group === null ? 'Price group created.' : 'Price group saved.');
      await queryClient.invalidateQueries({ queryKey: pricingKeys.all });
      onClose();
    },
    onError: (error) => {
      if (toApiError(error).code === 'DUPLICATE_NAME') {
        form.setFields([{ name: 'name', errors: ['This name is already used.'] }]);
        return;
      }
      applyServerFieldErrors(form, error, ['name', 'description']);
    },
  });
  const code = save.isError ? toApiError(save.error).code : null;
  return (
    <Modal
      open
      title={group === null ? 'Add price group' : `Edit ${group.name}`}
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
        initialValues={group === null ? {} : { name: group.name, description: group.description }}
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
          extra="For example “Wholesale A” or “Hotels”."
        >
          <Input maxLength={80} autoFocus />
        </Form.Item>
        <Form.Item
          label="Description"
          name="description"
          rules={[{ max: 500, message: 'Use at most 500 characters.' }]}
        >
          <Input.TextArea rows={2} maxLength={500} />
        </Form.Item>
        <FormAlert
          message={
            code !== null && code !== 'VALIDATION_FAILED' && code !== 'DUPLICATE_NAME'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

export function PriceGroupsPage() {
  const canManage = usePermission(MANAGE);
  const to = useWorkspacePath();
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<{ group: PriceGroup | null } | null>(null);
  const groups = useQuery({
    queryKey: pricingKeys.groups(showArchived),
    queryFn: () => pricingApi.groups(showArchived),
  });
  return (
    <>
      <NxPageHeader
        title="Price groups"
        description="Prices shared by a set of customers. A customer's own price beats its group's; the group's beats price lists."
        actions={
          <Can permission={MANAGE}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ group: null });
              }}
            >
              Add price group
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
          <Table<PriceGroup>
            rowKey="id"
            loading={groups.isPending}
            dataSource={groups.data}
            pagination={{ pageSize: 50, hideOnSinglePage: true }}
            locale={{ emptyText: 'No price groups yet.' }}
            columns={[
              {
                title: 'Name',
                key: 'name',
                render: (_, g) => <Link to={to(`pricing/price-groups/${g.id}`)}>{g.name}</Link>,
              },
              {
                title: 'Description',
                key: 'description',
                render: (_, g) => g.description || '—',
              },
              {
                title: 'Customers',
                key: 'customers',
                align: 'right',
                render: (_, g) =>
                  g.customer_count === 0 ? (
                    0
                  ) : (
                    <Link to={to(`customers?price_group_id=${g.id}`)}>{g.customer_count}</Link>
                  ),
              },
              { title: 'Prices', key: 'prices', align: 'right', render: (_, g) => g.price_count },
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
                      render: (_: unknown, g: PriceGroup) => (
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
                          <ArchiveToggle
                            name={g.name}
                            archived={g.archived_at !== null}
                            archive={() => pricingApi.archiveGroup(g.id)}
                            restore={() => pricingApi.restoreGroup(g.id)}
                            invalidate={pricingKeys.all}
                            confirmText="Its prices stop applying. Move its customers to another group first."
                          />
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
        <PriceGroupModal
          group={editing.group}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}

export function PriceGroupDetailPage() {
  const { groupId = '' } = useParams();
  const to = useWorkspacePath();
  const canManage = usePermission(MANAGE);
  const [editing, setEditing] = useState(false);
  const group = useQuery({
    queryKey: pricingKeys.group(groupId),
    queryFn: () => pricingApi.group(groupId),
  });
  if (group.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (group.isError) {
    return <ApiErrorState error={group.error} onRetry={() => void group.refetch()} />;
  }
  const g = group.data;
  const archived = g.archived_at !== null;
  return (
    <>
      <NxPageHeader
        title={g.name}
        description={g.description === '' ? undefined : g.description}
        actions={
          canManage && (
            <Flex gap={8}>
              {!archived && (
                <Button
                  onClick={() => {
                    setEditing(true);
                  }}
                >
                  Edit
                </Button>
              )}
              <ArchiveToggle
                name={g.name}
                archived={archived}
                archive={() => pricingApi.archiveGroup(g.id)}
                restore={() => pricingApi.restoreGroup(g.id)}
                invalidate={pricingKeys.all}
                confirmText="Its prices stop applying. Move its customers to another group first."
              />
            </Flex>
          )
        }
      />
      <Card style={{ marginBottom: 16 }}>
        <Descriptions size="small" column={{ xs: 1, sm: 3 }}>
          <Descriptions.Item label="Customers">
            {g.customer_count === 0 ? (
              'None yet. Set the price group on a customer.'
            ) : (
              <Link to={to(`customers?price_group_id=${g.id}`)}>{g.customer_count}</Link>
            )}
          </Descriptions.Item>
          <Descriptions.Item label="Prices">{g.price_count}</Descriptions.Item>
          <Descriptions.Item label="Status">
            <RecordStatus archivedAt={g.archived_at} />
          </Descriptions.Item>
        </Descriptions>
      </Card>
      <Card title="Prices">
        <PriceEntries owner={{ kind: 'price-group', id: g.id, name: g.name, archived }} />
      </Card>
      {editing && (
        <PriceGroupModal
          group={g}
          onClose={() => {
            setEditing(false);
          }}
        />
      )}
    </>
  );
}
