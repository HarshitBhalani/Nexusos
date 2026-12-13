import { ReloadOutlined } from '@ant-design/icons';
import { Button, Card, Col, Descriptions, Flex, Row, Statistic, Table, Tag } from 'antd';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import { usePlatformHealth } from '../api/platformApi';

function formatBytes(raw: unknown): string {
  if (typeof raw !== 'number') {
    return '—';
  }
  return `${(raw / (1024 * 1024)).toFixed(1)} MB`;
}

function fmtScalar(value: unknown, fallback = '—'): string {
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
    return String(value);
  }
  return fallback;
}

export function PlatformHealthPage() {
  const query = usePlatformHealth();

  if (query.isPending) {
    return <FullPageLoader label="Checking system health…" />;
  }
  if (query.isError) {
    return (
      <ApiErrorState
        error={query.error}
        onRetry={() => {
          void query.refetch();
        }}
      />
    );
  }
  const health = query.data;

  const dbDetails = health.database.details ?? {};
  const redisDetails = health.redis.details ?? {};

  return (
    <Flex vertical gap={16}>
      <SettingsPageHeader
        title="Platform health"
        description={`Checked ${new Date(health.checked_at).toLocaleString()} · Uptime ${health.uptime_seconds}s`}
        actions={
          <Flex align="center" gap={8}>
            <Tag color={health.status === 'healthy' ? 'green' : 'red'}>{health.status}</Tag>
            <Button
              icon={<ReloadOutlined />}
              loading={query.isFetching}
              onClick={() => {
                void query.refetch();
              }}
            >
              Refresh
            </Button>
          </Flex>
        }
      />

      <Row gutter={[16, 16]}>
        <Col xs={24} md={8}>
          <Card
            title="PostgreSQL"
            extra={
              <Tag color={health.database.status === 'ok' ? 'green' : 'red'}>
                {health.database.status}
              </Tag>
            }
          >
            <Descriptions column={1} size="small">
              <Descriptions.Item label="Latency">{health.database.latency_ms} ms</Descriptions.Item>
              <Descriptions.Item label="Schema version">
                {fmtScalar(dbDetails['schema_version'])}
              </Descriptions.Item>
              <Descriptions.Item label="Active / Idle conns">
                {`${fmtScalar(dbDetails['pool_acquired_conns'], '0')} / ${fmtScalar(dbDetails['pool_idle_conns'], '0')}`}
              </Descriptions.Item>
              <Descriptions.Item label="Tenants (suspended)">
                {`${fmtScalar(dbDetails['tenants_total'], '0')} (${fmtScalar(dbDetails['tenants_suspended'], '0')})`}
              </Descriptions.Item>
              <Descriptions.Item label="Active support grants">
                {fmtScalar(dbDetails['active_support_grants'], '0')}
              </Descriptions.Item>
            </Descriptions>
          </Card>
        </Col>

        <Col xs={24} md={8}>
          <Card
            title="Redis"
            extra={
              <Tag color={health.redis.status === 'ok' ? 'green' : 'red'}>
                {health.redis.status}
              </Tag>
            }
          >
            <Descriptions column={1} size="small">
              <Descriptions.Item label="Latency">{health.redis.latency_ms} ms</Descriptions.Item>
              <Descriptions.Item label="DB keys">
                {fmtScalar(redisDetails['db_size'])}
              </Descriptions.Item>
            </Descriptions>
          </Card>
        </Col>

        <Col xs={24} md={8}>
          <Card title="Go runtime">
            <Row gutter={8}>
              <Col span={12}>
                <Statistic title="Goroutines" value={Number(health.runtime['goroutines'] ?? 0)} />
              </Col>
              <Col span={12}>
                <Statistic
                  title="Heap alloc"
                  value={formatBytes(health.runtime['heap_alloc_bytes'])}
                />
              </Col>
            </Row>
            <Descriptions column={1} size="small" style={{ marginTop: 12 }}>
              <Descriptions.Item label="Go version">
                {fmtScalar(health.runtime['go_version'])}
              </Descriptions.Item>
            </Descriptions>
          </Card>
        </Col>
      </Row>

      {health.queues !== undefined && health.queues.length > 0 && (
        <Card title="Background worker queues">
          <Table
            size="small"
            pagination={false}
            rowKey={(q) => q.queue}
            dataSource={health.queues}
            columns={[
              { title: 'Queue', dataIndex: 'queue', key: 'queue' },
              { title: 'Pending', dataIndex: 'pending', key: 'pending', align: 'right' },
              { title: 'Active', dataIndex: 'active', key: 'active', align: 'right' },
              { title: 'Scheduled', dataIndex: 'scheduled', key: 'scheduled', align: 'right' },
              { title: 'Retry', dataIndex: 'retry', key: 'retry', align: 'right' },
              { title: 'Archived', dataIndex: 'archived', key: 'archived', align: 'right' },
              {
                title: 'State',
                dataIndex: 'paused',
                key: 'paused',
                render: (paused: boolean) => (
                  <Tag color={paused ? 'orange' : 'green'}>{paused ? 'paused' : 'running'}</Tag>
                ),
              },
            ]}
          />
        </Card>
      )}
    </Flex>
  );
}
