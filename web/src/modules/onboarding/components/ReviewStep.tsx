import { CheckCircleFilled, ExclamationCircleFilled, MinusCircleOutlined } from '@ant-design/icons';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Flex, List, Space, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';
import { describeFormError } from '@/components/forms/formErrors';
import { isStepKey, onboardingApi, onboardingKeys, type StepStatus } from '../api/onboardingApi';
import { useWizard } from '../hooks/useWizard';
import { STATUS_LABEL, STEP_INFO, blockingSteps, previousPosition } from '../model/steps';

const STATUS_ICON: Readonly<Record<StepStatus, ReactNode>> = {
  completed: <CheckCircleFilled style={{ color: 'var(--ant-color-success)' }} aria-hidden />,
  skipped: <MinusCircleOutlined style={{ color: 'var(--ant-color-text-tertiary)' }} aria-hidden />,
  pending: <MinusCircleOutlined style={{ color: 'var(--ant-color-text-tertiary)' }} aria-hidden />,
  action_required: (
    <ExclamationCircleFilled style={{ color: 'var(--ant-color-warning)' }} aria-hidden />
  ),
};

/** Last screen: what is done, what still blocks the launch, and the launch button. */
export function ReviewStep({ onLaunched }: { onLaunched: () => void }) {
  const { state, go } = useWizard();
  const queryClient = useQueryClient();
  const blocking = blockingSteps(state);
  const previous = previousPosition(state, 'review');

  const launch = useMutation({
    mutationFn: onboardingApi.launch,
    onSuccess: (next) => {
      queryClient.setQueryData(onboardingKeys.state, next);
      onLaunched();
    },
  });

  return (
    <section aria-labelledby="onboarding-step-title">
      <Typography.Title level={3} id="onboarding-step-title" style={{ marginTop: 0 }}>
        Review and launch
      </Typography.Title>
      <Typography.Paragraph type="secondary">
        Launching makes the business live for your whole team. Optional steps can be finished any
        time afterwards.
      </Typography.Paragraph>
      <List
        bordered
        dataSource={state.steps.filter((step) => isStepKey(step.key))}
        renderItem={(step) => {
          const key = isStepKey(step.key) ? step.key : null;
          if (key === null) {
            return null;
          }
          return (
            <List.Item
              actions={
                step.status === 'completed'
                  ? []
                  : [
                      <Button
                        key="open"
                        size="small"
                        aria-label={`Open ${STEP_INFO[key].title}`}
                        onClick={() => {
                          go(key);
                        }}
                      >
                        {step.status === 'action_required' ? 'Fix' : 'Open'}
                      </Button>,
                    ]
              }
            >
              <Space wrap>
                {STATUS_ICON[step.status]}
                <span>{STEP_INFO[key].title}</span>
                <Tag>{STATUS_LABEL[step.status]}</Tag>
                {step.required && step.status !== 'completed' && <Tag color="red">Required</Tag>}
              </Space>
              {step.problem !== null && step.status === 'action_required' && (
                <Typography.Paragraph type="secondary" style={{ margin: '4px 0 0' }}>
                  {step.problem}
                </Typography.Paragraph>
              )}
            </List.Item>
          );
        }}
      />
      {blocking.length > 0 && (
        <Alert
          type="info"
          showIcon
          style={{ marginTop: 16 }}
          title={`Finish ${blocking
            .map((step) => (isStepKey(step.key) ? STEP_INFO[step.key].title : step.key))
            .join(', ')} to launch.`}
        />
      )}
      {launch.isError && (
        <Alert
          type="error"
          showIcon
          role="alert"
          style={{ marginTop: 16 }}
          title={describeFormError(launch.error)}
        />
      )}
      <Flex justify="space-between" style={{ marginTop: 24 }}>
        <div>
          {previous !== null && (
            <Button
              onClick={() => {
                go(previous);
              }}
            >
              Back
            </Button>
          )}
        </div>
        <Button
          type="primary"
          size="large"
          disabled={blocking.length > 0}
          loading={launch.isPending}
          onClick={() => {
            launch.mutate();
          }}
        >
          Launch my business
        </Button>
      </Flex>
    </section>
  );
}
