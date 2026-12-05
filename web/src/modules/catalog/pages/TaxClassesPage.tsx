import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Col,
  DatePicker,
  Flex,
  Form,
  Input,
  Modal,
  Row,
  Select,
  Switch,
  Table,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useState } from 'react';
import { z } from 'zod';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { formatDate } from '@/utils/dates';
import {
  catalogApi,
  catalogKeys,
  type SupplyKind,
  type TaxClass,
  type TaxRate,
} from '../api/catalogApi';
import { ArchiveToggle } from '@/components/common/ArchiveToggle';

const MANAGE = 'tax.class.manage';
const GST_START = '2017-07-01';
const PERCENT = /^(100(\.0{1,4})?|[0-9]{1,2}(\.[0-9]{1,4})?)$/;

const rules = {
  name: z.string({ error: 'Enter a name.' }).trim().min(1, 'Enter a name.').max(80),
  code: z
    .string({ error: 'Enter the HSN/SAC code.' })
    .regex(/^[0-9]{4}([0-9]{2}){0,2}$/, 'Use 4, 6 or 8 digits.'),
  rate: z
    .string({ error: 'Enter the GST rate.' })
    .regex(PERCENT, 'Enter 0–100 with up to 4 decimals.'),
  cess: z.string().regex(PERCENT, 'Enter 0–100 with up to 4 decimals.').optional(),
};

/** "18.0000" → "18%", "0.25" → "0.25%", "10" → "10%". */
const percent = (value: string) =>
  `${value.includes('.') ? value.replace(/0+$/, '').replace(/\.$/, '') : value}%`;

interface ClassFormValues {
  name: string;
  supply_kind: SupplyKind;
  code: string;
  rate?: string;
  cess_rate?: string;
  effective_from?: Dayjs;
}

