import { Card, Descriptions, Skeleton } from 'antd';
import dayjs from 'dayjs';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { useSystemInfo } from '../api/systemApi';

/** Name, version, environment and server time reported by the API. */
export function SystemInfoCard() {
  const info = useSystemInfo();

  return (
    <Card title="API server">
      {info.isPending && <Skeleton active paragraph={{ rows: 3 }} title={false} />}
      {info.isError && (
        <ApiErrorState
          error={info.error}
          compact
          showNavigation={false}
          onRetry={() => {
            void info.refetch();
          }}
        />
      )}
      {info.isSuccess && (
        <Descriptions
          column={1}
          size="small"
          items={[
            { key: 'name', label: 'Service', children: info.data.name },
            { key: 'version', label: 'Version', children: info.data.version },
            { key: 'env', label: 'Environment', children: info.data.environment },
            {
              key: 'time',
              label: 'Server time',
              children: (
                <span className="nx-numeric">
                  {dayjs(info.data.time).format('DD MMM YYYY, HH:mm:ss')}
                </span>
              ),
            },
          ]}
        />
      )}
    </Card>
  );
}
