import { CheckCircleFilled, RightOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Flex, List, Progress, Typography } from 'antd';
import { Link } from 'react-router';
import { describeFormError } from '@/components/forms/formErrors';
import { hasPermission, useMyPermissions } from '@/hooks/usePermission';
import { onboardingApi, onboardingKeys } from '../api/onboardingApi';

/** Checklist paths are relative to the management workspace, except the wizard itself. */
function itemPath(tenantSlug: string, path: string): string {
  return path === 'onboarding'
    ? `/t/${tenantSlug}/onboarding`
    : `/t/${tenantSlug}/management/${path}`;
}

/**
 * After launch, what is still worth setting up (GET /onboarding/checklist), worked out from real
 * records. For people who manage the business; hidden once everything is done or dismissed.
 */
export function SetupChecklist({ tenantSlug }: { tenantSlug: string }) {
  const permissions = useMyPermissions().data;
  const allowed =
    permissions?.tenant_status === 'active' && hasPermission(permissions, 'tenant.settings.manage');
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const checklist = useQuery({
    queryKey: onboardingKeys.checklist,
    queryFn: onboardingApi.checklist,
    enabled: allowed,
  });
  const dismiss = useMutation({
    mutationFn: onboardingApi.dismissChecklist,
    onSuccess: async () => {
      void message.success('Checklist hidden. Everything on it is still in the sidebar.');
      await queryClient.invalidateQueries({ queryKey: onboardingKeys.checklist });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });

  if (!allowed || !checklist.isSuccess || checklist.data.dismissed) {
    return null;
  }
  const items = checklist.data.items;
  const done = items.filter((item) => item.done).length;
  if (items.length === 0 || done === items.length) {
    return null;
  }

  return (
    <Card
      title="Finish setting up"
      style={{ marginBottom: 16 }}
      extra={
        <Button
          type="link"
          loading={dismiss.isPending}
          onClick={() => {
            dismiss.mutate();
          }}
        >
          Hide checklist
        </Button>
      }
    >
      <Flex align="center" gap={12} style={{ marginBottom: 8 }}>
        <Progress
          percent={Math.round((done / items.length) * 100)}
          showInfo={false}
          style={{ flex: 1, margin: 0 }}
          aria-label="Setup progress"
        />
        <Typography.Text type="secondary">
          {done} of {items.length} done
        </Typography.Text>
      </Flex>
      <List
        dataSource={items}
        rowKey="key"
        renderItem={(item) => (
          <List.Item>
            {item.done ? (
              <Flex gap={8} align="center">
                <CheckCircleFilled style={{ color: 'var(--ant-color-success)' }} aria-hidden />
                <Typography.Text delete type="secondary">
                  {item.title}
                </Typography.Text>
                <span className="nx-sr-only">(done)</span>
              </Flex>
            ) : (
              <Link to={itemPath(tenantSlug, item.path)}>
                <Flex gap={8} align="center">
                  <RightOutlined aria-hidden />
                  {item.title}
                </Flex>
              </Link>
            )}
          </List.Item>
        )}
      />
    </Card>
  );
}
