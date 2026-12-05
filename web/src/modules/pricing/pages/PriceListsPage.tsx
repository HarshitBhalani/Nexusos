import { PlusOutlined, UploadOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  DatePicker,
  Descriptions,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Skeleton,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useEffect, useState } from 'react';
import { Link, useParams } from 'react-router';
import { Can } from '@/components/access/Can';
import { ArchiveToggle } from '@/components/common/ArchiveToggle';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import { cleanMoneyInput, MONEY_PATTERN } from '@/utils/money';
import {
  CHANNEL_LABELS,
  pricingApi,
  pricingKeys,
  type PriceList,
  type PriceListChannel,
  type PriceListFields,
  type PriceListItem,
  type PricedVariant,
} from '../api/pricingApi';
import { BranchesSelect } from '../components/BranchScopeSelect';
import { VariantPicker } from '../components/VariantPicker';
import { describeRange, endFromLastDay, lastDayFromEnd, rangeState } from '../model/priceDates';
import { variantLabel } from '../model/variantLabel';

const MANAGE = 'pricing.price.manage';
const ITEM_PAGE_SIZE = 50;

interface ListValues {
  name: string;
  channel: PriceListChannel;
  priority: number;
  sequence?: number | null;
  effective_from: Dayjs;
  last_day?: Dayjs | null;
  active: boolean;
  branch_ids: string[];
}

/** Whether the list applies today, and if not, why. */
function ListState({ list }: { list: PriceList }) {
  if (list.archived_at !== null) {
    return <Tag>Archived</Tag>;
  }
  if (list.status === 'inactive') {
    return <Tag>Inactive</Tag>;
  }
  const state = rangeState(list.effective_from, list.effective_to);
  if (state === 'scheduled') {
    return <Tag color="blue">Scheduled</Tag>;
  }
  if (state === 'ended') {
    return <Tag>Ended</Tag>;
  }
  return <Tag color="green">Applies</Tag>;
}

const branchesText = (list: PriceList) =>
  list.branches.length === 0 ? 'All branches' : list.branches.map((b) => b.name).join(', ');

