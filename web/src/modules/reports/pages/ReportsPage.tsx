import { ArrowRightOutlined, BarChartOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Button, Card, Col, Empty, Row, Skeleton, Space, Tabs, Tag, Typography } from 'antd';
import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { ErrorState } from '@/components/feedback/ErrorState';
import { hasPermission, useMyPermissions } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import {
  REPORT_CATEGORY_LABELS,
  REPORT_VIEW_PERMISSIONS,
  reportsApi,
  reportsKeys,
} from '../api/reportsApi';

export function ReportsPage() {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const { data: perms } = useMyPermissions();
  const canViewAny = REPORT_VIEW_PERMISSIONS.some((p) => hasPermission(perms, p));
  const [category, setCategory] = useState<string>('all');

  const catalogue = useQuery({
    queryKey: reportsKeys.catalogue,
    queryFn: reportsApi.catalogue,
    enabled: canViewAny,
  });

  const categories = useMemo(() => {
    const items = catalogue.data ?? [];
    const present = Array.from(new Set(items.map((r) => r.category)));
    return [
      { key: 'all', label: `All (${String(items.length)})` },
      ...present.map((c) => ({
        key: c,
        label: REPORT_CATEGORY_LABELS[c] ?? c,
      })),
    ];
  }, [catalogue.data]);

  if (!canViewAny) {
    return <ErrorState kind="forbidden" />;
  }

  if (catalogue.isPending) {
    return <Skeleton active paragraph={{ rows: 6 }} />;
  }

  if (catalogue.isError) {
    return <ApiErrorState error={catalogue.error} onRetry={() => void catalogue.refetch()} />;
  }

  const visible = catalogue.data.filter((r) => category === 'all' || r.category === category);

  return (
    <>
      <NxPageHeader
        title="Reports"
        description="Operational, GST and receivables reports scoped to your branches and permissions."
      />

      <Tabs
        activeKey={category}
        onChange={setCategory}
        items={categories.map((c) => ({ key: c.key, label: c.label }))}
      />

      {visible.length === 0 ? (
        <Card>
          <Empty description="No reports available for your role." />
        </Card>
      ) : (
        <Row gutter={[16, 16]}>
          {visible.map((def) => (
            <Col key={def.key} xs={24} md={12} xl={8}>
              <Card
                hoverable
                style={{ height: '100%' }}
                onClick={() => {
                  void navigate(to(`reports/${def.key}`));
                }}
              >
                <Space orientation="vertical" size={10} style={{ width: '100%' }}>
                  <Space wrap style={{ justifyContent: 'space-between', width: '100%' }}>
                    <Tag color="blue">{REPORT_CATEGORY_LABELS[def.category] ?? def.category}</Tag>
                    {def.branch_scoped && <Tag>Branch scoped</Tag>}
                  </Space>
                  <Typography.Title level={5} style={{ margin: 0 }}>
                    <Space size={8}>
                      <BarChartOutlined />
                      <span>{def.name}</span>
                    </Space>
                  </Typography.Title>
                  <Typography.Paragraph type="secondary" style={{ marginBottom: 4 }}>
                    {def.description}
                  </Typography.Paragraph>
                  <Button type="link" style={{ paddingInline: 0 }} icon={<ArrowRightOutlined />}>
                    Open report
                  </Button>
                </Space>
              </Card>
            </Col>
          ))}
        </Row>
      )}
    </>
  );
}
