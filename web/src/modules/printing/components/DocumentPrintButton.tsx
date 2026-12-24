import { FilePdfOutlined, PrinterOutlined } from '@ant-design/icons';
import { useMutation, useQuery } from '@tanstack/react-query';
import { App, Button, Flex, Modal, Select, Skeleton, Space } from 'antd';
import { useRef, useState } from 'react';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { toApiError } from '@/services/api';
import { saveDownloadedFile } from '@/modules/dataio/api/dataioApi';
import {
  PAPER_LABELS,
  PRINT_PERM,
  printingApi,
  printingKeys,
  type PrintDocType,
} from '../api/printingApi';

export function DocumentPrintButton({
  docType,
  docId,
  label = 'PDF / Print preview',
  filename,
}: {
  docType: PrintDocType;
  docId: string;
  label?: string;
  filename?: string;
}) {
  const { message } = App.useApp();
  const canListTemplates = usePermission(PRINT_PERM.view);
  const [open, setOpen] = useState(false);
  const [templateId, setTemplateId] = useState<string | undefined>(undefined);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);

  const templates = useQuery({
    queryKey: printingKeys.templates(docType),
    queryFn: () => printingApi.templates(docType),
    enabled: open && canListTemplates,
  });

  const html = useQuery({
    queryKey: printingKeys.renderHtml(docType, docId, templateId),
    queryFn: () => printingApi.renderHTML(docType, docId, templateId),
    enabled: open,
  });

  const downloadPdf = useMutation({
    mutationFn: () =>
      printingApi.downloadPDF(
        docType,
        docId,
        filename ?? `${docType}-${docId.slice(0, 8)}.pdf`,
        templateId,
      ),
    onSuccess: (file) => {
      saveDownloadedFile(file);
    },
    onError: (err) => {
      // The server has no headless browser (the default container image):
      // printing from the browser still produces the same PDF.
      if (toApiError(err).code === 'PDF_UNAVAILABLE') {
        void message.warning(
          'PDF download is not available on this server. Use Print and choose “Save as PDF”.',
        );
        return;
      }
      void message.error(describeFormError(err));
    },
  });

  return (
    <>
      <Button
        icon={<FilePdfOutlined />}
        onClick={() => {
          setOpen(true);
        }}
      >
        {label}
      </Button>

      <Modal
        open={open}
        title="Print preview"
        width={820}
        onCancel={() => {
          setOpen(false);
        }}
        footer={
          <Flex justify="space-between" align="center" wrap gap={8}>
            <Space>
              {canListTemplates && (
                <Select<string>
                  allowClear
                  placeholder="Default template"
                  loading={templates.isPending}
                  value={templateId}
                  style={{ minWidth: 240 }}
                  onChange={(val) => {
                    setTemplateId(val);
                  }}
                  options={(templates.data ?? []).map((t) => ({
                    value: t.id,
                    label: `${t.name} (${PAPER_LABELS[t.paper]})${t.is_default ? ' · Default' : ''}`,
                  }))}
                />
              )}
            </Space>
            <Space>
              <Button
                icon={<PrinterOutlined />}
                disabled={html.data === undefined}
                onClick={() => {
                  iframeRef.current?.contentWindow?.print();
                }}
              >
                Print
              </Button>
              <Button
                type="primary"
                icon={<FilePdfOutlined />}
                loading={downloadPdf.isPending}
                onClick={() => {
                  downloadPdf.mutate();
                }}
              >
                Download PDF
              </Button>
            </Space>
          </Flex>
        }
        destroyOnHidden
      >
        {html.isPending ? (
          <Skeleton active paragraph={{ rows: 10 }} />
        ) : html.isError ? (
          <ApiErrorState error={html.error} onRetry={() => void html.refetch()} />
        ) : (
          <iframe
            ref={iframeRef}
            title="Document print preview"
            srcDoc={html.data}
            style={{ width: '100%', height: 520, border: '1px solid #d9d9d9', borderRadius: 6 }}
          />
        )}
      </Modal>
    </>
  );
}
