import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  HolderOutlined,
  UndoOutlined,
} from '@ant-design/icons';
import { Button, Flex, Modal, Switch, Typography } from 'antd';
import { useState } from 'react';
import type { ResolvedMenuItem } from './menuPreferences';

export interface MenuCustomizerModalProps {
  open: boolean;
  workspaceLabel: string;
  config: readonly ResolvedMenuItem[];
  isCustomized: boolean;
  saving: boolean;
  onSave: (next: readonly ResolvedMenuItem[]) => void;
  onReset: () => void;
  onClose: () => void;
}

/** Drag, keyboard-reorder, hide/show, or reset workspace sidebar sections. */
export function MenuCustomizerModal({
  open,
  workspaceLabel,
  config,
  isCustomized,
  saving,
  onSave,
  onReset,
  onClose,
}: MenuCustomizerModalProps) {
  return (
    <Modal
      open={open}
      title={`Customize ${workspaceLabel.toLowerCase()} menu`}
      onCancel={onClose}
      footer={null}
      destroyOnHidden
    >
      {open && (
        <MenuCustomizerBody
          config={config}
          isCustomized={isCustomized}
          saving={saving}
          onSave={onSave}
          onReset={onReset}
          onClose={onClose}
        />
      )}
    </Modal>
  );
}

function MenuCustomizerBody({
  config,
  isCustomized,
  saving,
  onSave,
  onReset,
  onClose,
}: {
  config: readonly ResolvedMenuItem[];
  isCustomized: boolean;
  saving: boolean;
  onSave: (next: readonly ResolvedMenuItem[]) => void;
  onReset: () => void;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState<ResolvedMenuItem[]>(() => [...config]);
  const [dragIndex, setDragIndex] = useState<number | null>(null);

  const move = (from: number, to: number) => {
    if (from === to || to < 0 || to >= draft.length) {
      return;
    }
    const next = [...draft];
    const [picked] = next.splice(from, 1);
    if (picked !== undefined) {
      next.splice(to, 0, picked);
      setDraft(next);
    }
  };

  return (
    <>
      <Typography.Paragraph type="secondary">
        Drag sections or use the arrows to reorder, and toggle switches to show or hide links in
        this workspace.
      </Typography.Paragraph>
      <Flex vertical gap={6} role="list" aria-label="Menu sections" style={{ marginBottom: 16 }}>
        {draft.map((item, idx) => (
          <Flex
            key={item.key}
            role="listitem"
            draggable
            onDragStart={() => {
              setDragIndex(idx);
            }}
            onDragOver={(e) => {
              e.preventDefault();
            }}
            onDrop={() => {
              if (dragIndex !== null) {
                move(dragIndex, idx);
                setDragIndex(null);
              }
            }}
            onDragEnd={() => {
              setDragIndex(null);
            }}
            align="center"
            justify="space-between"
            style={{
              padding: '8px 10px',
              borderRadius: 6,
              border: '1px solid var(--ant-color-border-secondary)',
              background: 'var(--ant-color-bg-container)',
              cursor: 'grab',
            }}
          >
            <Flex align="center" gap={8}>
              <HolderOutlined aria-hidden />
              <Typography.Text strong={item.pinned}>{item.label}</Typography.Text>
            </Flex>
            <Flex align="center" gap={6}>
              <Button
                type="text"
                size="small"
                icon={<ArrowUpOutlined />}
                aria-label={`Move ${item.label} up`}
                disabled={idx === 0}
                onClick={() => {
                  move(idx, idx - 1);
                }}
              />
              <Button
                type="text"
                size="small"
                icon={<ArrowDownOutlined />}
                aria-label={`Move ${item.label} down`}
                disabled={idx === draft.length - 1}
                onClick={() => {
                  move(idx, idx + 1);
                }}
              />
              <Switch
                size="small"
                checked={item.visible}
                disabled={item.pinned}
                aria-label={`Show ${item.label}`}
                onChange={(checked) => {
                  setDraft((prev) =>
                    prev.map((entry, i) => (i === idx ? { ...entry, visible: checked } : entry)),
                  );
                }}
              />
            </Flex>
          </Flex>
        ))}
      </Flex>
      <Flex justify="space-between" align="center">
        <Button
          icon={<UndoOutlined />}
          disabled={!isCustomized || saving}
          onClick={() => {
            onReset();
            onClose();
          }}
        >
          Reset to default
        </Button>
        <Flex gap={8}>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            type="primary"
            loading={saving}
            onClick={() => {
              onSave(draft);
              onClose();
            }}
          >
            Save order
          </Button>
        </Flex>
      </Flex>
    </>
  );
}
