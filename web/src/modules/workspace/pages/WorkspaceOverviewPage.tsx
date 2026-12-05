import { Card, Col, Row, Typography } from 'antd';
import { Link } from 'react-router';
import { WORKSPACE_INFO } from '@/constants/workspaces';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';
import { SystemInfoCard } from '@/modules/system/components/SystemInfoCard';

/** Workspace home. Shows what the workspace is for and the live API status. */
export function WorkspaceOverviewPage() {
  const { tenantSlug, workspace } = useWorkspaceParams();
  const info = WORKSPACE_INFO[workspace];

  return (
    <>
      <Typography.Title level={2}>{info.label} workspace</Typography.Title>
      <Typography.Paragraph type="secondary">{info.summary}</Typography.Paragraph>
      <Row gutter={[16, 16]}>
        <Col xs={24} lg={12}>
          <Card title="Planned for this workspace">
            <Typography.Paragraph type="secondary">
              These modules are added in later phases of the roadmap. They appear in the sidebar
              once they are built.
            </Typography.Paragraph>
            <ul className="nx-plain-list">
              {info.planned.map((item) => (
                <li key={item}>
                  <Typography.Text>{item}</Typography.Text>
                </li>
              ))}
            </ul>
          </Card>
        </Col>
        <Col xs={24} lg={12}>
          <SystemInfoCard />
          <Typography.Paragraph style={{ marginTop: 12 }}>
            <Link to={`/t/${tenantSlug}/${workspace}/system/status`}>View full system status</Link>
          </Typography.Paragraph>
        </Col>
      </Row>
    </>
  );
}
