import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  DatePicker,
  Flex,
  Form,
  Input,
  Row,
  Select,
  Skeleton,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useState } from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { useMyBranches } from '@/hooks/useMyBranches';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { VariantPicker, type PricedVariant } from '@/modules/pricing';
import { toApiError } from '@/services/api';
import {
  docTypeSchema,
  inventoryApi,
  inventoryKeys,
  type DocLineInput,
  type DocType,
  type StockDocument,
} from '../api/inventoryApi';
import { BranchSelect } from '../components/BranchSelect';
import {
  chooseDirection,
  DOC_TYPE_INFO,
  docReference,
  needsReason,
  needsSecondBranch,
  qtyError,
} from '../model/documents';

interface LineValues {
  variant_id: PricedVariant | null;
  qty: string;
  direction?: 'in' | 'out';
  note?: string;
}

interface DocValues {
  branch_id?: string;
  to_branch_id?: string;
  document_date: Dayjs;
  reason?: string;
  notes?: string;
  lines: LineValues[];
}

const FORM_FIELDS = [
  'branch_id',
  'to_branch_id',
  'document_date',
  'reason',
  'notes',
  'lines',
  'lines[].variant_id',
  'lines[].qty',
  'lines[].direction',
  'lines[].note',
] as const;

const SECOND_BRANCH_LABEL: Readonly<Record<'transfer' | 'request', string>> = {
  transfer: 'Send to',
  request: 'Ask branch',
};

function toLineInputs(type: DocType, lines: readonly LineValues[]): DocLineInput[] {
  return lines.map((l) => ({
    variant_id: l.variant_id?.id ?? '',
    qty: l.qty.trim(),
    direction: chooseDirection(type) ? l.direction : undefined,
    note: (l.note ?? '').trim(),
  }));
}

