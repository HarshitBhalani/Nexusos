import {
  CheckOutlined,
  DeleteOutlined,
  EditOutlined,
  EyeOutlined,
  ReloadOutlined,
  SaveOutlined,
} from '@ant-design/icons';
import { App, Button, Divider, Flex, Form, Input, Modal, Popover, Tooltip, Typography } from 'antd';
import { useState } from 'react';
import type { SavedView, TablePreferencesInput } from '@/services/preferences/tablePreferencesApi';
import { hasActiveFilters } from './listState';
import type { ListController } from './useListState';

const MAX_VIEWS = 20;

export interface SavedViewsProps {
  list: ListController;
  preferences: TablePreferencesInput;
  onSave: (input: TablePreferencesInput) => void;
  saving: boolean;
}

/** Named filter/sort combinations, stored per user (GET|PUT /me/tables/{key}). */
export function SavedViews({ list, preferences, onSave, saving }: SavedViewsProps) {
  const { modal } = App.useApp();
  const [open, setOpen] = useState(false);
  const [naming, setNaming] = useState(false);
  const [renaming, setRenaming] = useState<SavedView | null>(null);
  const views = preferences.saved_views;
  const active = views.find((view) => view.query === list.query);
  const filtered = hasActiveFilters(list.state);

  const saveViews = (next: SavedView[]) => {
    onSave({ columns: preferences.columns, saved_views: next });
  };

  const buttonLabel =
    active !== undefined ? active.name : views.length > 0 ? `Views (${views.length})` : 'Views';

  const content = (
    <div style={{ width: 310 }}>
      {views.length === 0 ? (
        <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
          No saved views yet. Set filters and sorting, then save them as a view.
        </Typography.Paragraph>
      ) : (
        <Flex vertical gap={2} role="list" aria-label="Saved views">
          {views.map((view) => (
            <Flex key={view.id} align="center" justify="space-between" role="listitem">
              <Button
                type="text"
                style={{ flex: 1, justifyContent: 'flex-start', overflow: 'hidden' }}
                icon={view.id === active?.id ? <CheckOutlined /> : <span style={{ width: 14 }} />}
                onClick={() => {
                  list.applyView(view.query);
                  setOpen(false);
                }}
              >
                {view.name}
              </Button>
              <Tooltip title="Rename view">
                <Button
                  type="text"
                  size="small"
                  aria-label={`Rename view ${view.name}`}
                  icon={<EditOutlined />}
                  disabled={saving}
                  onClick={() => {
                    setOpen(false);
                    setRenaming(view);
                  }}
                />
              </Tooltip>
              <Button
                type="text"
                size="small"
                danger
                aria-label={`Delete view ${view.name}`}
                icon={<DeleteOutlined />}
                disabled={saving}
                onClick={() => {
                  modal.confirm({
                    title: `Delete the view “${view.name}”?`,
                    okText: 'Delete',
                    okButtonProps: { danger: true },
                    onOk: () => {
                      saveViews(views.filter((v) => v.id !== view.id));
                    },
                  });
                }}
              />
            </Flex>
          ))}
        </Flex>
      )}
      <Divider style={{ margin: '8px 0' }} />
      <Flex vertical gap={6}>
        {filtered && (
          <Button
            block
            icon={<ReloadOutlined />}
            onClick={() => {
              list.applyView('');
              setOpen(false);
            }}
          >
            Reset to default view
          </Button>
        )}
        <Tooltip title={views.length >= MAX_VIEWS ? `At most ${MAX_VIEWS} views.` : undefined}>
          <Button
            block
            icon={<SaveOutlined />}
            disabled={views.length >= MAX_VIEWS || saving}
            onClick={() => {
              setOpen(false);
              setNaming(true);
            }}
          >
            Save current view…
          </Button>
        </Tooltip>
      </Flex>
    </div>
  );

  return (
    <>
      <Popover
        trigger="click"
        placement="bottomRight"
        open={open}
        onOpenChange={setOpen}
        content={content}
        title="Saved views"
      >
        <Button
          type={active !== undefined ? 'primary' : 'default'}
          ghost={active !== undefined}
          icon={<EyeOutlined />}
        >
          {buttonLabel}
        </Button>
      </Popover>
      {naming && (
        <ViewNameModal
          title="Save view"
          views={views}
          onCancel={() => {
            setNaming(false);
          }}
          onSave={(name) => {
            const existing = views.find((v) => v.name.toLowerCase() === name.toLowerCase());
            saveViews(
              existing === undefined
                ? [...views, { id: crypto.randomUUID(), name, query: list.query }]
                : views.map((v) => (v.id === existing.id ? { ...v, query: list.query } : v)),
            );
            setNaming(false);
          }}
        />
      )}
      {renaming !== null && (
        <ViewNameModal
          title="Rename view"
          initialName={renaming.name}
          editingId={renaming.id}
          views={views}
          onCancel={() => {
            setRenaming(null);
          }}
          onSave={(name) => {
            saveViews(views.map((v) => (v.id === renaming.id ? { ...v, name } : v)));
            setRenaming(null);
          }}
        />
      )}
    </>
  );
}

function ViewNameModal({
  title,
  initialName = '',
  editingId,
  views,
  onSave,
  onCancel,
}: {
  title: string;
  initialName?: string;
  editingId?: string;
  views: readonly SavedView[];
  onSave: (name: string) => void;
  onCancel: () => void;
}) {
  const [form] = Form.useForm<{ name: string }>();
  const name = (Form.useWatch('name', form) as string | undefined) ?? initialName;
  const conflict = views.find(
    (v) => v.id !== editingId && v.name.toLowerCase() === name.trim().toLowerCase(),
  );
  const replaces = editingId === undefined && conflict !== undefined;
  return (
    <Modal
      open
      title={title}
      okText={editingId !== undefined ? 'Rename' : replaces ? 'Replace view' : 'Save view'}
      onOk={() => {
        form.submit();
      }}
      onCancel={onCancel}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        initialValues={{ name: initialName }}
        onFinish={(values) => {
          onSave(values.name.trim());
        }}
      >
        <Form.Item
          label="Name"
          name="name"
          rules={[
            { required: true, whitespace: true, message: 'Enter a name.' },
            { max: 60, message: 'Use at most 60 characters.' },
            ...(editingId !== undefined
              ? [
                  {
                    validator: (_: unknown, val: string) => {
                      if (
                        views.some(
                          (v) =>
                            v.id !== editingId && v.name.toLowerCase() === val.trim().toLowerCase(),
                        )
                      ) {
                        return Promise.reject(new Error('A view with this name already exists.'));
                      }
                      return Promise.resolve();
                    },
                  },
                ]
              : []),
          ]}
          extra={replaces ? 'A view with this name exists; it will be replaced.' : undefined}
        >
          <Input autoFocus maxLength={60} />
        </Form.Item>
      </Form>
    </Modal>
  );
}
