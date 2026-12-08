import { Alert, Button, Flex, Typography } from 'antd';
import { useEffect, useRef, type ReactNode } from 'react';
import { describeFormError } from '@/components/forms/formErrors';
import type { StepKey } from '../api/onboardingApi';
import { DRAFT_STATUS_TEXT, type DraftStatus } from '../hooks/useDraftAutosave';
import { useStep, useStepActions, useWizard } from '../hooks/useWizard';
import { STEP_INFO, previousPosition } from '../model/steps';

export interface StepFrameProps {
  stepKey: StepKey;
  children: ReactNode;
  /** Primary action label; defaults to "Continue". */
  primaryLabel?: string;
  /** Primary action; defaults to completing the step. */
  onPrimary?: () => void;
  primaryLoading?: boolean;
  /** An error from the step's own saves, shown above the actions. */
  error?: unknown;
  draftStatus?: DraftStatus;
}

/** Title, body and Back / Skip / Continue actions shared by every wizard step. */
export function StepFrame({
  stepKey,
  children,
  primaryLabel = 'Continue',
  onPrimary,
  primaryLoading = false,
  error,
  draftStatus = 'idle',
}: StepFrameProps) {
  const { state, go } = useWizard();
  const step = useStep(stepKey);
  const { complete, skip } = useStepActions(stepKey);
  const info = STEP_INFO[stepKey];
  const previous = previousPosition(state, stepKey);
  const busy = primaryLoading || complete.isPending || skip.isPending;
  const heading = useRef<HTMLHeadingElement>(null);
  // Moving between steps puts focus (and the viewport) on the new step's title.
  useEffect(() => {
    heading.current?.focus();
  }, [stepKey]);
  const failure = error ?? (complete.isError ? complete.error : skip.isError ? skip.error : null);

  return (
    <section aria-labelledby="onboarding-step-title">
      <Typography.Title
        level={3}
        id="onboarding-step-title"
        ref={heading}
        tabIndex={-1}
        style={{ marginTop: 0, outline: 'none' }}
      >
        {info.title}
        {step !== undefined && !step.required && (
          <Typography.Text type="secondary" style={{ fontSize: 14, fontWeight: 400 }}>
            {' '}
            (optional)
          </Typography.Text>
        )}
      </Typography.Title>
      <Typography.Paragraph type="secondary">{info.summary}</Typography.Paragraph>
      {step?.status === 'action_required' && step.problem !== null && (
        <Alert type="warning" showIcon title={step.problem} style={{ marginBottom: 16 }} />
      )}
      {children}
      {failure !== null && (
        <Alert
          type="error"
          showIcon
          role="alert"
          title={describeFormError(failure)}
          style={{ marginTop: 16 }}
        />
      )}
      <Flex justify="space-between" align="center" gap={12} wrap style={{ marginTop: 24 }}>
        <div>
          {previous !== null && (
            <Button
              disabled={busy}
              onClick={() => {
                go(previous);
              }}
            >
              Back
            </Button>
          )}
        </div>
        <Flex align="center" gap={12} wrap>
          {draftStatus !== 'idle' && (
            <Typography.Text type="secondary" aria-live="polite">
              {DRAFT_STATUS_TEXT[draftStatus]}
            </Typography.Text>
          )}
          {step !== undefined && !step.required && (
            <Button
              disabled={busy}
              loading={skip.isPending}
              onClick={() => {
                skip.mutate();
              }}
            >
              Skip for now
            </Button>
          )}
          <Button
            type="primary"
            loading={busy && !skip.isPending}
            disabled={skip.isPending}
            onClick={() => {
              if (onPrimary === undefined) {
                complete.mutate();
              } else {
                onPrimary();
              }
            }}
          >
            {primaryLabel}
          </Button>
        </Flex>
      </Flex>
    </section>
  );
}