function PriceListModal({ list, onClose }: { list: PriceList | null; onClose: () => void }) {
  const [form] = Form.useForm<ListValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (v: ListValues) => {
      const fields: PriceListFields = {
        name: v.name.trim(),
        channel: v.channel,
        priority: v.priority,
        effective_from: v.effective_from.format('YYYY-MM-DD'),
        effective_to: endFromLastDay(v.last_day?.format('YYYY-MM-DD')),
        status: v.active ? 'active' : 'inactive',
        branch_ids: v.branch_ids,
        ...(v.sequence === null || v.sequence === undefined ? {} : { sequence: v.sequence }),
      };
      return list === null
        ? pricingApi.createList(fields)
        : pricingApi.updateList(list.id, { ...fields, version: list.version });
    },
    onSuccess: async () => {
      void message.success(list === null ? 'Price list created.' : 'Price list saved.');
      await queryClient.invalidateQueries({ queryKey: pricingKeys.all });
      onClose();
    },
    onError: (error) => {
      const code = toApiError(error).code;
      if (code === 'DUPLICATE_NAME') {
        form.setFields([{ name: 'name', errors: ['This name is already used.'] }]);
        return;
      }
      if (code === 'DUPLICATE_SEQUENCE') {
        form.setFields([{ name: 'sequence', errors: ['Another price list uses this number.'] }]);
        return;
      }
      applyServerFieldErrors(form, error, [
        'name',
        'channel',
        'priority',
        'sequence',
        'effective_from',
        'branch_ids',
      ]);
      const fields = toApiError(error).details?.fields as Record<string, unknown> | undefined;
      if (typeof fields?.effective_to === 'string') {
        form.setFields([{ name: 'last_day', errors: [fields.effective_to] }]);
      }
    },
  });
  const code = save.isError ? toApiError(save.error).code : null;
  return (
    <Modal
      open
      width={640}
      title={list === null ? 'Add price list' : `Edit ${list.name}`}
      okText={list === null ? 'Create price list' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<ListValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={
          list === null
            ? {
                channel: 'all',
                priority: 0,
                effective_from: dayjs(),
                active: true,
                branch_ids: [],
              }
            : {
                name: list.name,
                channel: list.channel,
                priority: list.priority,
                sequence: list.sequence,
                effective_from: dayjs(list.effective_from),
                last_day:
                  list.effective_to === null ? null : dayjs(lastDayFromEnd(list.effective_to)),
                active: list.status === 'active',
                branch_ids: list.branches.map((b) => b.id),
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
          extra="For example “Diwali offer” or “Mumbai counters”."
        >
          <Input maxLength={80} autoFocus />
        </Form.Item>
        <Row gutter={12}>
          <Col xs={24} sm={12}>
            <Form.Item label="Channel" name="channel">
              <Select
                options={(Object.keys(CHANNEL_LABELS) as PriceListChannel[]).map((c) => ({
                  value: c,
                  label: CHANNEL_LABELS[c],
                }))}
              />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item label="Branches" name="branch_ids" extra="Leave empty for all branches.">
              <BranchesSelect current={list?.branches ?? []} />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item
              label="From"
              name="effective_from"
              required
              rules={[{ required: true, message: 'Choose the first day.' }]}
            >
              <DatePicker format="D MMM YYYY" style={{ width: '100%' }} allowClear={false} />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item
              label="Last day"
              name="last_day"
              dependencies={['effective_from']}
              extra="Leave empty to keep it until changed."
              rules={[
                ({ getFieldValue }) => ({
                  validator: (_, v: Dayjs | null | undefined) => {
                    const from = getFieldValue('effective_from') as Dayjs | undefined;
                    return v === null ||
                      v === undefined ||
                      from === undefined ||
                      !v.isBefore(from, 'day')
                      ? Promise.resolve()
                      : Promise.reject(new Error('The last day can’t be before the first day.'));
                  },
                }),
              ]}
            >
              <DatePicker format="D MMM YYYY" style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col xs={12} sm={8}>
            <Form.Item label="Priority" name="priority" extra="Higher wins when lists overlap.">
              <InputNumber min={-1000} max={1000} precision={0} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col xs={12} sm={8}>
            <Form.Item
              label="Sequence"
              name="sequence"
              extra={list === null ? 'Empty: the next number.' : 'Final tie-break; higher wins.'}
            >
              <InputNumber min={1} max={1_000_000} precision={0} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col xs={24} sm={8}>
            <Form.Item label="Active" name="active" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Col>
        </Row>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          When several lists apply to a sale, the highest priority wins, then the latest start date,
          then the highest sequence. Customer and price-group prices beat every list.
        </Typography.Paragraph>
        {code !== null &&
          !['VALIDATION_FAILED', 'DUPLICATE_NAME', 'DUPLICATE_SEQUENCE'].includes(code) && (
            <Alert
              type="error"
              showIcon
              style={{ marginTop: 12 }}
              title={describeFormError(save.error)}
            />
          )}
      </Form>
    </Modal>
  );
}

export function PriceListsPage() {
  const to = useWorkspacePath();
  const [showArchived, setShowArchived] = useState(false);
  const [creating, setCreating] = useState(false);
  const lists = useQuery({
    queryKey: pricingKeys.lists(showArchived),
    queryFn: () => pricingApi.lists(showArchived),
  });
  return (
    <>
      <NxPageHeader
        title="Price lists"
        description="Prices for a channel, branches and dates, such as offers or regional rates. Listed in winning order."
        actions={
          <Can permission={MANAGE}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setCreating(true);
              }}
            >
              Add price list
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
        {lists.isError ? (
          <ApiErrorState
            error={lists.error}
            compact
            showNavigation={false}
            onRetry={() => void lists.refetch()}
          />
        ) : (
          <Table<PriceList>
            rowKey="id"
            loading={lists.isPending}
            dataSource={lists.data}
            pagination={{ pageSize: 50, hideOnSinglePage: true }}
            scroll={{ x: 'max-content' }}
            locale={{ emptyText: 'No price lists yet.' }}
            columns={[
              {
                title: 'Name',
                key: 'name',
                render: (_, l) => <Link to={to(`pricing/price-lists/${l.id}`)}>{l.name}</Link>,
              },
              { title: 'Channel', key: 'channel', render: (_, l) => CHANNEL_LABELS[l.channel] },
              { title: 'Branches', key: 'branches', render: (_, l) => branchesText(l) },
              {
                title: 'Dates',
                key: 'dates',
                render: (_, l) => describeRange(l.effective_from, l.effective_to),
              },
              { title: 'Priority', key: 'priority', align: 'right', render: (_, l) => l.priority },
              { title: 'Sequence', key: 'sequence', align: 'right', render: (_, l) => l.sequence },
              { title: 'Items', key: 'items', align: 'right', render: (_, l) => l.item_count },
              { title: 'Status', key: 'status', render: (_, l) => <ListState list={l} /> },
            ]}
          />
        )}
      </Card>
      {creating && (
        <PriceListModal
          list={null}
          onClose={() => {
            setCreating(false);
          }}
        />
      )}
    </>
  );
}

interface ItemValues {
  variant: PricedVariant | null;
  price: string;
}

function ItemModal({
  list,
  item,
  onClose,
}: {
  list: PriceList;
  item: PriceListItem | null;
  onClose: () => void;
}) {
  const [form] = Form.useForm<ItemValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (v: ItemValues) =>
      pricingApi.setItems(list.id, [
        { variant_id: v.variant?.id ?? '', price: cleanMoneyInput(v.price) },
      ]),
    onSuccess: async () => {
      void message.success('Price saved.');
      await queryClient.invalidateQueries({ queryKey: pricingKeys.all });
      onClose();
    },
    onError: (error) => {
      const fields = toApiError(error).details?.fields as Record<string, unknown> | undefined;
      const mapped: { name: 'price' | 'variant'; errors: string[] }[] = [];
      if (typeof fields?.['items[0].price'] === 'string') {
        mapped.push({ name: 'price', errors: [fields['items[0].price']] });
      }
      if (typeof fields?.['items[0].variant_id'] === 'string') {
        mapped.push({ name: 'variant', errors: [fields['items[0].variant_id']] });
      }
      form.setFields(mapped);
    },
  });
  const code = save.isError ? toApiError(save.error).code : null;
  return (
    <Modal
      open
      title={
        item === null
          ? `Add a price to ${list.name}`
          : `Change price: ${variantLabel(item.variant)}`
      }
      okText="Save price"
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<ItemValues>
        form={form}
        layout="vertical"
        initialValues={
          item === null ? { variant: null } : { variant: item.variant, price: item.price }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        {item === null ? (
          <Form.Item
            label="Item"
            name="variant"
            required
            rules={[
              {
                validator: (_, v: PricedVariant | null) =>
                  v === null ? Promise.reject(new Error('Choose the item.')) : Promise.resolve(),
              },
            ]}
            extra="If the item is already on this list, its price is replaced."
          >
            <VariantPicker />
          </Form.Item>
        ) : (
          <Form.Item label="Item">
            <Typography.Text>
              {variantLabel(item.variant)} · <span className="nx-mono">{item.variant.sku}</span>
            </Typography.Text>
          </Form.Item>
        )}
        <Form.Item
          label="Price"
          name="price"
          required
          rules={[
            { required: true, message: 'Enter the price.' },
            { pattern: MONEY_PATTERN, message: 'Enter an amount like 120 or 120.50.' },
          ]}
          normalize={(v: string) => v.replace(/[^\d.]/g, '')}
          extra="Per the item's base unit."
        >
          <Input prefix="₹" inputMode="decimal" className="nx-numeric" autoFocus={item !== null} />
        </Form.Item>
        {code !== null && code !== 'VALIDATION_FAILED' && (
          <Alert type="error" showIcon title={describeFormError(save.error)} />
        )}
      </Form>
    </Modal>
  );
}