function ClassModal({ taxClass, onClose }: { taxClass: TaxClass | null; onClose: () => void }) {
  const [form] = Form.useForm<ClassFormValues>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const creating = taxClass === null;
  const save = useMutation({
    mutationFn: (v: ClassFormValues) =>
      taxClass === null
        ? catalogApi.createTaxClass({
            name: v.name.trim(),
            supply_kind: v.supply_kind,
            code: v.code,
            rate: v.rate ?? '',
            cess_rate: v.cess_rate === undefined || v.cess_rate === '' ? undefined : v.cess_rate,
            effective_from: v.effective_from?.format('YYYY-MM-DD'),
          })
        : catalogApi.updateTaxClass(taxClass.id, {
            name: v.name.trim(),
            supply_kind: v.supply_kind,
            code: v.code,
            version: taxClass.version,
          }),
    onSuccess: async () => {
      void message.success(creating ? 'Tax class created.' : 'Tax class saved.');
      await queryClient.invalidateQueries({ queryKey: ['catalog', 'tax-classes'] });
      onClose();
    },
    onError: (error) => {
      if (toApiError(error).code === 'DUPLICATE_NAME') {
        form.setFields([{ name: 'name', errors: ['This name is already used.'] }]);
        return;
      }
      applyServerFieldErrors(form, error, [
        'name',
        'supply_kind',
        'code',
        'rate',
        'cess_rate',
        'effective_from',
      ]);
    },
  });
  return (
    <Modal
      open
      width={640}
      title={creating ? 'Add tax class' : `Edit ${taxClass.name}`}
      okText={creating ? 'Create tax class' : 'Save'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<ClassFormValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={
          taxClass === null
            ? { supply_kind: 'goods', cess_rate: '0', effective_from: dayjs(GST_START) }
            : { name: taxClass.name, supply_kind: taxClass.supply_kind, code: taxClass.code }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Row gutter={12}>
          <Col xs={24} sm={12}>
            <Form.Item
              label="Name"
              name="name"
              required
              rules={[zodRule(rules.name)]}
              extra="E.g. GST 18%"
            >
              <Input maxLength={80} autoFocus />
            </Form.Item>
          </Col>
          <Col xs={12} sm={6}>
            <Form.Item label="Supply" name="supply_kind">
              <Select
                options={[
                  { value: 'goods', label: 'Goods' },
                  { value: 'services', label: 'Services' },
                ]}
              />
            </Form.Item>
          </Col>
          <Col xs={12} sm={6}>
            <Form.Item label="HSN / SAC" name="code" required rules={[zodRule(rules.code)]}>
              <Input className="nx-mono" inputMode="numeric" maxLength={8} />
            </Form.Item>
          </Col>
          {creating && (
            <>
              <Col xs={8}>
                <Form.Item label="GST rate (%)" name="rate" required rules={[zodRule(rules.rate)]}>
                  <Input inputMode="decimal" className="nx-numeric" />
                </Form.Item>
              </Col>
              <Col xs={8}>
                <Form.Item label="Cess (%)" name="cess_rate" rules={[zodRule(rules.cess)]}>
                  <Input inputMode="decimal" className="nx-numeric" />
                </Form.Item>
              </Col>
              <Col xs={8}>
                <Form.Item label="Effective from" name="effective_from">
                  <DatePicker format="D MMM YYYY" allowClear={false} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
            </>
          )}
        </Row>
        {!creating && (
          <Typography.Paragraph type="secondary">
            Rates change by scheduling a new rate, so bills already issued keep theirs.
          </Typography.Paragraph>
        )}
        <FormAlert
          message={
            save.isError &&
            !['DUPLICATE_NAME', 'VALIDATION_FAILED'].includes(toApiError(save.error).code)
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

function RateModal({ taxClass, onClose }: { taxClass: TaxClass; onClose: () => void }) {
  const [form] = Form.useForm<{ rate: string; cess_rate?: string; effective_from: Dayjs }>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const latest = taxClass.rates[0];
  const save = useMutation({
    mutationFn: (v: { rate: string; cess_rate?: string; effective_from: Dayjs }) =>
      catalogApi.addTaxRate(taxClass.id, {
        rate: v.rate,
        cess_rate: v.cess_rate === undefined || v.cess_rate === '' ? undefined : v.cess_rate,
        effective_from: v.effective_from.format('YYYY-MM-DD'),
      }),
    onSuccess: async () => {
      void message.success('Rate scheduled.');
      await queryClient.invalidateQueries({ queryKey: ['catalog', 'tax-classes'] });
      onClose();
    },
    onError: (error) => {
      applyServerFieldErrors(form, error, ['rate', 'cess_rate', 'effective_from']);
    },
  });
  return (
    <Modal
      open
      title={`New rate for ${taxClass.name}`}
      okText="Schedule rate"
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Typography.Paragraph type="secondary">
        The new rate applies to bills dated on or after its start date. The current rate ends the
        day before.
      </Typography.Paragraph>
      <Form
        form={form}
        layout="vertical"
        initialValues={{ cess_rate: '0' }}
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <Row gutter={12}>
          <Col xs={8}>
            <Form.Item label="GST rate (%)" name="rate" required rules={[zodRule(rules.rate)]}>
              <Input inputMode="decimal" className="nx-numeric" autoFocus />
            </Form.Item>
          </Col>
          <Col xs={8}>
            <Form.Item label="Cess (%)" name="cess_rate" rules={[zodRule(rules.cess)]}>
              <Input inputMode="decimal" className="nx-numeric" />
            </Form.Item>
          </Col>
          <Col xs={8}>
            <Form.Item
              label="Effective from"
              name="effective_from"
              rules={[{ required: true, message: 'Choose a date.' }]}
            >
              <DatePicker
                format="D MMM YYYY"
                style={{ width: '100%' }}
                disabledDate={(d) =>
                  latest !== undefined && !d.isAfter(dayjs(latest.effective_from), 'day')
                }
              />
            </Form.Item>
          </Col>
        </Row>
        <FormAlert
          message={
            save.isError && toApiError(save.error).code !== 'VALIDATION_FAILED'
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

function RateHistory({ taxClass, canManage }: { taxClass: TaxClass; canManage: boolean }) {
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const today = dayjs().format('YYYY-MM-DD');
  const remove = useMutation({
    mutationFn: (rate: TaxRate) => catalogApi.deleteTaxRate(taxClass.id, rate.id),
    onSuccess: async () => {
      void message.success('Scheduled rate deleted.');
      await queryClient.invalidateQueries({ queryKey: ['catalog', 'tax-classes'] });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });
  return (
    <Table<TaxRate>
      rowKey="id"
      size="small"
      pagination={false}
      dataSource={taxClass.rates}
      columns={[
        { title: 'GST', key: 'rate', render: (_, r) => percent(r.rate) },
        { title: 'Cess', key: 'cess', render: (_, r) => percent(r.cess_rate) },
        { title: 'From', key: 'from', render: (_, r) => formatDate(r.effective_from) },
        {
          title: 'Until',
          key: 'to',
          render: (_, r) =>
            r.effective_to === null ? 'Open' : `${formatDate(r.effective_to)} (exclusive)`,
        },
        ...(canManage && taxClass.archived_at === null
          ? [
              {
                title: <span className="nx-sr-only">Actions</span>,
                key: 'actions',
                render: (_: unknown, r: TaxRate, index: number) =>
                  index === 0 && taxClass.rates.length > 1 && r.effective_from > today ? (
                    <Button
                      size="small"
                      danger
                      loading={remove.isPending}
                      onClick={() => {
                        remove.mutate(r);
                      }}
                    >
                      Delete scheduled rate
                    </Button>
                  ) : null,
              },
            ]
          : []),
      ]}
    />
  );
}

export function TaxClassesPage() {
  const canManage = usePermission(MANAGE);
  const [showArchived, setShowArchived] = useState(false);
  const [editing, setEditing] = useState<{ taxClass: TaxClass | null } | null>(null);
  const [rateFor, setRateFor] = useState<TaxClass | null>(null);
  const classes = useQuery({
    queryKey: catalogKeys.taxClasses(showArchived),
    queryFn: () => catalogApi.taxClasses(showArchived),
  });
  return (
    <>
      <NxPageHeader
        title="Tax classes"
        description="GST rate and HSN/SAC code for a group of products. Rates are versioned by date."
        actions={
          <Can permission={MANAGE}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ taxClass: null });
              }}
            >
              Add tax class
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
        {classes.isError ? (
          <ApiErrorState
            error={classes.error}
            compact
            showNavigation={false}
            onRetry={() => void classes.refetch()}
          />
        ) : (
          <Table<TaxClass>
            rowKey="id"
            loading={classes.isPending}
            dataSource={classes.data}
            pagination={false}
            expandable={{
              expandedRowRender: (t) => <RateHistory taxClass={t} canManage={canManage} />,
            }}
            columns={[
              { title: 'Name', key: 'name', render: (_, t) => t.name },
              {
                title: 'HSN / SAC',
                key: 'code',
                render: (_, t) => (
                  <span className="nx-mono">
                    {t.code} <Typography.Text type="secondary">({t.supply_kind})</Typography.Text>
                  </span>
                ),
              },
              {
                title: 'Current rate',
                key: 'rate',
                render: (_, t) =>
                  t.current_rate === null
                    ? '—'
                    : `${percent(t.current_rate.rate)}${/^0(\.0+)?$/.test(t.current_rate.cess_rate) ? '' : ` + ${percent(t.current_rate.cess_rate)} cess`}`,
              },
              {
                title: 'Status',
                key: 'status',
                render: (_, t) => <RecordStatus archivedAt={t.archived_at} />,
              },
              ...(canManage
                ? [
                    {
                      title: <span className="nx-sr-only">Actions</span>,
                      key: 'actions',
                      render: (_: unknown, t: TaxClass) => (
                        <Flex gap={4} wrap>
                          {t.archived_at === null && (
                            <>
                              <Button
                                size="small"
                                aria-label={`Edit ${t.name}`}
                                onClick={() => {
                                  setEditing({ taxClass: t });
                                }}
                              >
                                Edit
                              </Button>
                              <Button
                                size="small"
                                aria-label={`Schedule a new rate for ${t.name}`}
                                onClick={() => {
                                  setRateFor(t);
                                }}
                              >
                                New rate
                              </Button>
                            </>
                          )}
                          <ArchiveToggle
                            name={t.name}
                            archived={t.archived_at !== null}
                            archive={() => catalogApi.archiveTaxClass(t.id)}
                            restore={() => catalogApi.restoreTaxClass(t.id)}
                            invalidate={['catalog', 'tax-classes']}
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
        <ClassModal
          taxClass={editing.taxClass}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
      {rateFor !== null && (
        <RateModal
          taxClass={rateFor}
          onClose={() => {
            setRateFor(null);
          }}
        />
      )}
    </>
  );
}
