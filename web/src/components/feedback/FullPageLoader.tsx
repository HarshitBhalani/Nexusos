import { Flex, Spin, Typography } from 'antd';

/** Full-viewport loading state (session restore, tenant switch). */
export function FullPageLoader({ label }: { label: string }) {
  return (
    <Flex
      vertical
      align="center"
      justify="center"
      gap={16}
      role="status"
      aria-live="polite"
      style={{ minHeight: '60vh' }}
    >
      <Spin size="large" />
      <Typography.Text type="secondary">{label}</Typography.Text>
    </Flex>
  );
}
