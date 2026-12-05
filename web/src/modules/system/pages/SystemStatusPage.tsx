import { Col, Row, Typography } from 'antd';
import { ProbeCard } from '../components/ProbeCard';
import { SystemInfoCard } from '../components/SystemInfoCard';

/** Live status of the backend: liveness, readiness and build information. Refreshes every 30 seconds. */
export function SystemStatusPage() {
  return (
    <>
      <Typography.Title level={2}>System status</Typography.Title>
      <Typography.Paragraph type="secondary">
        Live checks against the NexusOS API. Refreshed automatically every 30 seconds.
      </Typography.Paragraph>
      <Row gutter={[16, 16]}>
        <Col xs={24} md={12} xl={8}>
          <ProbeCard
            path="/healthz"
            title="Liveness"
            description="The API process is running and accepting requests."
          />
        </Col>
        <Col xs={24} md={12} xl={8}>
          <ProbeCard
            path="/readyz"
            title="Readiness"
            description="The API can reach its database and cache, and migrations are current."
          />
        </Col>
        <Col xs={24} xl={8}>
          <SystemInfoCard />
        </Col>
      </Row>
    </>
  );
}
