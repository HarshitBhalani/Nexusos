import { UploadOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Checkbox,
  Divider,
  Flex,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Typography,
  Upload,
} from 'antd';
import { useState } from 'react';
import { billingApi, billingKeys } from '@/modules/billing/api/billingApi';
import { toApiError } from '@/services/api';
import { uploadFile, uploadProblem, type UploadKind } from '@/services/files/filesApi';
import { cmp } from '@/utils/decimal';
import {
  deliveryApi,
  deliveryKeys,
  type DeliveryReturnInput,
  type DeliveryStop,
  type ReturnReason,
} from '../api/deliveryApi';
import { dispatchesKeys } from '../api/dispatchesApi';
import { ordersKeys } from '../api/ordersApi';

interface ReturnRowState {
  variant_id: string;
  sku: string;
  name: string;
  maxQty: string;
  returnedQty: string;
  damagedQty: string;
}

function initialReturns(stop: DeliveryStop): ReturnRowState[] {
  const byVar = new Map<string, ReturnRowState>();
  for (const l of stop.lines ?? []) {
    if (!byVar.has(l.variant_id)) {
      byVar.set(l.variant_id, {
        variant_id: l.variant_id,
        sku: l.sku,
        name: l.name,
        maxQty: l.qty,
        returnedQty: '',
        damagedQty: '',
      });
    }
  }
  return [...byVar.values()];
}

function buildReturnsList(rows: readonly ReturnRowState[]): DeliveryReturnInput[] {
  const out: DeliveryReturnInput[] = [];
  const pushIfPos = (variantId: string, raw: string, reason: ReturnReason) => {
    const q = raw.trim();
    if (q !== '' && cmp(q, '0') > 0) {
      out.push({ variant_id: variantId, qty: q, reason });
    }
  };
  for (const r of rows) {
    pushIfPos(r.variant_id, r.returnedQty, 'returned');
    pushIfPos(r.variant_id, r.damagedQty, 'damaged');
  }
  return out;
}

function ProofUploader({
  kind,
  label,
  fileId,
  onUploaded,
}: {
  kind: UploadKind;
  label: string;
  fileId: string | null;
  onUploaded: (id: string) => void;
}) {
  const { message } = App.useApp();
  const [uploading, setUploading] = useState(false);

  return (
    <Flex align="center" gap={8}>
      <Upload
        showUploadList={false}
        accept="image/jpeg,image/png"
        beforeUpload={(file) => {
          const problem = uploadProblem(kind, file);
          if (problem !== null) {
            void message.error(problem);
            return false;
          }
          setUploading(true);
          void uploadFile(kind, file)
            .then((stored) => {
              onUploaded(stored.id);
              void message.success(`${label} uploaded.`);
            })
            .catch((err: unknown) => {
              void message.error(toApiError(err).message);
            })
            .finally(() => {
              setUploading(false);
            });
          return false;
        }}
      >
        <Button icon={<UploadOutlined />} loading={uploading}>
          {fileId !== null ? `${label} ready` : label}
        </Button>
      </Upload>
      {fileId !== null && <Typography.Text type="success">Attached</Typography.Text>}
    </Flex>
  );
}

