import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Col,
  DatePicker,
  Flex,
  Form,
  Input,
  Modal,
  Row,
  Table,
  Tag,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useEffect, useState } from 'react';
import { NxMoney } from '@/components/common/NxMoney';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { toApiError } from '@/services/api';
import { cleanMoneyInput, MONEY_PATTERN } from '@/utils/money';
import {
  pricingApi,
  pricingKeys,
  type EntryOwnerKind,
  type PriceEntry,
  type PriceEntryInput,
  type PricedVariant,
} from '../api/pricingApi';
import { describeRange, endFromLastDay, lastDayFromEnd, rangeState } from '../model/priceDates';
import { variantLabel } from '../model/variantLabel';
import { ALL_BRANCHES } from '../model/branchScope';
import { BranchScopeSelect } from './BranchScopeSelect';
import { VariantPicker } from './VariantPicker';

const PAGE_SIZE = 25;
const MANAGE = 'pricing.price.manage';

export interface EntryOwner {
  kind: EntryOwnerKind;
  id: string;
  name: string;
  archived: boolean;
}

interface EntryValues {
  variant: PricedVariant | null;
  branch_id: string;
  price: string;
  effective_from: Dayjs;
  last_day?: Dayjs | null;
}

const STATE_TAGS = {
  scheduled: <Tag color="blue">Scheduled</Tag>,
  current: <Tag color="green">In force</Tag>,
  ended: <Tag>Ended</Tag>,
} as const;

/** A 409 PRICE_OVERLAP names the clashing range; say which one. */
function overlapMessage(error: unknown): string | null {
  const apiError = toApiError(error);
  if (apiError.code !== 'PRICE_OVERLAP') {
    return null;
  }
  const from = apiError.details?.effective_from;
  const to = apiError.details?.effective_to;
  const range =
    typeof from === 'string' ? describeRange(from, typeof to === 'string' ? to : null) : null;
  return range === null
    ? 'Another price for this item and branch covers some of these dates. End it first or choose other dates.'
    : `Another price for this item and branch already covers ${range}. End it first or choose other dates.`;
}

