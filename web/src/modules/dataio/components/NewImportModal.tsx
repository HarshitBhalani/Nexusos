import { DownloadOutlined, InboxOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Flex,
  Form,
  Modal,
  Progress,
  Radio,
  Select,
  Typography,
  Upload,
} from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router';
import { describeFormError } from '@/components/forms/formErrors';
import { useImportableKinds } from '../api/useImportableKinds';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { UPLOAD_LIMITS, uploadFile, uploadProblem } from '@/services/files/filesApi';
import {
  DATA_KINDS,
  dataioApi,
  dataKeys,
  saveDownloadedFile,
  type DataKind,
  type ExportFormat,
} from '../api/dataioApi';

interface Values {
  kind: DataKind;
  price_list_id?: string;
}

export function NewImportModal({
  initialKind,
  onClose,
}: {
  initialKind?: DataKind;
  onClose: () => void;
}) {
  const kinds = useImportableKinds();
  const [form] = Form.useForm<Values>();
  const kind = (Form.useWatch('kind', form) as DataKind | undefined) ?? initialKind ?? kinds[0];
  const [file, setFile] = useState<File | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [progress, setProgress] = useState<number | null>(null);
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const queryClient = useQueryClient();

  const priceLists = useQuery({
    queryKey: dataKeys.priceLists,
    queryFn: dataioApi.priceLists,
    enabled: kind === 'price_list_items',
    staleTime: 60_000,
  });

  const template = useMutation({
    mutationFn: (format: ExportFormat) => dataioApi.template(kind ?? 'products', format),
    onSuccess: saveDownloadedFile,
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });

  const start = useMutation({
    mutationFn: async (values: Values) => {
      if (file === null) {
        throw new Error('Choose a file to import.');
      }
      setProgress(0);
      const stored = await uploadFile('import', file, setProgress);
      return dataioApi.createImport({
        kind: values.kind,
        file_id: stored.id,
        options:
          values.kind === 'price_list_items' && values.price_list_id !== undefined
            ? { price_list_id: values.price_list_id }
            : undefined,
      });
    },
    onSuccess: async (job) => {
      await queryClient.invalidateQueries({ queryKey: dataKeys.importLists });
      onClose();
      void navigate(to(`data/imports/${job.id}`));
    },
    onError: (error) => {
      setProblem(
        error instanceof Error && !('code' in error) ? error.message : describeFormError(error),
      );
    },
    onSettled: () => {
      setProgress(null);
    },
  });

  if (kinds.length === 0 || kind === undefined) {
    return (
      <Modal open title="Import" footer={null} onCancel={onClose}>
        <Alert type="info" showIcon title="You don't have permission to import any records." />
      </Modal>
    );
  }

  return (
    <Modal
      open
      width={640}
      title="New import"
      okText="Upload and check"
      okButtonProps={{ disabled: file === null }}
      confirmLoading={start.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={start.isPending ? undefined : onClose}
      closable={!start.isPending}
      mask={{ closable: false }}
      destroyOnHidden
    >
      <Form<Values>
        form={form}
        layout="vertical"
        disabled={start.isPending}
        initialValues={{ kind }}
        onFinish={(values) => {
          setProblem(null);
          start.mutate(values);
        }}
      >
        <Form.Item label="1. What are you importing?" name="kind">
          <Radio.Group
            optionType="button"
            options={kinds.map((k) => ({ value: k, label: DATA_KINDS[k].label }))}
          />
        </Form.Item>
        <Typography.Paragraph type="secondary">{DATA_KINDS[kind].matchedBy}</Typography.Paragraph>
        {kind === 'price_list_items' && (
          <Form.Item
            label="Price list"
            name="price_list_id"
            rules={[{ required: true, message: 'Choose the price list.' }]}
          >
            <Select
              loading={priceLists.isPending}
              showSearch={{ optionFilterProp: 'label' }}
              placeholder="Choose a price list"
              options={(priceLists.data ?? [])
                .filter((p) => p.archived_at === null)
                .map((p) => ({ value: p.id, label: p.name }))}
            />
          </Form.Item>
        )}
        <Form.Item label="2. Fill in the template">
          <Flex gap={8} wrap>
            <Button
              icon={<DownloadOutlined />}
              loading={template.isPending && template.variables === 'xlsx'}
              onClick={() => {
                template.mutate('xlsx');
              }}
            >
              Excel template
            </Button>
            <Button
              icon={<DownloadOutlined />}
              loading={template.isPending && template.variables === 'csv'}
              onClick={() => {
                template.mutate('csv');
              }}
            >
              CSV template
            </Button>
          </Flex>
          <Typography.Text type="secondary">
            Keep the header row. The Excel template has an Instructions sheet. You can also export
            existing records, edit them and import the file.
          </Typography.Text>
        </Form.Item>
        <Form.Item label="3. Choose the file" required>
          <Upload.Dragger
            accept={UPLOAD_LIMITS.import.accept}
            multiple={false}
            showUploadList={false}
            beforeUpload={(chosen) => {
              const issue = uploadProblem('import', chosen);
              setProblem(issue);
              setFile(issue === null ? chosen : null);
              return false;
            }}
          >
            <p className="ant-upload-drag-icon">
              <InboxOutlined />
            </p>
            <p className="ant-upload-text">
              {file === null ? 'Click or drop a CSV or .xlsx file here' : file.name}
            </p>
            <p className="ant-upload-hint">Up to 10 MB and 10,000 rows.</p>
          </Upload.Dragger>
        </Form.Item>
        {progress !== null && <Progress percent={Math.round(progress * 100)} />}
        {problem !== null && <Alert type="error" showIcon title={problem} />}
        <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
          Nothing is saved until you review the checked rows and confirm the import.
        </Typography.Paragraph>
      </Form>
    </Modal>
  );
}