function DocumentForm({ type, doc }: { type: DocType; doc: StockDocument | null }) {
  const [form] = Form.useForm<DocValues>();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const branches = useMyBranches();
  const [otherErrors, setOtherErrors] = useState<string[]>([]);
  const branchId = Form.useWatch('branch_id', form) ?? doc?.branch.id;
  const info = DOC_TYPE_INFO[type];

  const save = useMutation({
    mutationFn: (v: DocValues) => {
      const common = {
        document_date: v.document_date.format('YYYY-MM-DD'),
        reason: (v.reason ?? '').trim(),
        notes: (v.notes ?? '').trim(),
        lines: toLineInputs(type, v.lines),
      };
      const toBranch = needsSecondBranch(type) ? (v.to_branch_id ?? null) : undefined;
      return doc === null
        ? inventoryApi.create({
            type,
            branch_id: v.branch_id ?? '',
            to_branch_id: toBranch,
            ...common,
          })
        : inventoryApi.update(doc.id, { ...common, to_branch_id: toBranch, version: doc.version });
    },
    onSuccess: async (saved) => {
      void message.success(doc === null ? 'Draft saved.' : 'Changes saved.');
      await queryClient.invalidateQueries({ queryKey: inventoryKeys.all });
      void navigate(to(`inventory/documents/${saved.id}`));
    },
    onError: (error) => {
      setOtherErrors(applyServerFieldErrors(form, error, FORM_FIELDS));
    },
  });

  const initial: DocValues =
    doc === null
      ? {
          branch_id: branches.data?.find((b) => b.accessible)?.id,
          document_date: dayjs(),
          lines: [{ variant_id: null, qty: '', direction: 'in' }],
        }
      : {
          to_branch_id: doc.to_branch?.id,
          document_date: dayjs(doc.document_date),
          reason: doc.reason,
          notes: doc.notes,
          lines: (doc.lines ?? []).map((l) => ({
            variant_id: {
              id: l.variant.id,
              product_id: l.variant.product_id,
              product_name: l.variant.product_name,
              name: l.variant.name,
              sku: l.variant.sku,
              unit_code: l.variant.unit.code,
            },
            qty: l.qty,
            direction: l.direction,
            note: l.note,
          })),
        };
  const decimalsOf = (variantId: string | undefined): number =>
    doc?.lines?.find((l) => l.variant.id === variantId)?.variant.unit.decimals_allowed ?? 4;

  const apiError = save.isError ? toApiError(save.error) : null;
  return (
    <Form<DocValues>
      form={form}
      layout="vertical"
      initialValues={initial}
      onFinish={(v) => {
        setOtherErrors([]);
        save.mutate(v);
      }}
      onValuesChange={() => {
        if (otherErrors.length > 0) {
          setOtherErrors([]);
        }
      }}
    >
      <Card title="Details" style={{ marginBottom: 16 }}>
        <Typography.Paragraph type="secondary">{info.description}</Typography.Paragraph>
        <Row gutter={16}>
          <Col xs={24} md={8}>
            {doc === null ? (
              <Form.Item
                name="branch_id"
                label={
                  type === 'request' ? 'For branch' : type === 'transfer' ? 'From branch' : 'Branch'
                }
                rules={[{ required: true, message: 'Choose a branch.' }]}
              >
                <BranchSelect />
              </Form.Item>
            ) : (
              <Form.Item label="Branch">
                <Input value={doc.branch.name} disabled />
              </Form.Item>
            )}
          </Col>
          {needsSecondBranch(type) && (
            <Col xs={24} md={8}>
              <Form.Item
                name="to_branch_id"
                label={SECOND_BRANCH_LABEL[type as 'transfer' | 'request']}
                rules={[{ required: true, message: 'Choose the other branch.' }]}
              >
                <BranchSelect everyBranch exclude={branchId} />
              </Form.Item>
            </Col>
          )}
          <Col xs={24} md={8}>
            <Form.Item
              name="document_date"
              label="Date"
              rules={[{ required: true, message: 'Choose a date.' }]}
            >
              <DatePicker
                format="D MMM YYYY"
                style={{ width: '100%' }}
                disabledDate={(d) => d.isAfter(dayjs(), 'day')}
                allowClear={false}
              />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={16}>
          <Col xs={24} md={12}>
            <Form.Item
              name="reason"
              label="Reason"
              extra={needsReason(type) ? 'Needed before posting.' : undefined}
              rules={[{ max: 500, message: 'Use at most 500 characters.' }]}
            >
              <Input
                placeholder={
                  type === 'damage' ? 'e.g. Expired, rats, broken in transit' : undefined
                }
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={12}>
            <Form.Item name="notes" label="Notes" rules={[{ max: 2000 }]}>
              <Input.TextArea autoSize={{ minRows: 1, maxRows: 4 }} />
            </Form.Item>
          </Col>
        </Row>
      </Card>

      <Card title="Items" style={{ marginBottom: 16 }}>
        <Form.List name="lines">
          {(fields, { add, remove }) => (
            <Flex vertical gap={8}>
              {fields.map((field, index) => (
                <Row
                  key={field.key}
                  gutter={8}
                  align="top"
                  aria-label={`Line ${String(index + 1)}`}
                  role="group"
                >
                  <Col xs={24} md={10}>
                    <Form.Item
                      name={[field.name, 'variant_id']}
                      label={index === 0 ? 'Item' : undefined}
                      rules={[{ required: true, message: 'Choose an item.' }]}
                    >
                      <VariantPicker />
                    </Form.Item>
                  </Col>
                  <Col xs={12} md={4}>
                    <Form.Item
                      name={[field.name, 'qty']}
                      label={index === 0 ? 'Quantity' : undefined}
                      rules={[
                        ({ getFieldValue }) => ({
                          validator: (_r, value: string | undefined) => {
                            const v = getFieldValue(['lines', field.name, 'variant_id']) as
                              PricedVariant | null | undefined;
                            const err = qtyError(value ?? '', decimalsOf(v?.id));
                            return err === null
                              ? Promise.resolve()
                              : Promise.reject(new Error(err));
                          },
                        }),
                      ]}
                    >
                      <Input inputMode="decimal" aria-label={`Quantity ${String(index + 1)}`} />
                    </Form.Item>
                  </Col>
                  {chooseDirection(type) && (
                    <Col xs={12} md={3}>
                      <Form.Item
                        name={[field.name, 'direction']}
                        label={index === 0 ? 'In / out' : undefined}
                        rules={[{ required: true, message: 'Choose in or out.' }]}
                      >
                        <Select
                          aria-label={`Direction ${String(index + 1)}`}
                          options={
                            type === 'production'
                              ? [
                                  { value: 'in', label: 'Made (in)' },
                                  { value: 'out', label: 'Used (out)' },
                                ]
                              : [
                                  { value: 'in', label: 'Add (+)' },
                                  { value: 'out', label: 'Remove (−)' },
                                ]
                          }
                        />
                      </Form.Item>
                    </Col>
                  )}
                  <Col xs={20} md={chooseDirection(type) ? 6 : 9}>
                    <Form.Item
                      name={[field.name, 'note']}
                      label={index === 0 ? 'Note' : undefined}
                      rules={[{ max: 200, message: 'Use at most 200 characters.' }]}
                    >
                      <Input aria-label={`Note ${String(index + 1)}`} />
                    </Form.Item>
                  </Col>
                  <Col xs={4} md={1} style={{ paddingTop: index === 0 ? 30 : 0 }}>
                    <Button
                      type="text"
                      danger
                      icon={<DeleteOutlined />}
                      aria-label={`Remove line ${String(index + 1)}`}
                      disabled={fields.length === 1}
                      onClick={() => {
                        remove(field.name);
                      }}
                    />
                  </Col>
                </Row>
              ))}
              <div>
                <Button
                  icon={<PlusOutlined />}
                  disabled={fields.length >= 500}
                  onClick={() => {
                    add({ variant_id: null, qty: '', direction: 'in' });
                  }}
                >
                  Add item
                </Button>
              </div>
            </Flex>
          )}
        </Form.List>
      </Card>

      {(otherErrors.length > 0 || (apiError !== null && apiError.code !== 'VALIDATION_FAILED')) && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title={
            apiError?.code === 'VALIDATION_FAILED'
              ? otherErrors.join(' ')
              : describeFormError(save.error)
          }
        />
      )}
      <Flex gap={8} justify="flex-end">
        <Button
          onClick={() => {
            void navigate(
              to(doc === null ? 'inventory/documents' : `inventory/documents/${doc.id}`),
            );
          }}
        >
          Cancel
        </Button>
        <Button type="primary" htmlType="submit" loading={save.isPending}>
          Save draft
        </Button>
      </Flex>
    </Form>
  );
}

