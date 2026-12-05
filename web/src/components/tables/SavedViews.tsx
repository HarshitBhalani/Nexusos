import { CheckOutlined, DeleteOutlined, EyeOutlined, SaveOutlined } from '@ant-design/icons';
import { App, Button, Divider, Flex, Form, Input, Modal, Popover, Tooltip, Typography } from 'antd';
import { useState } from 'react';
import type { SavedView, TablePreferencesInput } from '@/services/preferences/tablePreferencesApi';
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
  const views = preferences.saved_views;
  const active = views.find((view) => view.query === list.query);

  const saveViews = (next: SavedView[]) => {
    onSave({ columns: preferences.columns, saved_views: next });
  };

  const content = (
    <div style={{ width: 280 }}>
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
        <Button icon={<EyeOutlined />}>{active === undefined ? 'Views' : active.name}</Button>
      </Popover>
      {naming && (
        <SaveViewModal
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
    </>
  );
}

function SaveViewModal({
  views,
  onSave,
  onCancel,
}: {
  views: readonly SavedView[];
  onSave: (name: string) => void;
  onCancel: () => void;
}) {
  const [form] = Form.useForm<{ name: string }>();
  const name = (Form.useWatch('name', form) as string | undefined) ?? '';
  const replaces = views.some((v) => v.name.toLowerCase() === name.trim().toLowerCase());
  return (
    <Modal
      open
      title="Save view"
      okText={replaces ? 'Replace view' : 'Save view'}
      onOk={() => {
        form.submit();
      }}
      onCancel={onCancel}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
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
          ]}
          extra={replaces ? 'A view with this name exists; it will be replaced.' : undefined}
        >
          <Input autoFocus maxLength={60} />
        </Form.Item>
      </Form>
    </Modal>
  );
}