function PriceListItems({ list }: { list: PriceList }) {
  const canManage = usePermission(MANAGE) && list.archived_at === null;
  const to = useWorkspacePath();
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  const [q, setQ] = useState('');
  const [page, setPage] = useState(1);
  const [editing, setEditing] = useState<{ item: PriceListItem | null } | null>(null);

  useEffect(() => {
    const timer = setTimeout(() => {
      setQ(text.trim());
      setPage(1);
    }, 300);
    return () => {
      clearTimeout(timer);
    };
  }, [text]);

  const params: Record<string, string> = {
    page: String(page),
    page_size: String(ITEM_PAGE_SIZE),
    ...(q === '' ? {} : { q }),
  };
  const items = useQuery({
    queryKey: pricingKeys.items(list.id, params),
    queryFn: () => pricingApi.items(list.id, params),
    placeholderData: keepPreviousData,
  });
  const remove = useMutation({
    mutationFn: (itemId: string) => pricingApi.deleteItem(list.id, itemId),
    onSuccess: async () => {
      void message.success('Item removed.');
      await queryClient.invalidateQueries({ queryKey: pricingKeys.all });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });

  return (
    <Card
      title="Prices"
      extra={
        canManage && (
          <Flex gap={8}>
            <Link to={to('data/imports')}>
              <Button icon={<UploadOutlined />}>Import prices</Button>
            </Link>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ item: null });
              }}
            >
              Add price
            </Button>
          </Flex>
        )
      }
    >
      <Input.Search
        allowClear
        placeholder="Search product or SKU"
        aria-label="Search prices"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
        }}
        style={{ width: 280, marginBottom: 12 }}
      />
      {items.isError && items.data === undefined ? (
        <ApiErrorState
          error={items.error}
          compact
          showNavigation={false}
          onRetry={() => void items.refetch()}
        />
      ) : (
        <Table<PriceListItem>
          rowKey="id"
          loading={items.isFetching}
          dataSource={items.data?.items}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: q === '' ? 'No prices on this list yet.' : 'No prices match.' }}
          pagination={{
            current: page,
            pageSize: ITEM_PAGE_SIZE,
            total: items.data?.meta.total ?? 0,
            showSizeChanger: false,
            hideOnSinglePage: true,
            onChange: setPage,
          }}
          columns={[
            {
              title: 'Item',
              key: 'item',
              render: (_, i) => (
                <Flex vertical>
                  <span>{variantLabel(i.variant)}</span>
                  <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                    {i.variant.sku}
                  </Typography.Text>
                </Flex>
              ),
            },
            {
              title: 'Price',
              key: 'price',
              align: 'right',
              render: (_, i) => (
                <>
                  <NxMoney value={i.price} /> / {i.variant.unit_code}
                </>
              ),
            },
            { title: 'Updated', key: 'updated', render: (_, i) => formatDateTime(i.updated_at) },
            ...(canManage
              ? [
                  {
                    title: <span className="nx-sr-only">Actions</span>,
                    key: 'actions',
                    render: (_: unknown, i: PriceListItem) => (
                      <Flex gap={4}>
                        <Button
                          size="small"
                          aria-label={`Change price of ${variantLabel(i.variant)}`}
                          onClick={() => {
                            setEditing({ item: i });
                          }}
                        >
                          Change
                        </Button>
                        <Button
                          size="small"
                          danger
                          aria-label={`Remove ${variantLabel(i.variant)}`}
                          onClick={() => {
                            modal.confirm({
                              title: `Remove ${variantLabel(i.variant)} from ${list.name}?`,
                              content: 'Sales then use the next applicable price.',
                              okText: 'Remove',
                              okButtonProps: { danger: true },
                              onOk: () => remove.mutateAsync(i.id),
                            });
                          }}
                        >
                          Remove
                        </Button>
                      </Flex>
                    ),
                  },
                ]
              : []),
          ]}
        />
      )}
      {editing !== null && (
        <ItemModal
          list={list}
          item={editing.item}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </Card>
  );
}

