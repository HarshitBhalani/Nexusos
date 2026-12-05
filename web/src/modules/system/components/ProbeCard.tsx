import { CheckCircleFilled, CloseCircleFilled } from '@ant-design/icons';
import { Button, Card, Flex, Skeleton, Tag, Typography } from 'antd';
import { toApiError } from '@/services/api';
import { useProbe } from '../api/systemApi';

export interface ProbeCardProps {
  path: '/healthz' | '/readyz';
  title: string;
  description: string;
}

/** Shows the result of a health probe with latency, or the failure reason. */
export function ProbeCard({ path, title, description }: ProbeCardProps) {
  const probe = useProbe(path);

  return (
    <Card
      title={title}
      extra={
        <Button
          size="small"
          loading={probe.isFetching}
          onClick={() => {
            void probe.refetch();
          }}
        >
          Refresh
        </Button>
      }
    >
      <Typography.Paragraph type="secondary">{description}</Typography.Paragraph>
      {probe.isPending && <Skeleton active paragraph={{ rows: 1 }} title={false} />}
      {probe.isSuccess && (
        <Flex align="center" gap={8}>
          <CheckCircleFilled style={{ color: 'var(--nx-color-success)' }} />
          <Tag color="success">OK</Tag>
          <Typography.Text type="secondary" className="nx-numeric">
            HTTP {probe.data.status} · {probe.data.latencyMs} ms
          </Typography.Text>
        </Flex>
      )}
      {probe.isError && <ProbeFailure error={probe.error} />}
    </Card>
  );
}

function ProbeFailure({ error }: { error: unknown }) {
  const apiError = toApiError(error);
  return (
    <Flex vertical gap={4}>
      <Flex align="center" gap={8}>
        <CloseCircleFilled style={{ color: 'var(--nx-color-danger)' }} />
        <Tag color="error">Failing</Tag>
        <Typography.Text type="secondary">
          {apiError.status > 0 ? `HTTP ${String(apiError.status)}` : apiError.code}
        </Typography.Text>
      </Flex>
      <Typography.Text>{apiError.message}</Typography.Text>
      {apiError.requestId !== undefined && (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          Request ID:{' '}
          <Typography.Text code copyable>
            {apiError.requestId}
          </Typography.Text>
        </Typography.Text>
      )}
    </Flex>
  );
}