function EntryModal({
  owner,
  entry,
  onClose,
}: {
  owner: EntryOwner;
  entry: PriceEntry | null;
  onClose: () => void;
}) {
  const [form] = Form.useForm<EntryValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (v: EntryValues) => {
      const input: PriceEntryInput = {
        branch_id: v.branch_id === ALL_BRANCHES ? null : v.branch_id,
        price: cleanMoneyInput(v.price),
        effective_from: v.effective_from.format('YYYY-MM-DD'),
        effective_to: endFromLastDay(v.last_day?.format('YYYY-MM-DD')),
      };
      if (entry === null) {
        return pricingApi.addEntry(owner.kind, owner.id, { ...input, variant_id: v.variant?.id });
      }
      return pricingApi.replaceEntry(owner.kind, owner.id, entry.id, input);
    },
    onSuccess: async () => {
      void message.success(entry === null ? 'Price added.' : 'Price saved.');
      await queryClient.invalidateQueries({ queryKey: pricingKeys.all });
      onClose();
    },
    onError: (error) => {
      applyServerFieldErrors(form, error, ['price', 'effective_from', 'branch_id']);
      const fields = toApiError(error).details?.fields as Record<string, unknown> | undefined;
      const extra: { name: 'last_day' | 'variant'; errors: string[] }[] = [];
      if (typeof fields?.effective_to === 'string') {
        extra.push({ name: 'last_day', errors: [fields.effective_to] });
      }
      if (typeof fields?.variant_id === 'string') {
        extra.push({ name: 'variant', errors: [fields.variant_id] });
      }
      form.setFields(extra);
    },
  });

  const problem = save.isError
    ? (overlapMessage(save.error) ??
      (toApiError(save.error).code === 'VALIDATION_FAILED' ? null : describeFormError(save.error)))
    : null;

  return (
    <Modal
      open
      title={
        entry === null
          ? `Add a price for ${owner.name}`
          : `Edit price: ${variantLabel(entry.variant)}`
      }
      okText={entry === null ? 'Add price' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<EntryValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={
          entry === null
            ? { variant: null, branch_id: ALL_BRANCHES, effective_from: dayjs() }
            : {
                variant: entry.variant,
                branch_id: entry.branch?.id ?? ALL_BRANCHES,
                price: entry.price,
                effective_from: dayjs(entry.effective_from),
                last_day:
                  entry.effective_to === null ? null : dayjs(lastDayFromEnd(entry.effective_to)),
              }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        {entry === null ? (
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
          >
            <VariantPicker />
          </Form.Item>
        ) : (
          <Form.Item label="Item">
            <Typography.Text>
              {variantLabel(entry.variant)} · <span className="nx-mono">{entry.variant.sku}</span>
            </Typography.Text>
          </Form.Item>
        )}
        <Row gutter={12}>
          <Col xs={24} sm={12}>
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
              <Input prefix="₹" inputMode="decimal" className="nx-numeric" />
            </Form.Item>
          </Col>
          <Col xs={24} sm={12}>
            <Form.Item label="Branch" name="branch_id">
              <BranchScopeSelect current={entry?.branch ?? null} />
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
        </Row>
        {problem !== null && <Alert type="error" showIcon title={problem} />}
      </Form>
    </Modal>
  );
}

/**
 * Dated prices of a price group or one customer: search, "in force on" filter, add, edit and
 * delete. Prices at this level may overlap prices at other levels; that is how overrides work.
 */
export function PriceEntries({ owner }: { owner: EntryOwner }) {
  const canManage = usePermission(MANAGE) && !owner.archived;
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();
  const [text, setText] = useState('');
  const [q, setQ] = useState('');
  const [activeOn, setActiveOn] = useState<Dayjs | null>(null);
  const [page, setPage] = useState(1);
  const [sort, setSort] = useState<string | undefined>(undefined);
  const [editing, setEditing] = useState<{ entry: PriceEntry | null } | null>(null);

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
    page_size: String(PAGE_SIZE),
    ...(q === '' ? {} : { q }),
    ...(sort === undefined ? {} : { sort }),
    ...(activeOn === null ? {} : { active_on: activeOn.format('YYYY-MM-DD') }),
  };
  const entries = useQuery({
    queryKey: pricingKeys.entries(owner.kind, owner.id, params),
    queryFn: () => pricingApi.entries(owner.kind, owner.id, params),
    placeholderData: keepPreviousData,
  });

  const remove = useMutation({
    mutationFn: (entryId: string) => pricingApi.deleteEntry(owner.kind, owner.id, entryId),
    onSuccess: async () => {
      void message.success('Price deleted.');
      await queryClient.invalidateQueries({ queryKey: pricingKeys.all });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });

  return (
    <>
      <Flex wrap gap={8} align="center" justify="space-between" style={{ marginBottom: 12 }}>
        <Flex wrap gap={8} align="center">
          <Input.Search
            allowClear
            placeholder="Search product or SKU"
            aria-label="Search prices"
            value={text}
            onChange={(event) => {
              setText(event.target.value);
            }}
            style={{ width: 260 }}
          />
          <DatePicker
            placeholder="In force on…"
            aria-label="In force on"
            format="D MMM YYYY"
            value={activeOn}
            onChange={(d: Dayjs | null) => {
              setActiveOn(d);
              setPage(1);
            }}
          />
        </Flex>
        {canManage && (
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              setEditing({ entry: null });
            }}
          >
            Add price
          </Button>
        )}
      </Flex>
      {owner.archived && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          title="Archived: restore it to change its prices."
        />
      )}
      {entries.isError && entries.data === undefined ? (
        <ApiErrorState
          error={entries.error}
          compact
          showNavigation={false}
          onRetry={() => void entries.refetch()}
        />
      ) : (
        <Table<PriceEntry>
          rowKey="id"
          size="middle"
          loading={entries.isFetching}
          dataSource={entries.data?.items}
          scroll={{ x: 'max-content' }}
          locale={{
            emptyText: q !== '' || activeOn !== null ? 'No prices match.' : 'No prices yet.',
          }}
          pagination={{
            current: page,
            pageSize: PAGE_SIZE,
            total: entries.data?.meta.total ?? 0,
            showSizeChanger: false,
            hideOnSinglePage: true,
          }}
          onChange={(pagination, _filters, sorter, extra) => {
            if (extra.action === 'sort') {
              const s = Array.isArray(sorter) ? sorter[0] : sorter;
              const field = s?.columnKey === 'price' ? 'price' : 'effective_from';
              setSort(
                s?.order === undefined || s.order === null
                  ? undefined
                  : `${s.order === 'descend' ? '-' : ''}${field}`,
              );
              setPage(1);
              return;
            }
            setPage(pagination.current ?? 1);
          }}
          columns={[
            {
              title: 'Item',
              key: 'item',
              render: (_, e) => (
                <Flex vertical>
                  <span>{variantLabel(e.variant)}</span>
                  <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                    {e.variant.sku}
                  </Typography.Text>
                </Flex>
              ),
            },
            { title: 'Branch', key: 'branch', render: (_, e) => e.branch?.name ?? 'All branches' },
            {
              title: 'Price',
              key: 'price',
              align: 'right',
              sorter: true,
              render: (_, e) => (
                <>
                  <NxMoney value={e.price} /> / {e.variant.unit_code}
                </>
              ),
            },
            {
              title: 'Dates',
              key: 'effective_from',
              sorter: true,
              render: (_, e) => describeRange(e.effective_from, e.effective_to),
            },
            {
              title: 'Status',
              key: 'state',
              render: (_, e) => STATE_TAGS[rangeState(e.effective_from, e.effective_to)],
            },
            ...(canManage
              ? [
                  {
                    title: <span className="nx-sr-only">Actions</span>,
                    key: 'actions',
                    render: (_: unknown, e: PriceEntry) => (
                      <Flex gap={4}>
                        <Button
                          size="small"
                          aria-label={`Edit price of ${variantLabel(e.variant)}`}
                          onClick={() => {
                            setEditing({ entry: e });
                          }}
                        >
                          Edit
                        </Button>
                        <Button
                          size="small"
                          danger
                          aria-label={`Delete price of ${variantLabel(e.variant)}`}
                          onClick={() => {
                            modal.confirm({
                              title: `Delete this price for ${variantLabel(e.variant)}?`,
                              content:
                                'Orders and invoices keep the price they were made with. To stop a price from a date, set its last day instead.',
                              okText: 'Delete',
                              okButtonProps: { danger: true },
                              onOk: () => remove.mutateAsync(e.id),
                            });
                          }}
                        >
                          Delete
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
        <EntryModal
          owner={owner}
          entry={editing.entry}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