function DeliverStopForm({
  stop,
  onCancel,
  onDone,
}: {
  stop: DeliveryStop;
  onCancel: () => void;
  onDone: () => void;
}) {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const [form] = Form.useForm<{
    cod_collected?: string;
    cod_payment_mode_id?: string;
    notes?: string;
    allow_negative_stock?: boolean;
  }>();
  const [proofId, setProofId] = useState<string | null>(stop.proof_file_id);
  const [sigId, setSigId] = useState<string | null>(stop.signature_file_id);
  const [returnRows, setReturnRows] = useState<ReturnRowState[]>(() => initialReturns(stop));
  const [idemKey, setIdemKey] = useState(() => crypto.randomUUID());
  const [errBanner, setErrBanner] = useState<string | null>(null);

  const modesQuery = useQuery({
    queryKey: billingKeys.paymentModes,
    queryFn: () => billingApi.paymentModes(),
    staleTime: 5 * 60_000,
  });

  const deliverMutation = useMutation({
    mutationFn: async () => {
      setErrBanner(null);
      const vals = await form.validateFields();
      return deliveryApi.deliverStop(
        stop.id,
        {
          version: stop.version,
          proof_file_id: proofId,
          signature_file_id: sigId,
          cod_collected: vals.cod_collected?.trim() || undefined,
          cod_payment_mode_id: vals.cod_payment_mode_id,
          notes: vals.notes?.trim() ?? '',
          returns: buildReturnsList(returnRows),
          allow_negative_stock: vals.allow_negative_stock ?? false,
        },
        idemKey,
      );
    },
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: deliveryKeys.all });
      await qc.invalidateQueries({ queryKey: dispatchesKeys.all });
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success(`Stop #${stop.sequence} marked delivered.`);
      onDone();
    },
    onError: (err) => {
      setIdemKey(crypto.randomUUID());
      setErrBanner(toApiError(err).message);
    },
  });

  return (
    <Modal
      title={`Complete stop #${stop.sequence} (${stop.dispatch_number})`}
      open
      onCancel={onCancel}
      onOk={() => {
        deliverMutation.mutate();
      }}
      confirmLoading={deliverMutation.isPending}
      width={600}
    >
      {errBanner !== null && (
        <Alert type="error" showIcon title={errBanner} style={{ marginBottom: 12 }} />
      )}
      <Form
        form={form}
        layout="vertical"
        initialValues={{
          cod_collected: Number(stop.cod_expected) > 0 ? stop.cod_expected : '',
        }}
      >
        <Flex gap={12} wrap style={{ marginBottom: 12 }}>
          <ProofUploader
            kind="delivery_proof"
            label="Upload proof photo"
            fileId={proofId}
            onUploaded={setProofId}
          />
          <ProofUploader
            kind="delivery_signature"
            label="Upload signature"
            fileId={sigId}
            onUploaded={setSigId}
          />
        </Flex>
        <Flex gap={12}>
          <Form.Item
            label={`COD collected (expected ${stop.cod_expected})`}
            name="cod_collected"
            style={{ flex: 1 }}
          >
            <Input placeholder="0.00" />
          </Form.Item>
          <Form.Item label="Payment mode" name="cod_payment_mode_id" style={{ flex: 1 }}>
            <Select
              allowClear
              placeholder="Select if COD > 0"
              options={(modesQuery.data ?? [])
                .filter((m) => m.active)
                .map((m) => ({ value: m.id, label: m.name }))}
            />
          </Form.Item>
        </Flex>
        {returnRows.length > 0 && (
          <>
            <Divider style={{ margin: '8px 0' }} />
            <Typography.Text strong>Partial returns / damaged (if any)</Typography.Text>
            <Space orientation="vertical" style={{ width: '100%', marginTop: 8 }} size={6}>
              {returnRows.map((r, idx) => (
                <Flex key={r.variant_id} gap={8} align="center">
                  <div style={{ flex: 2 }}>
                    <div>{r.name}</div>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {r.sku} (dispatched {r.maxQty})
                    </Typography.Text>
                  </div>
                  <Input
                    aria-label={`Returned qty ${r.sku}`}
                    placeholder="Returned"
                    style={{ width: 100 }}
                    value={r.returnedQty}
                    onChange={(e) => {
                      const val = e.target.value;
                      setReturnRows((prev) =>
                        prev.map((x, i) => (i === idx ? { ...x, returnedQty: val } : x)),
                      );
                    }}
                  />
                  <Input
                    aria-label={`Damaged qty ${r.sku}`}
                    placeholder="Damaged"
                    style={{ width: 100 }}
                    value={r.damagedQty}
                    onChange={(e) => {
                      const val = e.target.value;
                      setReturnRows((prev) =>
                        prev.map((x, i) => (i === idx ? { ...x, damagedQty: val } : x)),
                      );
                    }}
                  />
                </Flex>
              ))}
            </Space>
            <Divider style={{ margin: '12px 0' }} />
          </>
        )}
        <Form.Item label="Notes" name="notes">
          <Input placeholder="Optional receiver note" />
        </Form.Item>
        <Form.Item name="allow_negative_stock" valuePropName="checked">
          <Checkbox>Allow negative stock on DC delivery deduction</Checkbox>
        </Form.Item>
      </Form>
    </Modal>
  );
}

