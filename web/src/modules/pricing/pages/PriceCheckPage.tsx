import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery } from '@tanstack/react-query';
import {
  Alert,
  Button,
  Card,
  Col,
  DatePicker,
  Flex,
  Form,
  Radio,
  Row,
  Select,
  Table,
  Tag,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { branchesQueryKey, tenantApi } from '@/services/tenant/tenantApi';
import {
  PRICE_SOURCE_LABELS,
  pricingApi,
  pricingKeys,
  type CustomerRef,
  type PricedVariant,
  type PriceSource,
  type ResolvedLine,
} from '../api/pricingApi';
import { VariantPicker } from '../components/VariantPicker';
import { variantLabel } from '../model/variantLabel';

const MAX_ITEMS = 20;

const SOURCE_COLORS: Readonly<Record<PriceSource, string>> = {
  customer_price: 'purple',
  price_group: 'blue',
  price_list: 'cyan',
  standard: 'default',
};

interface CheckValues {
  customer_id?: string;
  branch_id: string;
  channel: 'retail' | 'bulk';
  pricing_date: Dayjs;
}

function CustomerSearch({
  value,
  onChange,
  id,
}: {
  value?: string;
  onChange?: (value: string | undefined) => void;
  id?: string;
}) {
  const [text, setText] = useState('');
  const [q, setQ] = useState('');
  const [chosen, setChosen] = useState<CustomerRef | null>(null);
  useEffect(() => {
    const timer = setTimeout(() => {
      setQ(text.trim());
    }, 300);
    return () => {
      clearTimeout(timer);
    };
  }, [text]);
  const customers = useQuery({
    queryKey: pricingKeys.customers(q),
    queryFn: () => pricingApi.customers(q),
    enabled: q !== '',
    staleTime: 30_000,
  });
  const found = customers.data?.items ?? [];
  const options = [
    ...(chosen !== null && !found.some((c) => c.id === chosen.id) ? [chosen] : []),
    ...found,
  ];
  return (
    <Flex vertical gap={4}>
      <Select
        id={id}
        allowClear
        value={value}
        placeholder="Walk-in (no customer)"
        showSearch={{ filterOption: false, onSearch: setText, searchValue: text }}
        loading={customers.isFetching}
        notFoundContent={q === '' ? 'Type a name, code or phone.' : 'No customers found.'}
        options={options.map((c) => ({ value: c.id, label: `${c.name} (${c.code})` }))}
        onChange={(next: string | undefined) => {
          setChosen(options.find((c) => c.id === next) ?? null);
          onChange?.(next);
        }}
      />
      {chosen !== null && (
        <Typography.Text type="secondary">
          Price group: {chosen.price_group?.name ?? 'none'}
        </Typography.Text>
      )}
    </Flex>
  );
}

/**
 * Answers "what will this cost, and why?" with the same resolution a sale uses
 * (customer price → price group → price list → standard).
 */
export function PriceCheckPage() {
  const [form] = Form.useForm<CheckValues>();
  const to = useWorkspacePath();
  const canListBranches = usePermission('org.branch.view');
  const [items, setItems] = useState<PricedVariant[]>([]);
  const [picking, setPicking] = useState<PricedVariant | null>(null);
  const [pickerKey, setPickerKey] = useState(0);
  const branches = useQuery({
    queryKey: branchesQueryKey,
    queryFn: tenantApi.branches,
    enabled: canListBranches,
    staleTime: 60_000,
  });
  const activeBranches = (branches.data ?? []).filter((b) => b.status === 'active');
  const defaultBranch =
    activeBranches.find((b) => b.is_default)?.id ?? activeBranches[0]?.id ?? undefined;
  useEffect(() => {
    if (defaultBranch !== undefined && form.getFieldValue('branch_id') === undefined) {
      form.setFieldValue('branch_id', defaultBranch);
    }
  }, [defaultBranch, form]);

  const check = useMutation({
    mutationFn: (v: CheckValues) =>
      pricingApi.resolve({
        ...(v.customer_id === undefined ? {} : { customer_id: v.customer_id }),
        branch_id: v.branch_id,
        channel: v.channel,
        pricing_date: v.pricing_date.format('YYYY-MM-DD'),
        variant_ids: items.map((i) => i.id),
      }),
  });

  const addItem = () => {
    if (picking !== null && !items.some((i) => i.id === picking.id)) {
      setItems([...items, picking]);
    }
    setPicking(null);
    setPickerKey((k) => k + 1);
    check.reset();
  };

  const byVariant = new Map(items.map((i) => [i.id, i]));
  const ownerLink = (line: ResolvedLine) => {
    if (line.price_source === 'customer_price') {
      return 'This customer’s own price';
    }
    const owner = line.price_source_owner;
    if (owner === null) {
      return '—';
    }
    const path =
      line.price_source === 'price_list'
        ? `pricing/price-lists/${owner.id}`
        : `pricing/price-groups/${owner.id}`;
    return <Link to={to(path)}>{owner.name}</Link>;
  };

  return (
    <>
      <NxPageHeader
        title="Price check"
        description="See the price a sale would use and where it comes from. Nothing is saved."
      />
      {!canListBranches && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          title="Prices depend on the branch. You need permission to view branches to use the price check."
        />
      )}
      <Card style={{ marginBottom: 16 }}>
        <Form<CheckValues>
          form={form}
          layout="vertical"
          initialValues={{ channel: 'retail', pricing_date: dayjs() }}
          onFinish={(values) => {
            check.mutate(values);
          }}
          onValuesChange={() => {
            check.reset();
          }}
        >
          <Row gutter={12}>
            <Col xs={24} md={8}>
              <Form.Item label="Customer" name="customer_id">
                <CustomerSearch />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12} md={6}>
              <Form.Item
                label="Branch"
                name="branch_id"
                rules={[{ required: true, message: 'Choose the branch.' }]}
              >
                <Select
                  loading={branches.isPending && canListBranches}
                  disabled={!canListBranches}
                  options={activeBranches.map((b) => ({ value: b.id, label: b.name }))}
                />
              </Form.Item>
            </Col>
            <Col xs={12} sm={6} md={5}>
              <Form.Item label="Channel" name="channel">
                <Radio.Group
                  optionType="button"
                  options={[
                    { value: 'retail', label: 'Retail' },
                    { value: 'bulk', label: 'Bulk' },
                  ]}
                />
              </Form.Item>
            </Col>
            <Col xs={12} sm={6} md={5}>
              <Form.Item label="Date" name="pricing_date" rules={[{ required: true }]}>
                <DatePicker format="D MMM YYYY" allowClear={false} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            label={`Items (${String(items.length)}/${String(MAX_ITEMS)})`}
            required
            style={{ marginBottom: 8 }}
          >
            <Flex gap={8} align="start" wrap>
              <div style={{ flex: 1, minWidth: 280 }}>
                <VariantPicker key={pickerKey} value={picking} onChange={setPicking} />
              </div>
              <Button
                icon={<PlusOutlined />}
                disabled={picking === null || items.length >= MAX_ITEMS}
                onClick={addItem}
              >
                Add item
              </Button>
            </Flex>
          </Form.Item>
          {items.length > 0 && (
            <Flex wrap gap={4} style={{ marginBottom: 12 }}>
              {items.map((i) => (
                <Tag
                  key={i.id}
                  closable
                  closeIcon={<DeleteOutlined aria-label={`Remove ${variantLabel(i)}`} />}
                  onClose={() => {
                    setItems(items.filter((x) => x.id !== i.id));
                    check.reset();
                  }}
                >
                  {variantLabel(i)}
                </Tag>
              ))}
            </Flex>
          )}
          <Button
            type="primary"
            htmlType="submit"
            loading={check.isPending}
            disabled={items.length === 0 || !canListBranches}
          >
            Check prices
          </Button>
        </Form>
      </Card>
      {check.isError && <Alert type="error" showIcon title={describeFormError(check.error)} />}
      {check.data !== undefined && (
        <Card title="Prices">
          <Table<ResolvedLine>
            rowKey="variant_id"
            pagination={false}
            dataSource={check.data}
            scroll={{ x: 'max-content' }}
            columns={[
              {
                title: 'Item',
                key: 'item',
                render: (_, line) => {
                  const v = byVariant.get(line.variant_id);
                  return v === undefined ? line.variant_id : variantLabel(v);
                },
              },
              {
                title: 'Price',
                key: 'price',
                align: 'right',
                render: (_, line) => <NxMoney value={line.unit_price} />,
              },
              {
                title: 'Standard price',
                key: 'standard',
                align: 'right',
                render: (_, line) => <NxMoney value={line.standard_price} />,
              },
              {
                title: 'Comes from',
                key: 'source',
                render: (_, line) => (
                  <Tag color={SOURCE_COLORS[line.price_source]}>
                    {PRICE_SOURCE_LABELS[line.price_source]}
                  </Tag>
                ),
              },
              { title: 'Set in', key: 'owner', render: (_, line) => ownerLink(line) },
            ]}
          />
        </Card>
      )}
    </>
  );
}
