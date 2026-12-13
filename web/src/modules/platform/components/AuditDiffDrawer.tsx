import { Descriptions, Drawer, Flex, Tag, Typography } from 'antd';
import { ACTOR_TYPE_COLOR, type AuditLogEntry } from '../api/platformApi';

export interface AuditDiffDrawerProps {
  entry: AuditLogEntry | null;
  onClose: () => void;
}

function prettyJson(value: unknown): string {
  if (value === undefined || value === null) {
    return '—';
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return typeof value === 'string' ? value : 'Unserializable value';
  }
}

export function AuditDiffDrawer({ entry, onClose }: AuditDiffDrawerProps) {
  return (
    <Drawer
      open={entry !== null}
      onClose={onClose}
      title={entry ? `Audit event · ${entry.action}` : 'Audit event'}
      size="large"
    >
      {entry !== null && (
        <Flex vertical gap={16}>
          <Descriptions column={1} bordered size="small">
            <Descriptions.Item label="Occurred at">
              {new Date(entry.occurred_at).toLocaleString()}
            </Descriptions.Item>
            <Descriptions.Item label="Actor type">
              <Tag color={ACTOR_TYPE_COLOR[entry.actor_type]}>{entry.actor_type}</Tag>
            </Descriptions.Item>
            <Descriptions.Item label="Actor">
              {entry.actor_name ?? entry.actor_email ?? entry.actor_id ?? 'System'}
              {entry.actor_email ? ` (${entry.actor_email})` : ''}
            </Descriptions.Item>
            <Descriptions.Item label="Entity">
              {entry.entity_type}
              {entry.entity_id ? ` · ${entry.entity_id}` : ''}
            </Descriptions.Item>
            <Descriptions.Item label="Reason">{entry.reason ?? '—'}</Descriptions.Item>
            <Descriptions.Item label="Request ID / IP">
              {[entry.request_id, entry.ip].filter(Boolean).join(' · ') || '—'}
            </Descriptions.Item>
          </Descriptions>

          <div>
            <Typography.Title level={5}>Before</Typography.Title>
            <pre
              style={{
                margin: 0,
                padding: 12,
                borderRadius: 6,
                background: 'var(--ant-color-fill-tertiary)',
                overflowX: 'auto',
                fontSize: 12,
              }}
            >
              {prettyJson(entry.before)}
            </pre>
          </div>

          <div>
            <Typography.Title level={5}>After</Typography.Title>
            <pre
              style={{
                margin: 0,
                padding: 12,
                borderRadius: 6,
                background: 'var(--ant-color-fill-tertiary)',
                overflowX: 'auto',
                fontSize: 12,
              }}
            >
              {prettyJson(entry.after)}
            </pre>
          </div>
        </Flex>
      )}
    </Drawer>
  );
}