/** New document: `?type=` picks the type. */
export function DocumentCreatePage() {
  const [params] = useSearchParams();
  const parsed = docTypeSchema.safeParse(params.get('type'));
  const branches = useMyBranches();
  if (!parsed.success) {
    return <ApiErrorState error={new Error('Choose a document type from the list.')} />;
  }
  const type = parsed.data;
  return (
    <>
      <NxPageHeader title={`New ${DOC_TYPE_INFO[type].label.toLowerCase()}`} />
      {branches.isPending ? <Skeleton active /> : <DocumentForm type={type} doc={null} />}
    </>
  );
}

export function DocumentEditPage() {
  const { documentId = '' } = useParams();
  const doc = useQuery({
    queryKey: inventoryKeys.document(documentId),
    queryFn: () => inventoryApi.document(documentId),
  });
  if (doc.isPending) {
    return <Skeleton active />;
  }
  if (doc.isError) {
    return <ApiErrorState error={doc.error} onRetry={() => void doc.refetch()} />;
  }
  if (doc.data.status !== 'draft') {
    return (
      <Alert
        type="info"
        showIcon
        title="Only drafts can be edited."
        description={`${docReference(doc.data)} is no longer a draft.`}
      />
    );
  }
  return (
    <>
      <NxPageHeader title={`Edit ${docReference(doc.data)}`} />
      <DocumentForm type={doc.data.type} doc={doc.data} />
    </>
  );
}
