import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  Checkbox,
  Drawer,
  Form,
  Input,
  Modal,
  Select,
  Skeleton,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import {
  DOC_TYPES,
  DOC_TYPE_LABELS,
  PAPERS,
  PAPER_LABELS,
  printingApi,
  printingKeys,
  type PrintDocType,
  type PrintPaper,
  type PrintTemplateDetail,
} from '../api/printingApi';

interface FormValues {
  doc_type: PrintDocType;
  paper: PrintPaper;
  name: string;
  is_default: boolean;
  header_title: string;
  show_logo: boolean;
  show_gstin: boolean;
  show_hsn: boolean;
  show_tax_breakup: boolean;
  show_qr: boolean;
  footer_text: string;
  accent_color: string;
}

const DEFAULT_VALUES: FormValues = {
  doc_type: 'invoice',
  paper: 'a4p',
  name: '',
  is_default: false,
  header_title: 'TAX INVOICE',
  show_logo: true,
  show_gstin: true,
  show_hsn: true,
  show_tax_breakup: true,
  show_qr: false,
  footer_text: 'Thank you for your business.',
  accent_color: '#1677ff',
};

export function PrintTemplateModal({
  templateId,
  initialDocType,
  onClose,
}: {
  templateId: string | null;
  initialDocType?: PrintDocType;
  onClose: () => void;
}) {
  const [form] = Form.useForm<FormValues>();
  const queryClient = useQueryClient();
  const [serverError, setServerError] = useState<string | null>(null);
  const isEdit = templateId !== null;

  const detail = useQuery({
    queryKey: printingKeys.template(templateId ?? ''),
    queryFn: () => printingApi.template(templateId ?? ''),
    enabled: isEdit,
  });

  useEffect(() => {
    const t: PrintTemplateDetail | undefined = detail.data;
    if (t !== undefined) {
      form.setFieldsValue({
        doc_type: t.doc_type,
        paper: t.paper,
        name: t.name,
        is_default: t.is_default,
        header_title: t.config.header_title,
        show_logo: t.config.show_logo,
        show_gstin: t.config.show_gstin,
        show_hsn: t.config.show_hsn,
        show_tax_breakup: t.config.show_tax_breakup,
        show_qr: t.config.show_qr,
        footer_text: t.config.footer_text,
        accent_color: t.config.accent_color ?? '',
      });
    }
  }, [detail.data, form]);

  const save = useMutation({
    mutationFn: (v: FormValues) => {
      const config = {
        header_title: v.header_title.trim(),
        show_logo: v.show_logo,
        show_gstin: v.show_gstin,
        show_hsn: v.show_hsn,
        show_tax_breakup: v.show_tax_breakup,
        show_qr: v.show_qr,
        footer_text: v.footer_text.trim(),
        accent_color: v.accent_color.trim() === '' ? undefined : v.accent_color.trim(),
      };
      if (isEdit && detail.data !== undefined) {
        return printingApi.updateTemplate(detail.data.id, {
          version: detail.data.version,
          name: v.name.trim(),
          paper: v.paper,
          is_default: v.is_default,
          config,
        });
      }
      return printingApi.createTemplate({
        doc_type: v.doc_type,
        paper: v.paper,
        name: v.name.trim(),
        is_default: v.is_default,
        config,
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['printing'] });
      onClose();
    },
    onError: (err) => {
      if (templateId !== null && toApiError(err).code === 'VERSION_CONFLICT') {
        void queryClient.invalidateQueries({ queryKey: printingKeys.template(templateId) });
      }
      const unmapped = applyServerFieldErrors(form, err, ['doc_type', 'paper', 'name']);
      setServerError(unmapped[0] ?? describeFormError(err));
    },
  });

  return (
    <Modal
      open
      title={
        isEdit
          ? `Edit template · v${String(detail.data?.current_version ?? 1)}`
          : 'New print template'
      }
      okText={isEdit ? 'Save new version' : 'Create template'}
      confirmLoading={save.isPending}
      width={600}
      onOk={() => {
        setServerError(null);
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      {isEdit && detail.isPending ? (
        <Skeleton active paragraph={{ rows: 6 }} />
      ) : isEdit && detail.isError ? (
        <ApiErrorState error={detail.error} onRetry={() => void detail.refetch()} />
      ) : (
        <Form<FormValues>
          form={form}
          layout="vertical"
          initialValues={{
            ...DEFAULT_VALUES,
            doc_type: initialDocType ?? DEFAULT_VALUES.doc_type,
          }}
          onFinish={(values) => {
            save.mutate(values);
          }}
        >
          <Space wrap style={{ width: '100%' }} size={12}>
            <Form.Item label="Document type" name="doc_type" style={{ minWidth: 220 }}>
              <Select
                disabled={isEdit}
                options={DOC_TYPES.map((d) => ({ value: d, label: DOC_TYPE_LABELS[d] }))}
              />
            </Form.Item>
            <Form.Item label="Paper size" name="paper" style={{ minWidth: 180 }}>
              <Select options={PAPERS.map((p) => ({ value: p, label: PAPER_LABELS[p] }))} />
            </Form.Item>
          </Space>

          <Form.Item
            label="Template name"
            name="name"
            rules={[{ required: true, whitespace: true, message: 'Enter a template name.' }]}
          >
            <Input maxLength={120} placeholder="e.g. Custom GST A4 Invoice" />
          </Form.Item>

          <Space wrap style={{ width: '100%' }} size={12}>
            <Form.Item
              label="Document header title"
              name="header_title"
              style={{ minWidth: 280 }}
              rules={[{ required: true, whitespace: true, message: 'Enter a header title.' }]}
            >
              <Input maxLength={80} />
            </Form.Item>
            <Form.Item label="Accent colour" name="accent_color" style={{ width: 140 }}>
              <Input maxLength={7} placeholder="#1677ff" />
            </Form.Item>
          </Space>

          <Space wrap size={16} style={{ marginBottom: 12 }}>
            <Form.Item name="show_logo" valuePropName="checked" noStyle>
              <Checkbox>Show logo</Checkbox>
            </Form.Item>
            <Form.Item name="show_gstin" valuePropName="checked" noStyle>
              <Checkbox>Show GSTIN</Checkbox>
            </Form.Item>
            <Form.Item name="show_hsn" valuePropName="checked" noStyle>
              <Checkbox>Show HSN column</Checkbox>
            </Form.Item>
            <Form.Item name="show_tax_breakup" valuePropName="checked" noStyle>
              <Checkbox>Show GST breakup</Checkbox>
            </Form.Item>
            <Form.Item name="show_qr" valuePropName="checked" noStyle>
              <Checkbox>Show QR placeholder</Checkbox>
            </Form.Item>
          </Space>

          <Form.Item label="Footer text" name="footer_text">
            <Input.TextArea rows={2} maxLength={500} />
          </Form.Item>

          <Form.Item
            label="Active default for this document type"
            name="is_default"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>

          {serverError !== null && <Alert type="error" showIcon title={serverError} />}
        </Form>
      )}
    </Modal>
  );
}

export function TemplateVersionsDrawer({
  templateId,
  templateName,
  onClose,
}: {
  templateId: string;
  templateName: string;
  onClose: () => void;
}) {
  const versions = useQuery({
    queryKey: printingKeys.versions(templateId),
    queryFn: () => printingApi.versions(templateId),
  });

  return (
    <Drawer open title={`Version history · ${templateName}`} size="default" onClose={onClose}>
      {versions.isPending ? (
        <Skeleton active paragraph={{ rows: 5 }} />
      ) : versions.isError ? (
        <ApiErrorState error={versions.error} onRetry={() => void versions.refetch()} />
      ) : (
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          {versions.data.map((v) => (
            <div
              key={v.id}
              style={{
                padding: 12,
                borderRadius: 8,
                border: '1px solid rgba(140, 140, 140, 0.2)',
              }}
            >
              <Space style={{ marginBottom: 6 }}>
                <Tag color="blue">v{v.version}</Tag>
                <Typography.Text strong>{v.config.header_title}</Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {formatDateTime(v.created_at)}
                </Typography.Text>
              </Space>
              <div>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  GSTIN: {v.config.show_gstin ? 'Yes' : 'No'} · HSN:{' '}
                  {v.config.show_hsn ? 'Yes' : 'No'} · Tax breakup:{' '}
                  {v.config.show_tax_breakup ? 'Yes' : 'No'}
                </Typography.Text>
              </div>
              {v.config.footer_text !== '' && (
                <Typography.Paragraph type="secondary" style={{ margin: '4px 0 0', fontSize: 12 }}>
                  Footer: {v.config.footer_text}
                </Typography.Paragraph>
              )}
            </div>
          ))}
        </Space>
      )}
    </Drawer>
  );
}
