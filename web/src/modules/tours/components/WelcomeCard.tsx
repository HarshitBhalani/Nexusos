import { CompassOutlined } from '@ant-design/icons';
import { Button, Card, Flex, Typography } from 'antd';
import { useMyPermissions } from '@/hooks/usePermission';
import type { Workspace } from '@/constants/workspaces';
import { useAuthStore } from '@/stores/authStore';
import { useSaveTour, useTours } from '../hooks/useTours';
import { useTourStore } from '../model/tourStore';
import { tourKeyFor } from '../model/tours';

/**
 * First visit to a workspace: a short welcome that offers the guided tour. Gone once the tour
 * is finished or dismissed ("Not now" counts as dismissed); it can be replayed from the
 * account menu.
 */
export function WelcomeCard({ workspace }: { workspace: Workspace }) {
  const name = useAuthStore((state) => state.user?.name ?? '');
  const business = useAuthStore((state) => state.tenant?.name ?? '');
  const tours = useTours();
  const permissions = useMyPermissions().data;
  const start = useTourStore((state) => state.start);
  const running = useTourStore((state) => state.active !== null);
  const save = useSaveTour();
  const key = tourKeyFor(workspace);

  // Not while the business is still being set up: the setup wizard comes first.
  if (
    !tours.isSuccess ||
    running ||
    permissions?.tenant_status !== 'active' ||
    tours.data.some((tour) => tour.key === key)
  ) {
    return null;
  }

  const firstName = name.trim().split(/\s+/)[0] ?? '';
  return (
    <Card style={{ marginBottom: 16 }}>
      <Flex gap={16} align="center" wrap>
        <CompassOutlined style={{ fontSize: 28 }} aria-hidden />
        <div style={{ flex: '1 1 280px' }}>
          <Typography.Title level={4} style={{ margin: 0 }}>
            {firstName === '' ? 'Welcome' : `Welcome, ${firstName}`}
          </Typography.Title>
          <Typography.Text type="secondary">
            {business === ''
              ? 'Take a one-minute tour to see where things are.'
              : `You're in ${business}. Take a one-minute tour to see where things are.`}
          </Typography.Text>
        </div>
        <Flex gap={8}>
          <Button
            type="primary"
            onClick={() => {
              start(key);
            }}
          >
            Show me around
          </Button>
          <Button
            loading={save.isPending}
            onClick={() => {
              save.mutate({ key, status: 'dismissed' });
            }}
          >
            Not now
          </Button>
        </Flex>
      </Flex>
    </Card>
  );
}
