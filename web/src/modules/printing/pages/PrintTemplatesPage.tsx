import {
  CheckCircleOutlined,
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  HistoryOutlined,
  PlusOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Empty, Select, Space, Table, Tag, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useState } from 'react';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import { formatDateTime } from '@/utils/dates';
import {
  DOC_TYPES,
  DOC_TYPE_LABELS,
  PAPER_LABELS,
  PRINT_PERM,
  printingApi,
  printingKeys,
  type PrintDocType,
  type PrintTemplate,
} from '../api/printingApi';
import { PrintTemplateModal, TemplateVersionsDrawer } from '../components/PrintTemplateModal';

export function PrintTemplatesPage() {
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();
  const canManage = usePermission(PRINT_PERM.manage);

  const [docTypeFilter, setDocTypeFilter] = useState<PrintDocType | undefined>(undefined);
  const [editorState, setEditorState] = useState<{ open: boolean; id: string | null }>({
    open: false,
    id: null,
  });
  const [versionsTarget, setVersionsTarget] = useState<PrintTemplate | null>(null);

  const list = useQuery({
    queryKey: printingKeys.templates(docTypeFilter),
    queryFn: () => printingApi.templates(docTypeFilter),
  });

  const refresh = () => queryClient.invalidateQueries({ queryKey: printingKeys.allTemplates });

  const duplicate = useMutation({
    mutationFn: (id: string) => printingApi.duplicateTemplate(id),
    onSuccess: async () => {
      await refresh();
      void message.success('Template duplicated.');
    },
    onError: (err) => void message.error(describeFormError(err)),
  });

  const setDefault = useMutation({
    mutationFn: (id: string) => printingApi.setDefault(id),
    onSuccess: async () => {
      await refresh();
      void message.success('Default template updated.');
    },
    onError: (err) => void message.error(describeFormError(err)),
  });

  const remove = useMutation({
    mutationFn: (id: string) => printingApi.deleteTemplate(id),
    onSuccess: async () => {
      await refresh();
      void message.success('Template deleted.');
    },
    onError: (err) => void message.error(describeFormError(err)),
  });

  const columns: ColumnsType<PrintTemplate> = [
    {
      title: 'Template',
      render: (_v, t) => (
        <Space>
          <Typography.Text strong>{t.name}</Typography.Text>
          {t.is_default && <NxStatusBadge label="Default" tone="success" />}
        </Space>
      ),
    },
    {
      title: 'Document type',
      render: (_v, t) => DOC_TYPE_LABELS[t.doc_type],
    },
    {
      title: 'Paper',
      render: (_v, t) => <Tag>{PAPER_LABELS[t.paper]}</Tag>,
    },
    {
      title: 'Version',
      render: (_v, t) => `v${String(t.current_version)}`,
    },
    {
      title: 'Updated',
      render: (_v, t) => formatDateTime(t.updated_at),
    },
    {
      title: 'Actions',
      align: 'right',
      render: (_v, t) => (
        <Space size={4} wrap>
          <Button
            size="small"
            icon={<HistoryOutlined />}
            onClick={() => {
              setVersionsTarget(t);
            }}
          >
            Versions
          </Button>
          {canManage && (
            <>
              <Button
                size="small"
                icon={<EditOutlined />}
                onClick={() => {
                  setEditorState({ open: true, id: t.id });
                }}
              >
                Edit
              </Button>
              <Button
                size="small"
                icon={<CopyOutlined />}
                loading={duplicate.isPending}
                onClick={() => {
                  duplicate.mutate(t.id);
                }}
              >
                Duplicate
              </Button>
              {!t.is_default && (
                <Button
                  size="small"
                  icon={<CheckCircleOutlined />}
                  loading={setDefault.isPending}
                  onClick={() => {
                    setDefault.mutate(t.id);
                  }}
                >
                  Set default
                </Button>
              )}
              {!t.is_default && (
                <Button
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  aria-label={`Delete ${t.name}`}
                  onClick={() => {
                    modal.confirm({
                      title: `Delete "${t.name}"?`,
                      content: 'This template and its version history will be removed.',
                      okButtonProps: { danger: true },
                      okText: 'Delete',
                      onOk: () => remove.mutateAsync(t.id),
                    });
                  }}
                />
              )}
            </>
          )}
        </Space>
      ),
    },
  ];

  return (
    <>
      <SettingsPageHeader
        title="Print templates"
        description="Configure A4 and thermal receipt layouts, versioning and document defaults."
        actions={
          canManage ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditorState({ open: true, id: null });
              }}
            >
              New template
            </Button>
          ) : undefined
        }
      />

      <Card>
        <Space style={{ marginBottom: 16 }}>
          <Select<PrintDocType>
            allowClear
            placeholder="All document types"
            value={docTypeFilter}
            style={{ width: 220 }}
            onChange={(val) => {
              setDocTypeFilter(val);
            }}
            options={DOC_TYPES.map((d) => ({ value: d, label: DOC_TYPE_LABELS[d] }))}
          />
        </Space>

        {list.isError ? (
          <ApiErrorState error={list.error} onRetry={() => void list.refetch()} />
        ) : (
          <Table<PrintTemplate>
            rowKey={(t) => t.id}
            loading={list.isPending}
            columns={columns}
            dataSource={list.data ?? []}
            pagination={{ pageSize: 25 }}
            locale={{ emptyText: <Empty description="No print templates found." /> }}
          />
        )}
      </Card>

      {editorState.open && (
        <PrintTemplateModal
          templateId={editorState.id}
          initialDocType={docTypeFilter}
          onClose={() => {
            setEditorState({ open: false, id: null });
          }}
        />
      )}

      {versionsTarget !== null && (
        <TemplateVersionsDrawer
          templateId={versionsTarget.id}
          templateName={versionsTarget.name}
          onClose={() => {
            setVersionsTarget(null);
          }}
        />
      )}
    </>
  );
}