export function PriceListDetailPage() {
  const { listId = '' } = useParams();
  const canManage = usePermission(MANAGE);
  const [editing, setEditing] = useState(false);
  const list = useQuery({
    queryKey: pricingKeys.list(listId),
    queryFn: () => pricingApi.list(listId),
  });
  if (list.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (list.isError) {
    return <ApiErrorState error={list.error} onRetry={() => void list.refetch()} />;
  }
  const l = list.data;
  const archived = l.archived_at !== null;
  return (
    <>
      <NxPageHeader
        title={l.name}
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
                name={l.name}
                archived={archived}
                archive={() => pricingApi.archiveList(l.id)}
                restore={() => pricingApi.restoreList(l.id)}
                invalidate={pricingKeys.all}
                confirmText="It stops applying to sales. You can restore it later."
              />
            </Flex>
          )
        }
      />
      {archived && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          title="Archived: this list doesn't apply to sales. Restore it to change its prices."
        />
      )}
      <Card style={{ marginBottom: 16 }}>
        <Descriptions size="small" column={{ xs: 1, sm: 2, lg: 4 }}>
          <Descriptions.Item label="Status">
            <ListState list={l} />
          </Descriptions.Item>
          <Descriptions.Item label="Channel">{CHANNEL_LABELS[l.channel]}</Descriptions.Item>
          <Descriptions.Item label="Branches">{branchesText(l)}</Descriptions.Item>
          <Descriptions.Item label="Dates">
            {describeRange(l.effective_from, l.effective_to)}
          </Descriptions.Item>
          <Descriptions.Item label="Priority">{l.priority}</Descriptions.Item>
          <Descriptions.Item label="Sequence">{l.sequence}</Descriptions.Item>
          <Descriptions.Item label="Items">{l.item_count}</Descriptions.Item>
        </Descriptions>
      </Card>
      <PriceListItems list={l} />
      {editing && (
        <PriceListModal
          list={l}
          onClose={() => {
            setEditing(false);
          }}
        />
      )}
    </>
  );
}