function FailStopForm({
  stop,
  onCancel,
  onDone,
}: {
  stop: DeliveryStop;
  onCancel: () => void;
  onDone: () => void;
}) {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const [form] = Form.useForm<{ reason: string; notes?: string; allow_negative_stock?: boolean }>();
  const [returnRows, setReturnRows] = useState<ReturnRowState[]>(() => initialReturns(stop));
  const [errBanner, setErrBanner] = useState<string | null>(null);

  const failMutation = useMutation({
    mutationFn: async () => {
      setErrBanner(null);
      const vals = await form.validateFields();
      return deliveryApi.failStop(stop.id, {
        version: stop.version,
        reason: vals.reason.trim(),
        notes: vals.notes?.trim() ?? '',
        returns: buildReturnsList(returnRows),
        allow_negative_stock: vals.allow_negative_stock ?? false,
      });
    },
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: deliveryKeys.all });
      await qc.invalidateQueries({ queryKey: dispatchesKeys.all });
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success(`Stop #${stop.sequence} marked failed.`);
      onDone();
    },
    onError: (err) => {
      setErrBanner(toApiError(err).message);
    },
  });

  return (
    <Modal
      title={`Mark stop #${stop.sequence} (${stop.dispatch_number}) failed`}
      open
      onCancel={onCancel}
      onOk={() => {
        failMutation.mutate();
      }}
      confirmLoading={failMutation.isPending}
    >
      {errBanner !== null && (
        <Alert type="error" showIcon title={errBanner} style={{ marginBottom: 12 }} />
      )}
      <Form form={form} layout="vertical">
        <Form.Item
          label="Failure reason"
          name="reason"
          rules={[{ required: true, message: 'Enter a failure reason.' }]}
        >
          <Input.TextArea rows={3} maxLength={500} placeholder="Shop closed, customer refused..." />
        </Form.Item>
        {returnRows.length > 0 && (
          <Space orientation="vertical" style={{ width: '100%', marginBottom: 12 }} size={6}>
            <Typography.Text type="secondary">
              Optional damaged / returned breakdown (COD failures default all goods back to shelf):
            </Typography.Text>
            {returnRows.map((r, idx) => (
              <Flex key={r.variant_id} gap={8} align="center">
                <span style={{ flex: 2 }}>{r.name}</span>
                <Input
                  placeholder="Returned"
                  style={{ width: 95 }}
                  value={r.returnedQty}
                  onChange={(e) => {
                    const val = e.target.value;
                    setReturnRows((prev) =>
                      prev.map((x, i) => (i === idx ? { ...x, returnedQty: val } : x)),
                    );
                  }}
                />
                <Input
                  placeholder="Damaged"
                  style={{ width: 95 }}
                  value={r.damagedQty}
                  onChange={(e) => {
                    const val = e.target.value;
                    setReturnRows((prev) =>
                      prev.map((x, i) => (i === idx ? { ...x, damagedQty: val } : x)),
                    );
                  }}
                />
              </Flex>
            ))}
          </Space>
        )}
        <Form.Item label="Notes" name="notes">
          <Input />
        </Form.Item>
      </Form>
    </Modal>
  );
}

export function StopActionModals({
  deliverStop,
  failStop,
  onClose,
}: {
  deliverStop: DeliveryStop | null;
  failStop: DeliveryStop | null;
  onClose: () => void;
}) {
  return (
    <>
      {deliverStop !== null && (
        <DeliverStopForm
          key={deliverStop.id}
          stop={deliverStop}
          onCancel={onClose}
          onDone={onClose}
        />
      )}
      {failStop !== null && (
        <FailStopForm key={failStop.id} stop={failStop} onCancel={onClose} onDone={onClose} />
      )}
    </>
  );
}
